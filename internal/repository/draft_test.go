package repository

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/testutil"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/triage"
)

func newDraft(t *testing.T, store *TriageStore, ticketID uint, reply string) {
	t.Helper()
	res := triage.Result{Category: "account", Priority: "high", Reply: reply, Summary: "sum", Steps: 3}
	if err := store.SaveDraft(context.Background(), ticketID, res, "m1"); err != nil {
		t.Fatal(err)
	}
}

func TestTriageStoreAgainstPostgres(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	asha, _, _ := seedUsers(t, NewUserRepo(db))
	tickets, store, drafts := NewTicketRepo(db), NewTriageStore(db), NewDraftRepo(db)
	mk := func(subject string) model.Ticket {
		tk, err := tickets.Create(ctx, model.Ticket{Subject: subject, Body: "b", CustomerID: asha.ID, TriageStatus: model.TriagePending})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	a, b, c := mk("a"), mk("b"), mk("c")

	if ids, err := store.Pending(ctx, 10); err != nil || len(ids) != 3 || ids[0] != a.ID {
		t.Fatalf("Pending = %v, %v; want all three, oldest first", ids, err)
	}
	if ids, _ := store.Pending(ctx, 2); len(ids) != 2 {
		t.Errorf("Pending limit: %v", ids)
	}
	if got, err := store.Ticket(ctx, b.ID); err != nil || got.Subject != "b" {
		t.Fatalf("Ticket = %+v, %v", got, err)
	}
	if _, err := store.Ticket(ctx, 9999); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("Ticket unknown: %v", err)
	}

	newDraft(t, store, a.ID, "first")
	if got, _ := tickets.Find(ctx, a.ID); got.TriageStatus != model.TriageDone {
		t.Errorf("SaveDraft must also mark the ticket done, got %q", got.TriageStatus)
	}
	if err := store.MarkFailed(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if ids, _ := store.Pending(ctx, 10); len(ids) != 1 || ids[0] != c.ID {
		t.Errorf("Pending after done+failed = %v, want only %d", ids, c.ID)
	}

	// A second draft supersedes the unreviewed first one.
	newDraft(t, store, a.ID, "second")
	latest, err := drafts.Latest(ctx, a.ID)
	if err != nil || latest.Reply != "second" || latest.Status != model.DraftPending || latest.Model != "m1" || latest.Steps != 3 {
		t.Fatalf("Latest = %+v, %v", latest, err)
	}
	var old model.AIDraft
	db.Where("ticket_id = ? AND reply = ?", a.ID, "first").First(&old)
	if old.Status != model.DraftRejected || old.ReviewNote == "" {
		t.Errorf("the older draft = %+v, want rejected as superseded", old)
	}
	if _, err := drafts.Latest(ctx, c.ID); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("Latest with no draft: %v", err)
	}
}

func TestApproveIsOneTransaction(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	asha, _, ravi := seedUsers(t, NewUserRepo(db))
	tickets, store, drafts := NewTicketRepo(db), NewTriageStore(db), NewDraftRepo(db)
	tk, _ := tickets.Create(ctx, model.Ticket{Subject: "s", Body: "b", CustomerID: asha.ID, TriageStatus: model.TriagePending})
	newDraft(t, store, tk.ID, "reply")
	d, _ := drafts.Latest(ctx, tk.ID)

	now := time.Now()
	updated := tk
	updated.Status, updated.Category, updated.Priority, updated.FirstReplyAt = model.StatusWaitingCustomer, "account", "high", &now

	// Failure in the middle (the message's author does not exist): nothing may change.
	if _, err := drafts.Approve(ctx, d.ID, ravi.ID, model.Message{TicketID: tk.ID, AuthorID: 99999, Body: "x"}, updated); err == nil {
		t.Fatal("expected a foreign-key failure")
	}
	after, _ := tickets.Find(ctx, tk.ID)
	stillPending, _ := drafts.Latest(ctx, tk.ID)
	if msgs, _ := tickets.Messages(ctx, tk.ID, true); after.Status != model.StatusOpen || after.Category != "other" || len(msgs) != 0 || stillPending.Status != model.DraftPending {
		t.Fatalf("a failed approve left changes behind: ticket %+v, %d messages, draft %q", after, len(msgs), stillPending.Status)
	}

	msg, err := drafts.Approve(ctx, d.ID, ravi.ID, model.Message{TicketID: tk.ID, AuthorID: ravi.ID, Body: "edited reply"}, updated)
	if err != nil || msg.ID == 0 || msg.AuthorID != ravi.ID {
		t.Fatalf("Approve = %+v, %v", msg, err)
	}
	after, _ = tickets.Find(ctx, tk.ID)
	done, _ := drafts.Latest(ctx, tk.ID)
	if after.Status != model.StatusWaitingCustomer || after.Category != "account" || after.FirstReplyAt == nil ||
		done.Status != model.DraftApproved || done.ReviewedBy == nil || *done.ReviewedBy != ravi.ID {
		t.Errorf("after approve: ticket %+v, draft %+v", after, done)
	}
	if _, err := drafts.Approve(ctx, d.ID, ravi.ID, model.Message{TicketID: tk.ID, AuthorID: ravi.ID, Body: "again"}, updated); err == nil {
		t.Error("an approved draft must not be approved again")
	}
	if _, err := drafts.Reject(ctx, d.ID, ravi.ID, "late"); err == nil {
		t.Error("an approved draft must not be rejected")
	}
}

// Two staff press "approve" at the same moment: exactly one reply is posted.
func TestConcurrentApprovePostsOneReply(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	asha, _, ravi := seedUsers(t, NewUserRepo(db))
	tickets, store, drafts := NewTicketRepo(db), NewTriageStore(db), NewDraftRepo(db)
	tk, _ := tickets.Create(ctx, model.Ticket{Subject: "s", Body: "b", CustomerID: asha.ID, TriageStatus: model.TriagePending})
	newDraft(t, store, tk.ID, "reply")
	d, _ := drafts.Latest(ctx, tk.ID)

	const racers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount, conflicts := 0, 0
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := drafts.Approve(ctx, d.ID, ravi.ID, model.Message{TicketID: tk.ID, AuthorID: ravi.ID, Body: "reply"}, tk)
			var conflict *service.ConflictError
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				okCount++
			case errors.As(err, &conflict):
				conflicts++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if msgs, _ := tickets.Messages(ctx, tk.ID, true); okCount != 1 || conflicts != racers-1 || len(msgs) != 1 {
		t.Fatalf("%d approvals succeeded, %d conflicts, %d messages; want exactly one of each success", okCount, conflicts, len(msgs))
	}
}

func TestRejectAndStatsAgainstPostgres(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	asha, _, ravi := seedUsers(t, NewUserRepo(db))
	tickets, store, drafts := NewTicketRepo(db), NewTriageStore(db), NewDraftRepo(db)

	if st, err := drafts.Stats(ctx); err != nil || st.AvgFirstResponseSeconds != nil || st.Drafts.ApprovalRate != nil || len(st.TicketsByStatus) != 5 {
		t.Fatalf("empty Stats = %+v, %v", st, err)
	}
	mk := func(status string, replyAfter time.Duration) model.Ticket {
		tk, _ := tickets.Create(ctx, model.Ticket{Subject: "s", Body: "b", CustomerID: asha.ID, Status: status, TriageStatus: model.TriagePending})
		if replyAfter > 0 {
			at := tk.CreatedAt.Add(replyAfter)
			tk.FirstReplyAt = &at
			if _, err := tickets.Update(ctx, tk); err != nil {
				t.Fatal(err)
			}
		}
		return tk
	}
	t1, t2, t3 := mk("open", 60*time.Second), mk("resolved", 180*time.Second), mk("open", 0)
	for _, tk := range []model.Ticket{t1, t2, t3} {
		newDraft(t, store, tk.ID, "r")
	}
	d1, _ := drafts.Latest(ctx, t1.ID)
	d2, _ := drafts.Latest(ctx, t2.ID)
	rej, err := drafts.Reject(ctx, d2.ID, ravi.ID, "not helpful")
	if err != nil || rej.Status != model.DraftRejected || rej.ReviewNote != "not helpful" || rej.ReviewedBy == nil {
		t.Fatalf("Reject = %+v, %v", rej, err)
	}
	if _, err := drafts.Approve(ctx, d1.ID, ravi.ID, model.Message{TicketID: t1.ID, AuthorID: ravi.ID, Body: "ok"}, t1); err != nil {
		t.Fatal(err)
	}

	st, err := drafts.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.TicketsByStatus["open"] != 2 || st.TicketsByStatus["resolved"] != 1 || st.TicketsByStatus["closed"] != 0 {
		t.Errorf("tickets_by_status = %v", st.TicketsByStatus)
	}
	if st.Drafts.Approved != 1 || st.Drafts.Rejected != 1 || st.Drafts.Pending != 1 || st.Drafts.ApprovalRate == nil || *st.Drafts.ApprovalRate != 0.5 {
		t.Errorf("drafts = %+v", st.Drafts)
	}
	// Tickets 1 and 2 had replies after 60 s and 180 s; ticket 3 had none and is not counted.
	if st.AvgFirstResponseSeconds == nil || *st.AvgFirstResponseSeconds < 119 || *st.AvgFirstResponseSeconds > 121 {
		t.Errorf("avg first response = %v, want about 120 s", st.AvgFirstResponseSeconds)
	}
	if st.TriageByStatus["done"] != 3 {
		t.Errorf("triage_by_status = %v", st.TriageByStatus)
	}
}
