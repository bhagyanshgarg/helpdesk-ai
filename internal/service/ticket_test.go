package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

var ctx = context.Background()

func str(s string) *string { return &s }

type queueSpy struct{ ids []uint }

func (q *queueSpy) Enqueue(id uint) bool { q.ids = append(q.ids, id); return true }

func TestCreateTicketRules(t *testing.T) {
	e := newTicketEnv(t)
	spy := &queueSpy{}
	e.svc.SetQueue(spy)

	tk, err := e.svc.Create(ctx, e.customer, "  Reset email never arrives ", " please help ")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Status != model.StatusOpen || tk.Priority != "medium" || tk.Category != "other" || tk.CustomerID != e.customer.ID || tk.Subject != "Reset email never arrives" {
		t.Errorf("new ticket = %+v", tk)
	}
	if len(spy.ids) != 1 || spy.ids[0] != tk.ID {
		t.Errorf("queued = %v, want the new ticket queued once", spy.ids)
	}
	stored, _ := e.repo.Find(ctx, tk.ID)
	if stored.TriageStatus != model.TriagePending {
		t.Errorf("triage_status = %q, want pending (saved before queueing)", stored.TriageStatus)
	}

	for _, tc := range []struct {
		name          string
		user          CurrentUser
		subject, body string
		want          error
		field         string
	}{
		{"staff cannot raise tickets", e.staff, "s", "b", ErrForbidden, ""},
		{"admin cannot raise tickets", e.admin, "s", "b", ErrForbidden, ""},
		{"empty subject", e.customer, "   ", "b", nil, "subject"},
		{"long subject", e.customer, strings.Repeat("a", 201), "b", nil, "subject"},
		{"empty body", e.customer, "s", " ", nil, "body"},
		{"long body", e.customer, "s", strings.Repeat("a", 10001), nil, "body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.svc.Create(ctx, tc.user, tc.subject, tc.body)
			var inv *InvalidError
			switch {
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("err = %v, want %v", err, tc.want)
			case tc.field != "" && (!errors.As(err, &inv) || inv.Field != tc.field):
				t.Fatalf("err = %v, want InvalidError on %s", err, tc.field)
			}
		})
	}
	if len(spy.ids) != 1 {
		t.Errorf("rejected tickets were queued: %v", spy.ids)
	}
}

func TestCustomerCannotSeeAnotherCustomersTicket(t *testing.T) {
	e := newTicketEnv(t)
	tk, _ := e.svc.Create(ctx, e.customer, "mine", "body")
	// 404, not 403: the caller must not learn that the ticket exists.
	if _, err := e.svc.Get(ctx, e.other, tk.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.AddMessage(ctx, e.other, tk.ID, "hi", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddMessage = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.Update(ctx, e.other, tk.ID, UpdateInput{Status: str("closed")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.Get(ctx, e.customer, tk.ID); err != nil {
		t.Errorf("owner Get = %v", err)
	}
	if _, err := e.svc.Get(ctx, e.staff, tk.ID); err != nil {
		t.Errorf("staff Get = %v", err)
	}
}

func TestInternalNotesAreHiddenFromCustomers(t *testing.T) {
	e := newTicketEnv(t)
	tk, _ := e.svc.Create(ctx, e.customer, "s", "b")
	if _, err := e.svc.AddMessage(ctx, e.staff, tk.ID, "customer seems upset, escalate", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddMessage(ctx, e.staff, tk.ID, "Hi, we are on it", false); err != nil {
		t.Fatal(err)
	}
	asCustomer, _ := e.svc.Get(ctx, e.customer, tk.ID)
	if len(asCustomer.Messages) != 1 || asCustomer.Messages[0].Internal {
		t.Errorf("customer sees %+v, want only the public reply", asCustomer.Messages)
	}
	if asCustomer.TriageStatus != "" || asCustomer.AssigneeID != nil {
		t.Errorf("customer view leaks staff fields: %+v", asCustomer.TicketView)
	}
	asStaff, _ := e.svc.Get(ctx, e.staff, tk.ID)
	if len(asStaff.Messages) != 2 || asStaff.TriageStatus != model.TriagePending {
		t.Errorf("staff sees %+v, want both messages and the triage status", asStaff)
	}
	if _, err := e.svc.AddMessage(ctx, e.customer, tk.ID, "sneaky", true); !errors.Is(err, ErrForbidden) {
		t.Errorf("customer internal note = %v, want ErrForbidden", err)
	}
}

func TestReplyStatusRules(t *testing.T) {
	tests := []struct {
		name       string
		start      string
		by         func(*ticketEnv) CurrentUser
		internal   bool
		wantStatus string
	}{
		{"staff reply -> waiting_customer", model.StatusOpen, func(e *ticketEnv) CurrentUser { return e.staff }, false, model.StatusWaitingCustomer},
		{"staff reply on in_progress -> waiting_customer", model.StatusInProgress, func(e *ticketEnv) CurrentUser { return e.staff }, false, model.StatusWaitingCustomer},
		{"customer reply on waiting_customer -> open", model.StatusWaitingCustomer, func(e *ticketEnv) CurrentUser { return e.customer }, false, model.StatusOpen},
		{"customer reply on resolved -> open", model.StatusResolved, func(e *ticketEnv) CurrentUser { return e.customer }, false, model.StatusOpen},
		{"customer reply on in_progress stays", model.StatusInProgress, func(e *ticketEnv) CurrentUser { return e.customer }, false, model.StatusInProgress},
		{"internal note changes nothing", model.StatusOpen, func(e *ticketEnv) CurrentUser { return e.staff }, true, model.StatusOpen},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newTicketEnv(t)
			tk, _ := e.svc.Create(ctx, e.customer, "s", "b")
			stored, _ := e.repo.Find(ctx, tk.ID)
			stored.Status = tc.start
			e.repo.tickets[tk.ID] = stored
			if _, err := e.svc.AddMessage(ctx, tc.by(e), tk.ID, "hello", tc.internal); err != nil {
				t.Fatal(err)
			}
			if got, _ := e.repo.Find(ctx, tk.ID); got.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", got.Status, tc.wantStatus)
			}
		})
	}
}

func TestFirstReplyAtIsSetOnceByStaffOnly(t *testing.T) {
	e := newTicketEnv(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e.svc.now = func() time.Time { return now }
	tk, _ := e.svc.Create(ctx, e.customer, "s", "b")
	e.svc.AddMessage(ctx, e.customer, tk.ID, "any news?", false)
	if got, _ := e.repo.Find(ctx, tk.ID); got.FirstReplyAt != nil {
		t.Fatal("a customer message must not set first_reply_at")
	}
	e.svc.AddMessage(ctx, e.staff, tk.ID, "internal", true)
	if got, _ := e.repo.Find(ctx, tk.ID); got.FirstReplyAt != nil {
		t.Fatal("an internal note must not set first_reply_at")
	}
	e.svc.AddMessage(ctx, e.staff, tk.ID, "first answer", false)
	e.svc.now = func() time.Time { return now.Add(time.Hour) }
	e.svc.AddMessage(ctx, e.staff, tk.ID, "second answer", false)
	if got, _ := e.repo.Find(ctx, tk.ID); got.FirstReplyAt == nil || !got.FirstReplyAt.Equal(now) {
		t.Errorf("first_reply_at = %v, want %v (set once)", got.FirstReplyAt, now)
	}
}

func TestClosedTicketTakesNoRepliesButStaffCanNote(t *testing.T) {
	e := newTicketEnv(t)
	tk, _ := e.svc.Create(ctx, e.customer, "s", "b")
	if _, err := e.svc.Update(ctx, e.customer, tk.ID, UpdateInput{Status: str("closed")}); err != nil {
		t.Fatal(err)
	}
	var conflict *ConflictError
	for _, u := range []CurrentUser{e.customer, e.staff} {
		if _, err := e.svc.AddMessage(ctx, u, tk.ID, "hello?", false); !errors.As(err, &conflict) {
			t.Errorf("reply on closed ticket by %s: err = %v, want ConflictError", u.Role, err)
		}
	}
	if _, err := e.svc.AddMessage(ctx, e.staff, tk.ID, "post-mortem note", true); err != nil {
		t.Errorf("staff note on closed ticket: %v", err)
	}
}

func TestMessageBodyValidation(t *testing.T) {
	e := newTicketEnv(t)
	tk, _ := e.svc.Create(ctx, e.customer, "s", "b")
	for _, body := range []string{"", "   ", strings.Repeat("a", 10001)} {
		var inv *InvalidError
		if _, err := e.svc.AddMessage(ctx, e.customer, tk.ID, body, false); !errors.As(err, &inv) {
			t.Errorf("body of %d chars: err = %v, want InvalidError", len(body), err)
		}
	}
	if _, err := e.svc.AddMessage(ctx, e.staff, 999, "x", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown ticket: %v", err)
	}
}

func TestUpdatePermissionsAndRules(t *testing.T) {
	e := newTicketEnv(t)
	tk, _ := e.svc.Create(ctx, e.customer, "s", "b")
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e.svc.now = func() time.Time { return now }

	var inv *InvalidError
	for _, tc := range []struct {
		name string
		user CurrentUser
		in   UpdateInput
		want error
	}{
		{"customer cannot set priority", e.customer, UpdateInput{Priority: str("urgent")}, ErrForbidden},
		{"customer cannot resolve", e.customer, UpdateInput{Status: str("resolved")}, ErrForbidden},
		{"customer cannot assign", e.customer, UpdateInput{AssigneeID: new(uint)}, ErrForbidden},
		{"customer cannot close and change priority", e.customer, UpdateInput{Status: str("closed"), Priority: str("low")}, ErrForbidden},
		{"empty patch", e.staff, UpdateInput{}, &InvalidError{}},
		{"bad status", e.staff, UpdateInput{Status: str("done")}, &InvalidError{}},
		{"bad priority", e.staff, UpdateInput{Priority: str("asap")}, &InvalidError{}},
		{"bad category", e.staff, UpdateInput{Category: str("sales")}, &InvalidError{}},
		{"assign to a customer", e.staff, UpdateInput{AssigneeID: &e.other.ID}, &InvalidError{}},
		{"assign to nobody", e.staff, UpdateInput{AssigneeID: func() *uint { n := uint(999); return &n }()}, &InvalidError{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.svc.Update(ctx, tc.user, tk.ID, tc.in)
			if _, wantInvalid := tc.want.(*InvalidError); wantInvalid {
				if !errors.As(err, &inv) {
					t.Fatalf("err = %v, want InvalidError", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	got, err := e.svc.Update(ctx, e.staff, tk.ID, UpdateInput{Status: str("resolved"), Priority: str("high"), Category: str("account"), AssigneeID: &e.staff.ID})
	if err != nil || got.Status != "resolved" || got.Priority != "high" || got.Category != "account" || got.AssigneeID == nil || *got.AssigneeID != e.staff.ID {
		t.Fatalf("staff update = %+v, %v", got, err)
	}
	if got.ResolvedAt == nil || !got.ResolvedAt.Equal(now) {
		t.Errorf("resolved_at = %v, want %v", got.ResolvedAt, now)
	}
	got, _ = e.svc.Update(ctx, e.staff, tk.ID, UpdateInput{Status: str("in_progress"), AssigneeID: new(uint)})
	if got.ResolvedAt != nil || got.AssigneeID != nil {
		t.Errorf("reopening must clear resolved_at and 0 must unassign: %+v", got)
	}
	if got, err := e.svc.Update(ctx, e.customer, tk.ID, UpdateInput{Status: str("closed")}); err != nil || got.Status != "closed" {
		t.Errorf("customer closing own ticket = %+v, %v", got, err)
	}
}

func TestListScopesAndValidatesFilters(t *testing.T) {
	e := newTicketEnv(t)
	e.svc.Create(ctx, e.customer, "a", "b")
	e.svc.Create(ctx, e.other, "c", "d")

	// A customer's filters are ignored and the query is forced to their own tickets.
	page, err := e.svc.List(ctx, e.customer, ListFilter{Status: "closed", Priority: "urgent", AssignedToMe: true})
	if err != nil || page.Total != 1 || page.Items[0].CustomerID != e.customer.ID {
		t.Fatalf("customer list = %+v, %v", page, err)
	}
	q := e.repo.lastQuery
	if q.CustomerID == nil || *q.CustomerID != e.customer.ID || q.Status != "" || q.Priority != "" || q.AssigneeID != nil || q.ByPriority {
		t.Errorf("customer query = %+v, want only their own scope", q)
	}

	page, err = e.svc.List(ctx, e.staff, ListFilter{Status: "open", Priority: "high", Category: "billing", AssignedToMe: true, Page: 2, Limit: 5})
	if err != nil || page.Total != 2 || page.Page != 2 || page.Limit != 5 {
		t.Fatalf("staff list = %+v, %v", page, err)
	}
	q = e.repo.lastQuery
	if q.CustomerID != nil || q.Status != "open" || q.Priority != "high" || q.Category != "billing" || !q.ByPriority || q.AssigneeID == nil || *q.AssigneeID != e.staff.ID {
		t.Errorf("staff query = %+v", q)
	}

	for _, f := range []ListFilter{{Status: "x"}, {Priority: "x"}, {Category: "x"}, {Limit: 101}, {Limit: -1}} {
		var inv *InvalidError
		if _, err := e.svc.List(ctx, e.staff, f); !errors.As(err, &inv) {
			t.Errorf("List(%+v) err = %v, want InvalidError", f, err)
		}
	}
	if page, _ := e.svc.List(ctx, e.staff, ListFilter{}); page.Page != 1 || page.Limit != DefaultLimit {
		t.Errorf("defaults = page %d limit %d", page.Page, page.Limit)
	}
}
