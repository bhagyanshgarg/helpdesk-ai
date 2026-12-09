// Command seed creates the first admin (and, in later milestones, the demo
// data). It is safe to run more than once: accounts that already exist are skipped.
//
//	go run ./cmd/seed
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/config"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/database"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/repository"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/migrations"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run() error {
	email := flag.String("admin-email", "admin@helpdesk.local", "email of the first admin")
	password := flag.String("password", "Password123!", "password for every seeded account (demo only; change it)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := database.Connect(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()
	if err := database.Migrate(db, migrations.FS); err != nil {
		return err
	}
	ctx := context.Background()
	users := repository.NewUserRepo(db)
	auth := service.NewAuthService(users, repository.NewRefreshTokenRepo(db), cfg.JWTSecret)

	ids := map[string]uint{}
	for _, a := range accounts {
		addr := a.Email
		if a.Role == model.RoleAdmin {
			addr = *email
		}
		u, err := auth.CreateAccount(ctx, a.Name, addr, *password, a.Role)
		switch {
		case errors.Is(err, service.ErrEmailTaken):
			u, err = users.FindByEmail(ctx, addr)
			if err != nil {
				return err
			}
			fmt.Println("exists:  ", addr)
		case err != nil:
			return err
		default:
			fmt.Printf("created: %s (%s)\n", addr, a.Role)
		}
		ids[a.Email] = u.ID
	}

	// Demo data is added only to an empty knowledge base / ticket table, so
	// running the seed again never duplicates it.
	var n int64
	if err := db.Model(&model.KBArticle{}).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		kb := repository.NewKBRepo(db)
		for _, a := range articles {
			if _, err := kb.Create(ctx, model.KBArticle{Title: a.Title, Body: a.Body}); err != nil {
				return err
			}
		}
		fmt.Printf("created: %d knowledge-base articles\n", len(articles))
	}
	if err := db.Model(&model.Ticket{}).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		if err := seedPastTickets(ctx, repository.NewTicketRepo(db), ids); err != nil {
			return err
		}
		fmt.Printf("created: %d resolved tickets with replies\n", len(past))
	}
	return nil
}

// seedPastTickets creates resolved tickets, each answered by staff, so the
// agent's similar-ticket search has something to find.
func seedPastTickets(ctx context.Context, tickets *repository.TicketRepo, ids map[string]uint) error {
	customers := []uint{ids["asha@example.com"], ids["karan@example.com"]}
	staff := []uint{ids["ravi@helpdesk.local"], ids["sana@helpdesk.local"]}
	for i, p := range past {
		t, err := tickets.Create(ctx, model.Ticket{
			Subject: p.Subject, Body: p.Body, Category: p.Category, Priority: p.Priority,
			CustomerID: customers[i%2], Status: model.StatusOpen, TriageStatus: model.TriageDone,
		})
		if err != nil {
			return err
		}
		if _, err := tickets.AddMessage(ctx, model.Message{TicketID: t.ID, AuthorID: staff[i%2], Body: p.Reply}, nil); err != nil {
			return err
		}
		now := time.Now()
		t.Status, t.FirstReplyAt, t.ResolvedAt = model.StatusResolved, &now, &now
		if _, err := tickets.Update(ctx, t); err != nil {
			return err
		}
	}
	return nil
}
