package service

import (
	"context"
	"strings"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

// ErrDraftNotPending means the draft was already approved or rejected.
var errDraftNotPending = &ConflictError{Message: "This draft has already been reviewed"}

// DraftRepository stores AI drafts and applies a review atomically.
type DraftRepository interface {
	// Latest returns the newest draft of a ticket, or ErrNotFound.
	Latest(ctx context.Context, ticketID uint) (model.AIDraft, error)
	// Approve, in ONE transaction: locks the draft and checks it is still
	// pending_review (else it returns a ConflictError), stores msg, writes the
	// updated ticket, and marks the draft approved by reviewerID. Either all of it
	// happens or none of it.
	Approve(ctx context.Context, draftID uint, reviewerID uint, msg model.Message, t model.Ticket) (model.Message, error)
	// Reject marks a pending draft rejected, or returns a ConflictError.
	Reject(ctx context.Context, draftID, reviewerID uint, note string) (model.AIDraft, error)
}

// DraftService is the human review of the AI's suggestions: the AI suggests,
// a person decides.
type DraftService struct {
	drafts  DraftRepository
	tickets TicketRepository
	now     func() time.Time
}

func NewDraftService(drafts DraftRepository, tickets TicketRepository) *DraftService {
	return &DraftService{drafts: drafts, tickets: tickets, now: time.Now}
}

// Get returns the latest draft; only staff may see it.
func (s *DraftService) Get(ctx context.Context, u CurrentUser, ticketID uint) (model.AIDraft, error) {
	if !u.IsStaff() {
		return model.AIDraft{}, ErrForbidden
	}
	return s.drafts.Latest(ctx, ticketID)
}

// Approve posts the reply (the staff member's edit, or the draft as written) to
// the ticket AS THE STAFF MEMBER, applies the suggested category and priority,
// sets the ticket to waiting_customer, and marks the draft approved.
func (s *DraftService) Approve(ctx context.Context, u CurrentUser, ticketID uint, editedReply string) (model.Message, error) {
	if !u.IsStaff() {
		return model.Message{}, ErrForbidden
	}
	d, err := s.drafts.Latest(ctx, ticketID)
	if err != nil {
		return model.Message{}, err
	}
	if d.Status != model.DraftPending {
		return model.Message{}, errDraftNotPending
	}
	t, err := s.tickets.Find(ctx, ticketID)
	if err != nil {
		return model.Message{}, err
	}
	if t.Status == model.StatusClosed {
		return model.Message{}, &ConflictError{Message: "This ticket is closed and takes no more replies"}
	}
	reply := strings.TrimSpace(editedReply)
	if reply == "" {
		reply = strings.TrimSpace(d.Reply)
	}
	if reply == "" || len(reply) > maxBody {
		return model.Message{}, &InvalidError{Field: "reply", Message: "must be 1 to 10000 characters"}
	}
	if validValue(model.Categories, d.SuggestedCategory) {
		t.Category = d.SuggestedCategory
	}
	if validValue(model.Priorities, d.SuggestedPriority) {
		t.Priority = d.SuggestedPriority
	}
	applyReply(&t, u, s.now())
	return s.drafts.Approve(ctx, d.ID, u.ID, model.Message{TicketID: ticketID, AuthorID: u.ID, Body: reply}, t)
}

// Reject marks the latest draft rejected, with an optional reason.
func (s *DraftService) Reject(ctx context.Context, u CurrentUser, ticketID uint, reason string) (model.AIDraft, error) {
	if !u.IsStaff() {
		return model.AIDraft{}, ErrForbidden
	}
	d, err := s.drafts.Latest(ctx, ticketID)
	if err != nil {
		return model.AIDraft{}, err
	}
	if d.Status != model.DraftPending {
		return model.AIDraft{}, errDraftNotPending
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 1000 {
		return model.AIDraft{}, &InvalidError{Field: "reason", Message: "must be at most 1000 characters"}
	}
	return s.drafts.Reject(ctx, d.ID, u.ID, reason)
}

func validValue(allowed []string, v string) bool {
	for _, a := range allowed {
		if a == v {
			return true
		}
	}
	return false
}

// StatsRepository computes the admin numbers.
type StatsRepository interface {
	Stats(ctx context.Context) (model.Stats, error)
}

type StatsService struct{ repo StatsRepository }

func NewStatsService(repo StatsRepository) *StatsService { return &StatsService{repo: repo} }

func (s *StatsService) Get(ctx context.Context, u CurrentUser) (model.Stats, error) {
	if !u.IsAdmin() {
		return model.Stats{}, ErrForbidden
	}
	return s.repo.Stats(ctx)
}

// Retriage puts a ticket back in the triage queue (for example after a failure).
// Staff only. It answers at once; the run happens in the background.
func (s *TicketService) Retriage(ctx context.Context, u CurrentUser, id uint) (TicketView, error) {
	if !u.IsStaff() {
		return TicketView{}, ErrForbidden
	}
	t, err := s.tickets.Find(ctx, id)
	if err != nil {
		return TicketView{}, err
	}
	if err := s.tickets.SetTriageStatus(ctx, id, model.TriagePending); err != nil {
		return TicketView{}, err
	}
	t.TriageStatus = model.TriagePending
	if s.queue != nil {
		s.queue.Enqueue(id) // if the queue is full the ticket stays pending and is resumed later
	}
	return viewOf(u, t), nil
}
