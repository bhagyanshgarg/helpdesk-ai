package repository

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"strings"
	"testing"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/testutil"
)

func TestOrQuery(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"password reset", "password | reset"},
		{"  Reset EMAIL  not arriving!! ", "reset | email | not | arriving"},
		{"a b c", ""}, // one-letter words are noise
		{"", ""},
		{"x' OR 1=1; DROP TABLE tickets;--", "or | drop | table | tickets"}, // only letters and digits survive
		{"don't & | ! ( ) :*", "don"},                                       // tsquery operators are stripped
		{"reset reset RESET", "reset"},                                      // duplicates collapse
		{"ñandú café", "ñandú | café"},                                      // not only ASCII
		{strings.Repeat("word ", 5) + "a1 b2 c3 d4 e5 f6 g7 h8 i9", "word | a1 | b2 | c3 | d4 | e5 | f6 | g7 | h8 | i9"},
	} {
		if got := orQuery(tc.in); got != tc.want {
			t.Errorf("orQuery(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if n := strings.Count(orQuery(strings.Repeat("alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi ", 2)), "|"); n > 11 {
		t.Errorf("at most 12 words are used, got %d separators", n)
	}
}

func TestSearchAgainstPostgres(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	asha, _, ravi := seedUsers(t, NewUserRepo(db))
	tickets, kb, search := NewTicketRepo(db), NewKBRepo(db), NewSearchRepo(db)

	mk := func(subject, body, status string) model.Ticket {
		tk, err := tickets.Create(ctx, model.Ticket{Subject: subject, Body: body, CustomerID: asha.ID, Status: status, Category: "account", TriageStatus: model.TriageDone})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	reply := func(tk model.Ticket, author uint, body string, internal bool) {
		if _, err := tickets.AddMessage(ctx, model.Message{TicketID: tk.ID, AuthorID: author, Body: body, Internal: internal}, nil); err != nil {
			t.Fatal(err)
		}
	}
	solved := mk("Cannot reset password", "SECRET-CUSTOMER-TEXT: my reset email never shows up", "resolved")
	reply(solved, asha.ID, "customer chatter that is not a resolution", false)
	reply(solved, ravi.ID, "Reset emails can land in spam. Check there first.", false)
	reply(solved, ravi.ID, "INTERNAL: customer is a VIP", true)
	closed := mk("Password reset link expired", "link expired before I clicked", "closed")
	open := mk("Reset my password please", "still open ticket about reset", "open")
	mk("Invoice is wrong", "billing problem", "resolved")

	found, err := search.SimilarResolved(ctx, "reset email not arriving", 5)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uint
	for _, f := range found {
		ids = append(ids, f.ID)
		if f.ID == open.ID {
			t.Errorf("an open ticket was returned as a resolved one: %+v", f)
		}
	}
	if len(found) < 2 || found[0].ID != solved.ID {
		t.Fatalf("results = %v, want the best match first (%d) and %d included", ids, solved.ID, closed.ID)
	}
	if found[0].Resolution != "Reset emails can land in spam. Check there first." {
		t.Errorf("resolution = %q, want the last PUBLIC STAFF message (not the customer's, not the internal note)", found[0].Resolution)
	}
	for _, f := range found {
		if strings.Contains(f.Subject+f.Resolution, "SECRET-CUSTOMER-TEXT") || strings.Contains(f.Resolution, "INTERNAL") {
			t.Errorf("result leaks private text: %+v", f)
		}
	}
	if got, _ := search.SimilarResolved(ctx, "reset", 1); len(got) != 1 {
		t.Errorf("limit not applied: %d results", len(got))
	}
	if got, err := search.SimilarResolved(ctx, "'; DROP TABLE tickets;--", 5); err != nil || len(got) != 0 {
		t.Errorf("hostile text = %v, %v; want no results and no error", got, err)
	}
	if got, err := search.SimilarResolved(ctx, "   ", 5); err != nil || len(got) != 0 {
		t.Errorf("blank query = %v, %v", got, err)
	}
	if n, _ := countTickets(db); n != 4 {
		t.Error("tickets table was damaged by a hostile query")
	}

	a1, _ := kb.Create(ctx, model.KBArticle{Title: "Password reset", Body: "Reset emails can land in spam."})
	kb.Create(ctx, model.KBArticle{Title: "Refund policy", Body: "Refunds are handled by the billing team within 14 days."})
	hits, err := search.SearchKB(ctx, "password reset email", 5)
	if err != nil || len(hits) != 1 || hits[0].ID != a1.ID {
		t.Fatalf("SearchKB = %+v, %v", hits, err)
	}
	if hits, _ := search.SearchKB(ctx, "refund", 5); len(hits) != 1 || hits[0].Title != "Refund policy" {
		t.Errorf("stemming should find 'Refunds' for 'refund': %+v", hits)
	}
	if hits, _ := search.SearchKB(ctx, "quantum", 5); len(hits) != 0 {
		t.Errorf("no match expected: %+v", hits)
	}
}

func TestKBRepoCRUDAndSearch(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	kb := NewKBRepo(db)
	a, err := kb.Create(ctx, model.KBArticle{Title: "Zebra", Body: "Stripes"})
	if err != nil || a.ID == 0 || a.UpdatedAt.IsZero() {
		t.Fatalf("Create = %+v, %v", a, err)
	}
	b, _ := kb.Create(ctx, model.KBArticle{Title: "Apple", Body: "Fruit and refund notes"})
	all, _ := kb.List(ctx, "")
	if len(all) != 2 || all[0].Title != "Apple" {
		t.Errorf("List sorts by title: %+v", all)
	}
	if found, _ := kb.List(ctx, "refund"); len(found) != 1 || found[0].ID != b.ID {
		t.Errorf("List(search) = %+v", found)
	}
	up, err := kb.Update(ctx, model.KBArticle{ID: a.ID, Title: "Zebra 2", Body: "More stripes"})
	if err != nil || up.Title != "Zebra 2" || !up.UpdatedAt.After(a.UpdatedAt) {
		t.Fatalf("Update = %+v, %v", up, err)
	}
	if _, err := kb.Update(ctx, model.KBArticle{ID: 999, Title: "x", Body: "y"}); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("Update unknown: %v", err)
	}
	if _, err := kb.Find(ctx, 999); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("Find unknown: %v", err)
	}
	if err := kb.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := kb.Delete(ctx, a.ID); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("second Delete: %v", err)
	}
}

func countTickets(db *gorm.DB) (int64, error) {
	var n int64
	err := db.Model(&model.Ticket{}).Count(&n).Error
	return n, err
}
