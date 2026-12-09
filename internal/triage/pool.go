package triage

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/ai"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

const (
	defaultQueueSize = 100
	defaultTimeout   = 90 * time.Second
	resumeBatch      = 10000
	dbTimeout        = 10 * time.Second
)

// Store is what the workers need from the database.
type Store interface {
	Ticket(ctx context.Context, id uint) (model.Ticket, error)
	// Pending lists tickets still waiting for triage, oldest first.
	Pending(ctx context.Context, limit int) ([]uint, error)
	// SaveDraft stores the proposal and marks the ticket triaged, together.
	SaveDraft(ctx context.Context, ticketID uint, res Result, modelName string) error
	MarkFailed(ctx context.Context, ticketID uint) error
}

// Pool runs triage in the background so a request never waits for a model.
//
// The database is the source of truth: a ticket is saved with
// triage_status = pending BEFORE it is queued, and the in-memory queue is only
// a convenience. If the queue is full, or the server restarts, the ticket is
// still pending in the database and Resume queues it again.
type Pool struct {
	jobs    chan uint
	wg      sync.WaitGroup
	llm     ai.LLM
	search  Searcher
	store   Store
	log     *zap.Logger
	model   string
	timeout time.Duration

	mu       sync.RWMutex // guards closed: a send on a closed channel would panic
	closed   bool
	draining atomic.Bool // set by Stop: queued jobs are left pending instead of run
	baseCtx  context.Context
	cancel   context.CancelFunc
}

// Option configures a Pool.
type Option func(*Pool)

func WithQueueSize(n int) Option         { return func(p *Pool) { p.jobs = make(chan uint, n) } }
func WithTimeout(d time.Duration) Option { return func(p *Pool) { p.timeout = d } }
func WithModel(name string) Option       { return func(p *Pool) { p.model = name } }
func WithLogger(l *zap.Logger) Option    { return func(p *Pool) { p.log = l } }

// NewPool starts the workers. Keep workers small (1-2) with a local model: one
// machine can only run a few model calls at a time.
func NewPool(llm ai.LLM, s Searcher, st Store, workers int, opts ...Option) *Pool {
	p := &Pool{
		jobs: make(chan uint, defaultQueueSize), llm: llm, search: s, store: st,
		log: zap.NewNop(), timeout: defaultTimeout,
	}
	for _, o := range opts {
		o(p)
	}
	p.baseCtx, p.cancel = context.WithCancel(context.Background())
	for i := 0; i < workers; i++ {
		p.wg.Add(1)
		go p.worker()
	}
	return p
}

// Enqueue never blocks a request. It returns false if the queue is full or the
// pool is stopping; the ticket then stays "pending" in the database and Resume
// picks it up on the next start.
func (p *Pool) Enqueue(ticketID uint) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return false
	}
	select {
	case p.jobs <- ticketID:
		return true
	default:
		p.log.Warn("triage queue full; the ticket stays pending", zap.Uint("ticket_id", ticketID))
		return false
	}
}

// Resume queues every ticket that is still pending in the database. Call it at
// startup. It waits for room in the queue, so it works with any number of
// pending tickets.
func (p *Pool) Resume(ctx context.Context) error {
	ids, err := p.store.Pending(ctx, resumeBatch)
	if err != nil {
		return fmt.Errorf("resume triage: %w", err)
	}
	for _, id := range ids {
		if err := p.send(ctx, id); err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		p.log.Info("resumed pending triage", zap.Int("tickets", len(ids)))
	}
	return nil
}

func (p *Pool) send(ctx context.Context, id uint) error {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return nil
	}
	select {
	case p.jobs <- id:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Pool) worker() {
	defer p.wg.Done()
	for id := range p.jobs {
		if p.draining.Load() {
			continue // shutting down: this ticket stays pending and is resumed next start
		}
		p.handle(id)
	}
}

func (p *Pool) handle(id uint) {
	log := p.log.With(zap.Uint("ticket_id", id), zap.String("model", p.model))
	ctx, cancel := context.WithTimeout(p.baseCtx, p.timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil { // a panic must not kill the worker or leave the ticket stuck
			log.Error("triage panicked", zap.Any("panic", r), zap.Stack("stack"))
			p.fail(id, log)
		}
	}()

	t, err := p.store.Ticket(ctx, id)
	if err != nil {
		log.Error("triage: could not load ticket", zap.Error(err))
		return
	}
	if t.TriageStatus != model.TriagePending {
		return // already triaged (for example queued twice)
	}

	start := time.Now()
	res, err := Run(ctx, p.llm, p.search, t)
	if err != nil {
		if p.baseCtx.Err() != nil { // the server is stopping; not the ticket's fault
			log.Info("triage interrupted by shutdown; the ticket stays pending", zap.Duration("after", time.Since(start)))
			return
		}
		log.Warn("triage failed", zap.Error(err), zap.Duration("took", time.Since(start)))
		p.fail(id, log)
		return
	}
	saveCtx, saveCancel := context.WithTimeout(context.Background(), dbTimeout)
	defer saveCancel()
	if err := p.store.SaveDraft(saveCtx, id, res, p.model); err != nil {
		log.Error("triage: could not save the draft", zap.Error(err))
		return
	}
	// Never the prompt, the ticket text or the API key: just numbers and names.
	log.Info("triage done", zap.Int("steps", res.Steps), zap.Duration("took", time.Since(start)),
		zap.String("category", res.Category), zap.String("priority", res.Priority))
}

func (p *Pool) fail(id uint, log *zap.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout) // a fresh context: the run's may have expired
	defer cancel()
	if err := p.store.MarkFailed(ctx, id); err != nil {
		log.Error("triage: could not mark the ticket failed", zap.Error(err))
	}
}

// Stop shuts the pool down: no new jobs, queued jobs are left pending (they are
// safe in the database), running ones may finish until ctx ends, then they are
// cancelled and also left pending. It returns when every worker has exited.
func (p *Pool) Stop(ctx context.Context) {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()
	p.draining.Store(true)

	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		p.cancel() // give up on the running ones
		<-done
	}
	p.cancel()
}
