package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/testutil"
)

func seedUsers(t *testing.T, users *UserRepo) (customer, other, staff model.User) {
	t.Helper()
	mk := func(email, role string) model.User {
		u, err := users.Create(context.Background(), model.User{Name: email, Email: email, PasswordHash: "h", Role: role})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	return mk("asha@example.com", model.RoleCustomer), mk("bela@example.com", model.RoleCustomer), mk("ravi@example.com", model.RoleStaff)
}

func TestTicketRepoListFiltersSortAndPaging(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	asha, bela, ravi := seedUsers(t, NewUserRepo(db))
	repo := NewTicketRepo(db)
	mk := func(owner uint, subject, priority, category, status string) model.Ticket {
		tk, err := repo.Create(ctx, model.Ticket{Subject: subject, Body: "b", CustomerID: owner, Priority: priority, Category: category, Status: status, TriageStatus: model.TriagePending})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	low := mk(asha.ID, "low", "low", "other", "open")
	urgent := mk(asha.ID, "urgent", "urgent", "billing", "open")
	med := mk(bela.ID, "medium", "medium", "technical", "resolved")
	high := mk(asha.ID, "high", "high", "other", "in_progress")
	if _, err := repo.Update(ctx, func() model.Ticket { h := high; h.AssigneeID = &ravi.ID; return h }()); err != nil {
		t.Fatal(err)
	}

	ids := func(q service.TicketQuery) ([]uint, int64) {
		if q.Page == 0 {
			q.Page, q.Limit = 1, 50
		}
		got, total, err := repo.List(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		out := []uint{}
		for _, tk := range got {
			out = append(out, tk.ID)
		}
		return out, total
	}
	eq := func(name string, got, want []uint) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s = %v, want %v", name, got, want)
			}
		}
	}
	got, _ := ids(service.TicketQuery{ByPriority: true})
	eq("priority order", got, []uint{urgent.ID, high.ID, med.ID, low.ID})
	got, _ = ids(service.TicketQuery{CustomerID: &asha.ID})
	eq("one customer's tickets", got, []uint{high.ID, urgent.ID, low.ID}) // most recently updated first
	got, _ = ids(service.TicketQuery{Status: "resolved"})
	eq("status", got, []uint{med.ID})
	got, _ = ids(service.TicketQuery{Category: "billing"})
	eq("category", got, []uint{urgent.ID})
	got, _ = ids(service.TicketQuery{Priority: "low"})
	eq("priority", got, []uint{low.ID})
	got, _ = ids(service.TicketQuery{AssigneeID: &ravi.ID})
	eq("assignee", got, []uint{high.ID})
	got, total := ids(service.TicketQuery{ByPriority: true, Page: 2, Limit: 3})
	eq("page 2 of 3", got, []uint{low.ID})
	if total != 4 {
		t.Errorf("total = %d, want 4 (the count ignores paging)", total)
	}
}

func TestTicketRepoMessagesAndTransaction(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	asha, _, ravi := seedUsers(t, NewUserRepo(db))
	repo := NewTicketRepo(db)
	tk, _ := repo.Create(ctx, model.Ticket{Subject: "s", Body: "b", CustomerID: asha.ID, TriageStatus: model.TriagePending})

	if _, err := repo.AddMessage(ctx, model.Message{TicketID: tk.ID, AuthorID: ravi.ID, Body: "note", Internal: true}, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tk.Status, tk.FirstReplyAt = model.StatusWaitingCustomer, &now
	if _, err := repo.AddMessage(ctx, model.Message{TicketID: tk.ID, AuthorID: ravi.ID, Body: "reply"}, &tk); err != nil {
		t.Fatal(err)
	}
	if all, _ := repo.Messages(ctx, tk.ID, true); len(all) != 2 || all[0].Body != "note" {
		t.Errorf("staff messages = %+v", all)
	}
	if pub, _ := repo.Messages(ctx, tk.ID, false); len(pub) != 1 || pub[0].Internal {
		t.Errorf("public messages = %+v, want only the reply", pub)
	}
	stored, _ := repo.Find(ctx, tk.ID)
	if stored.Status != model.StatusWaitingCustomer || stored.FirstReplyAt == nil {
		t.Errorf("ticket after reply = %+v", stored)
	}

	// All or nothing: a message that cannot be stored must not change the ticket.
	reopened := stored
	reopened.Status = model.StatusOpen
	if _, err := repo.AddMessage(ctx, model.Message{TicketID: tk.ID, AuthorID: 99999, Body: "bad author"}, &reopened); err == nil {
		t.Fatal("a message from an unknown author should fail on the foreign key")
	}
	if after, _ := repo.Find(ctx, tk.ID); after.Status != model.StatusWaitingCustomer {
		t.Errorf("status = %q after a failed AddMessage; the transaction must roll back", after.Status)
	}

	if _, err := repo.Find(ctx, 9999); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("Find unknown: %v", err)
	}
	if _, err := repo.Update(ctx, model.Ticket{ID: 9999}); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("Update unknown: %v", err)
	}
	// The database refuses a status outside the CHECK list.
	bad := stored
	bad.Status = "banana"
	if _, err := repo.Update(ctx, bad); err == nil {
		t.Error("the CHECK constraint should reject an unknown status")
	}
}
