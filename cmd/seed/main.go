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
	auth := service.NewAuthService(repository.NewUserRepo(db), repository.NewRefreshTokenRepo(db), cfg.JWTSecret)

	_, err = auth.CreateAccount(ctx, "Meera (admin)", *email, *password, model.RoleAdmin)
	switch {
	case errors.Is(err, service.ErrEmailTaken):
		fmt.Println("admin already exists:", *email)
	case err != nil:
		return err
	default:
		fmt.Println("created admin:", *email)
	}
	return nil
}
