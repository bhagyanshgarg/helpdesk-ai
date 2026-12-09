package triage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/ai"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

// memStore is an in-memory Store that records what the workers did.
type memStore struct {
	mu      sync.Mutex
	tickets map[uint]*model.Ticket
	drafts  map[uint]Result
	failed  map[uint]bool
	models  map[uint]string
}

func newStore(ids ...uint) *memStore {
	s := &memStore{tickets: map[uint]*model.Ticket{}, drafts: map[uint]Result{}, failed: map[uint]bool{}, models: map[uint]string{}}
	for _, id := range ids {
		s.tickets[id] = &model.Ticket{ID: id, Subject: "s", Body: "b", TriageStatus: model.TriagePending}
	}
	return s
}

func (s *memStore) Ticket(_ context.Context, id uint) (model.Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tickets[id]; ok {
		return *t, nil
	}
	return model.Ticket{}, errors.New("no such ticket")
}

func (s *memStore) Pending(_ context.Context, limit int) ([]uint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []uint
	for id := uint(1); id < 1000 && len(ids) < limit; id++ {
		if t, ok := s.tickets[id]; ok && t.TriageStatus == model.TriagePending {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *memStore) SaveDraft(_ context.Context, id uint, res Result, modelName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drafts[id], s.models[id] = res, modelName
	s.tickets[id].TriageStatus = model.TriageDone
	return nil
}

func (s *memStore) MarkFailed(_ context.Context, id uint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed[id] = true
	s.tickets[id].TriageStatus = model.TriageFailed
	return nil
}

func (s *memStore) status(id uint) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tickets[id].TriageStatus
}

func (s *memStore) draftCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.drafts)
}

// goodLLM behaves like a model that does the job in two replies; it is safe to
// call from many workers at once.
type goodLLM struct{ calls atomic.Int32 }

func (g *goodLLM) Chat(_ context.Context, msgs []ai.Message, _ []ai.Tool) (ai.Message, error) {
	g.calls.Add(1)
	if msgs[len(msgs)-1].Role == "tool" {
		return say("A short summary."), nil
	}
	return calls(
		tc("1", "search_kb", `{"query":"help"}`),
		tc("2", "set_triage", `{"category":"account","priority":"high"}`),
		tc("3", "draft_reply", `{"reply":"Hi, here is help."}`),
	), nil
}

// funcLLM lets a test decide what the model does.
type funcLLM func(ctx context.Context, msgs []ai.Message) (ai.Message, error)

func (f funcLLM) Chat(ctx context.Context, msgs []ai.Message, _ []ai.Tool) (ai.Message, error) {
	return f(ctx, msgs)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func stopNow(p *Pool) { p.Stop(context.Background()) }

func TestPoolTriagesQueuedTicketsAndSavesDrafts(t *testing.T) {
	store := newStore(1, 2, 3, 4, 5)
	p := NewPool(&goodLLM{}, &fakeSearch{}, store, 2, WithModel("test-model"))
	for id := uint(1); id <= 5; id++ {
		if !p.Enqueue(id) {
			t.Fatalf("Enqueue(%d) = false", id)
		}
	}
	waitFor(t, "5 drafts", func() bool { return store.draftCount() == 5 })
	stopNow(p)
	for id := uint(1); id <= 5; id++ {
		d := store.drafts[id]
		if d.Category != "account" || d.Priority != "high" || d.Reply == "" || store.models[id] != "test-model" || store.status(id) != model.TriageDone {
			t.Errorf("ticket %d: draft %+v model %q status %q", id, d, store.models[id], store.status(id))
		}
	}
}

func TestPoolMarksTheTicketFailedWhenTheAgentFails(t *testing.T) {
	for name, llm := range map[string]ai.LLM{
		"model error": funcLLM(func(context.Context, []ai.Message) (ai.Message, error) {
			return ai.Message{}, errors.New("llm status 404: model not found")
		}),
		"incomplete answer": funcLLM(func(context.Context, []ai.Message) (ai.Message, error) { return say("I will not use tools"), nil }),
	} {
		t.Run(name, func(t *testing.T) {
			store := newStore(1)
			p := NewPool(llm, &fakeSearch{}, store, 1)
			p.Enqueue(1)
			waitFor(t, "failure", func() bool { return store.status(1) == model.TriageFailed })
			stopNow(p)
			if store.draftCount() != 0 {
				t.Error("a failed run must not save a draft")
			}
		})
	}
}

func TestPoolFailsATicketThatTakesTooLong(t *testing.T) {
	store := newStore(1)
	slow := funcLLM(func(ctx context.Context, _ []ai.Message) (ai.Message, error) {
		<-ctx.Done()
		return ai.Message{}, ctx.Err()
	})
	p := NewPool(slow, &fakeSearch{}, store, 1, WithTimeout(50*time.Millisecond))
	p.Enqueue(1)
	waitFor(t, "timeout failure", func() bool { return store.status(1) == model.TriageFailed })
	stopNow(p)
}

func TestPoolSurvivesAPanicInAWorker(t *testing.T) {
	store := newStore(1, 2)
	var n atomic.Int32
	llm := funcLLM(func(ctx context.Context, msgs []ai.Message) (ai.Message, error) {
		if n.Add(1) == 1 {
			panic("boom")
		}
		return (&goodLLM{}).Chat(ctx, msgs, nil)
	})
	p := NewPool(llm, &fakeSearch{}, store, 1)
	p.Enqueue(1)
	p.Enqueue(2)
	waitFor(t, "ticket 2 triaged by the same worker", func() bool { return store.status(2) == model.TriageDone })
	if store.status(1) != model.TriageFailed {
		t.Errorf("the ticket whose run panicked is %q, want failed", store.status(1))
	}
	stopNow(p)
}

func TestPoolSkipsTicketsThatAreNotPending(t *testing.T) {
	store := newStore(1)
	store.tickets[1].TriageStatus = model.TriageDone
	llm := &goodLLM{}
	p := NewPool(llm, &fakeSearch{}, store, 1)
	p.Enqueue(1)
	p.Enqueue(404) // unknown ticket: logged, not fatal
	stopNowAfterIdle(p)
	if llm.calls.Load() != 0 {
		t.Errorf("the model was called %d times for an already triaged ticket", llm.calls.Load())
	}
}

// stopNowAfterIdle gives the workers a moment to take queued jobs, then stops.
func stopNowAfterIdle(p *Pool) {
	time.Sleep(50 * time.Millisecond)
	stopNow(p)
}

func TestEnqueueNeverBlocksAndReportsAFullQueue(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	llm := funcLLM(func(ctx context.Context, msgs []ai.Message) (ai.Message, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return (&goodLLM{}).Chat(ctx, msgs, nil)
	})
	store := newStore(1, 2, 3, 4)
	p := NewPool(llm, &fakeSearch{}, store, 1, WithQueueSize(1))
	p.Enqueue(1) // taken by the worker, which then blocks in the model
	<-started
	begin := time.Now()
	ok2 := p.Enqueue(2) // fills the queue
	ok3 := p.Enqueue(3) // no room
	if !ok2 || ok3 || time.Since(begin) > time.Second {
		t.Fatalf("Enqueue results = %v, %v after %v; want true, false, instantly", ok2, ok3, time.Since(begin))
	}
	if store.status(3) != model.TriagePending {
		t.Error("a ticket that did not fit stays pending in the database")
	}
	close(release)
	waitFor(t, "tickets 1 and 2", func() bool { return store.status(1) == model.TriageDone && store.status(2) == model.TriageDone })
	stopNow(p)
	if store.status(3) != model.TriagePending {
		t.Error("ticket 3 was never queued, so it is still pending")
	}
}

// A restart loses the in-memory queue; Resume rebuilds it from the database.
func TestResumeQueuesEveryPendingTicketEvenBeyondTheQueueSize(t *testing.T) {
	store := newStore(1, 2, 3, 4, 5, 6, 7)
	store.tickets[4].TriageStatus = model.TriageDone // already done: must not run again
	llm := &goodLLM{}
	p := NewPool(llm, &fakeSearch{}, store, 2, WithQueueSize(2))
	if err := p.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "6 drafts", func() bool { return store.draftCount() == 6 })
	stopNow(p)
	if _, ok := store.drafts[4]; ok {
		t.Error("ticket 4 was triaged twice")
	}
}

func TestResumeStopsWhenItsContextEnds(t *testing.T) {
	block := funcLLM(func(ctx context.Context, _ []ai.Message) (ai.Message, error) {
		<-ctx.Done()
		return ai.Message{}, ctx.Err()
	})
	p := NewPool(block, &fakeSearch{}, newStore(1, 2, 3, 4, 5), 1, WithQueueSize(1))
	defer func() { // the stub model never answers, so give the grace period a short end
		grace, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		p.Stop(grace)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := p.Resume(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Resume = %v, want the context error", err)
	}
}

func TestStopLetsTheRunningTicketFinishAndLeavesQueuedOnesPending(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	llm := funcLLM(func(ctx context.Context, msgs []ai.Message) (ai.Message, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return (&goodLLM{}).Chat(ctx, msgs, nil)
	})
	store := newStore(1, 2, 3)
	p := NewPool(llm, &fakeSearch{}, store, 1)
	p.Enqueue(1)
	<-started // ticket 1 is running
	p.Enqueue(2)
	p.Enqueue(3)

	stopped := make(chan struct{})
	go func() { p.Stop(context.Background()); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("Stop returned while a ticket was still running")
	case <-time.After(100 * time.Millisecond):
	}
	if p.Enqueue(9) {
		t.Error("Enqueue must refuse new work while stopping (and must not panic)")
	}
	close(release)
	<-stopped
	if store.status(1) != model.TriageDone {
		t.Errorf("the running ticket should have finished: %q", store.status(1))
	}
	for _, id := range []uint{2, 3} {
		if store.status(id) != model.TriagePending {
			t.Errorf("queued ticket %d is %q; it must stay pending so Resume can pick it up", id, store.status(id))
		}
	}
	if store.draftCount() != 1 {
		t.Errorf("drafts = %d, want only ticket 1's", store.draftCount())
	}
	p.Stop(context.Background()) // stopping twice is harmless
}

func TestStopCancelsARunThatOutlastsItsGracePeriodWithoutMarkingItFailed(t *testing.T) {
	started := make(chan struct{}, 1)
	llm := funcLLM(func(ctx context.Context, _ []ai.Message) (ai.Message, error) {
		started <- struct{}{}
		<-ctx.Done()
		return ai.Message{}, ctx.Err()
	})
	store := newStore(1)
	p := NewPool(llm, &fakeSearch{}, store, 1)
	p.Enqueue(1)
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	begin := time.Now()
	p.Stop(ctx)
	if time.Since(begin) > 2*time.Second {
		t.Fatalf("Stop took %v; it must give up after the grace period", time.Since(begin))
	}
	if got := store.status(1); got != model.TriagePending {
		t.Errorf("an interrupted ticket is %q, want pending (a shutdown is not the ticket's failure)", got)
	}
}

func TestManyConcurrentEnqueuesAreSafe(t *testing.T) {
	ids := make([]uint, 50)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	store := newStore(ids...)
	p := NewPool(&goodLLM{}, &fakeSearch{}, store, 4, WithQueueSize(100))
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); p.Enqueue(id) }()
	}
	wg.Wait()
	waitFor(t, "50 drafts", func() bool { return store.draftCount() == 50 })
	stopNow(p)
}
