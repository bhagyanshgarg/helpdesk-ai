package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/testutil"
)

// Fakes cannot catch SQL or migration mistakes, so these run against real PostgreSQL.
func TestUserRepoAgainstPostgres(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	users := NewUserRepo(db)

	u, err := users.Create(ctx, model.User{Name: "Asha", Email: "asha@example.com", PasswordHash: "h", Role: model.RoleCustomer})
	if err != nil || u.ID == 0 || u.CreatedAt.IsZero() {
		t.Fatalf("Create = %+v, %v", u, err)
	}
	// The unique index, not a check-then-insert, rejects the duplicate.
	if _, err := users.Create(ctx, model.User{Name: "Asha 2", Email: "asha@example.com", PasswordHash: "h", Role: model.RoleCustomer}); !errors.Is(err, service.ErrEmailTaken) {
		t.Fatalf("duplicate email: err = %v, want ErrEmailTaken", err)
	}
	if got, err := users.FindByEmail(ctx, "asha@example.com"); err != nil || got.ID != u.ID {
		t.Fatalf("FindByEmail = %+v, %v", got, err)
	}
	if got, err := users.FindByID(ctx, u.ID); err != nil || got.Name != "Asha" {
		t.Fatalf("FindByID = %+v, %v", got, err)
	}
	if _, err := users.FindByEmail(ctx, "nobody@example.com"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("FindByEmail unknown: err = %v", err)
	}
	if _, err := users.FindByID(ctx, 9999); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("FindByID unknown: err = %v", err)
	}
	if got, err := users.UpdateRole(ctx, u.ID, model.RoleStaff); err != nil || got.Role != model.RoleStaff {
		t.Fatalf("UpdateRole = %+v, %v", got, err)
	}
	if _, err := users.UpdateRole(ctx, 9999, model.RoleStaff); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("UpdateRole unknown: err = %v", err)
	}
	// The database itself refuses a role outside the CHECK constraint.
	if _, err := users.UpdateRole(ctx, u.ID, "root"); err == nil {
		t.Fatal("the CHECK constraint should reject an unknown role")
	}
	all, err := users.List(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %+v, %v", all, err)
	}
}

func TestRefreshTokenRepoAgainstPostgres(t *testing.T) {
	db := testutil.DB(t, "repository")
	ctx := context.Background()
	u, err := NewUserRepo(db).Create(ctx, model.User{Name: "A", Email: "a@example.com", PasswordHash: "h", Role: model.RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}
	tokens := NewRefreshTokenRepo(db)
	for _, h := range []string{"hash-1", "hash-2"} {
		if err := tokens.Create(ctx, model.RefreshToken{UserID: u.ID, TokenHash: h}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := tokens.Consume(ctx, "hash-1"); err != nil || got.UserID != u.ID {
		t.Fatalf("Consume = %+v, %v", got, err)
	}
	if _, err := tokens.Consume(ctx, "hash-1"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("second Consume: err = %v, want ErrNotFound (single use)", err)
	}
	if err := tokens.Delete(ctx, "hash-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.Consume(ctx, "hash-2"); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("Consume after Delete: err = %v", err)
	}
	if err := tokens.Delete(ctx, "never-existed"); err != nil {
		t.Fatalf("Delete of unknown token should be a no-op, got %v", err)
	}
}
