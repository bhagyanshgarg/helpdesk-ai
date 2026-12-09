package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

// memDrafts is an in-memory DraftRepository over memTickets, so Approve can be
// checked for what it asks the repository to store.
type memDrafts struct {
	mu       sync.Mutex
	drafts   []model.AIDraft
	approved *struct {
		msg model.Message
		t   model.Ticket
		by  uint
	}
	rejectedNote string
}

func (m *memDrafts) Latest(_ context.Context, ticketID uint) (model.AIDraft, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.drafts) - 1; i >= 0; i-- {
		if m.drafts[i].TicketID == ticketID {
			return m.drafts[i], nil
		}
	}
	return model.AIDraft{}, ErrNotFound
}

func (m *memDrafts) Approve(_ context.Context, id, by uint, msg model.Message, t model.Ticket) (model.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.approved = &struct {
		msg model.Message
		t   model.Ticket
		by  uint
	}{msg, t, by}
	msg.ID = 1
	return msg, nil
}

func (m *memDrafts) Reject(_ context.Context, id, by uint, note string) (model.AIDraft, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rejectedNote = note
	return model.AIDraft{ID: id, Status: model.DraftRejected, ReviewNote: note}, nil
}

func newDraftEnv(t *testing.T, status string) (*DraftService, *memDrafts, *ticketEnv, uint) {
	e := newTicketEnv(t)
	tk, _ := e.svc.Create(ctx, e.customer, "Reset", "body")
	drafts := &memDrafts{drafts: []model.AIDraft{{ID: 5, TicketID: tk.ID, SuggestedCategory: "account", SuggestedPriority: "high", Reply: "Draft reply", Status: status}}}
	svc := NewDraftService(drafts, e.repo)
	svc.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	return svc, drafts, e, tk.ID
}

func TestApproveAppliesTheDraftAsTheStaffMember(t *testing.T) {
	svc, drafts, e, id := newDraftEnv(t, model.DraftPending)
	msg, err := svc.Approve(ctx, e.staff, id, "  Edited reply ")
	if err != nil {
		t.Fatal(err)
	}
	got := drafts.approved
	if got == nil || got.msg.AuthorID != e.staff.ID || got.msg.Body != "Edited reply" || got.msg.Internal || got.by != e.staff.ID || msg.AuthorID != e.staff.ID {
		t.Fatalf("approved = %+v; the reply must be posted as the staff member, trimmed", got)
	}
	if got.t.Category != "account" || got.t.Priority != "high" || got.t.Status != model.StatusWaitingCustomer || got.t.FirstReplyAt == nil {
		t.Errorf("ticket to store = %+v, want the draft's category and priority and waiting_customer", got.t)
	}
	// Without an edit the draft is posted as written.
	svc2, drafts2, e2, id2 := newDraftEnv(t, model.DraftPending)
	if _, err := svc2.Approve(ctx, e2.admin, id2, ""); err != nil || drafts2.approved.msg.Body != "Draft reply" {
		t.Errorf("approve as written: %+v, %v", drafts2.approved, err)
	}
}

func TestApproveRules(t *testing.T) {
	var conflict *ConflictError
	var invalid *InvalidError

	svc, _, e, id := newDraftEnv(t, model.DraftApproved)
	if _, err := svc.Approve(ctx, e.staff, id, ""); !errors.As(err, &conflict) {
		t.Errorf("approving an approved draft: %v", err)
	}
	if _, err := svc.Reject(ctx, e.staff, id, ""); !errors.As(err, &conflict) {
		t.Errorf("rejecting an approved draft: %v", err)
	}

	svc, _, e, id = newDraftEnv(t, model.DraftPending)
	for _, u := range []CurrentUser{e.customer, e.other} {
		if _, err := svc.Approve(ctx, u, id, ""); !errors.Is(err, ErrForbidden) {
			t.Errorf("customer approve: %v", err)
		}
		if _, err := svc.Reject(ctx, u, id, ""); !errors.Is(err, ErrForbidden) {
			t.Errorf("customer reject: %v", err)
		}
		if _, err := svc.Get(ctx, u, id); !errors.Is(err, ErrForbidden) {
			t.Errorf("customer get: %v", err)
		}
	}
	if _, err := svc.Approve(ctx, e.staff, 999, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("no draft: %v", err)
	}
	if _, err := svc.Approve(ctx, e.staff, id, strings.Repeat("a", maxBody+1)); !errors.As(err, &invalid) {
		t.Errorf("too long: %v", err)
	}
	if _, err := svc.Reject(ctx, e.staff, id, strings.Repeat("a", 1001)); !errors.As(err, &invalid) {
		t.Errorf("reason too long: %v", err)
	}

	// A closed ticket takes no reply, not even an approved one.
	if _, err := e.svc.Update(ctx, e.customer, id, UpdateInput{Status: str("closed")}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Approve(ctx, e.staff, id, ""); !errors.As(err, &conflict) {
		t.Errorf("approve on closed ticket: %v", err)
	}
}

func TestRejectKeepsTheReason(t *testing.T) {
	svc, drafts, e, id := newDraftEnv(t, model.DraftPending)
	d, err := svc.Reject(ctx, e.staff, id, "  Wrong tone ")
	if err != nil || d.Status != model.DraftRejected || drafts.rejectedNote != "Wrong tone" {
		t.Fatalf("Reject = %+v, %v (note %q)", d, err, drafts.rejectedNote)
	}
}

func TestInvalidSuggestionsAreNotApplied(t *testing.T) {
	svc, drafts, e, id := newDraftEnv(t, model.DraftPending)
	drafts.drafts[0].SuggestedCategory, drafts.drafts[0].SuggestedPriority = "hacking", "ASAP"
	if _, err := svc.Approve(ctx, e.staff, id, ""); err != nil {
		t.Fatal(err)
	}
	if got := drafts.approved.t; got.Category != "other" || got.Priority != "medium" {
		t.Errorf("ticket = %+v; unknown suggested values must be ignored", got)
	}
}

func TestRetriageQueuesAndRules(t *testing.T) {
	e := newTicketEnv(t)
	spy := &queueSpy{}
	e.svc.SetQueue(spy)
	tk, _ := e.svc.Create(ctx, e.customer, "s", "b")
	stored, _ := e.repo.Find(ctx, tk.ID)
	stored.TriageStatus = model.TriageFailed
	e.repo.tickets[tk.ID] = stored
	spy.ids = nil

	if _, err := e.svc.Retriage(ctx, e.customer, tk.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("customer re-run: %v", err)
	}
	v, err := e.svc.Retriage(ctx, e.staff, tk.ID)
	if err != nil || v.TriageStatus != model.TriagePending || len(spy.ids) != 1 {
		t.Fatalf("Retriage = %+v, %v, queued %v", v, err, spy.ids)
	}
	if got, _ := e.repo.Find(ctx, tk.ID); got.TriageStatus != model.TriagePending {
		t.Errorf("stored triage_status = %q; it must be pending BEFORE queueing", got.TriageStatus)
	}
	if _, err := e.svc.Retriage(ctx, e.staff, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown ticket: %v", err)
	}
}

func TestStatsAreAdminOnly(t *testing.T) {
	e := newTicketEnv(t)
	svc := NewStatsService(fakeStats{})
	for _, u := range []CurrentUser{e.customer, e.staff} {
		if _, err := svc.Get(ctx, u); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: %v", u.Role, err)
		}
	}
	if _, err := svc.Get(ctx, e.admin); err != nil {
		t.Error(err)
	}
}

type fakeStats struct{}

func (fakeStats) Stats(context.Context) (model.Stats, error) { return model.Stats{}, nil }
