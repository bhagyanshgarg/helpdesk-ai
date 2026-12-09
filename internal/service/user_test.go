package service

import (
	"context"
	"errors"
	"testing"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

func TestUserServiceRoleRules(t *testing.T) {
	users := newMemUsers()
	auth := newAuth(users)
	ctx := context.Background()
	admin, _ := auth.CreateAccount(ctx, "Meera", "meera@example.com", "password1", model.RoleAdmin)
	cust, _ := auth.Register(ctx, "Asha", "asha@example.com", "password1")
	svc := NewUserService(users)
	adminU := CurrentUser{ID: admin.ID, Role: model.RoleAdmin}

	tests := []struct {
		name  string
		actor CurrentUser
		id    uint
		role  string
		want  error
	}{
		{"admin promotes customer", adminU, cust.ID, model.RoleStaff, nil},
		{"staff cannot", CurrentUser{ID: 9, Role: model.RoleStaff}, cust.ID, model.RoleAdmin, ErrForbidden},
		{"customer cannot", CurrentUser{ID: cust.ID, Role: model.RoleCustomer}, cust.ID, model.RoleAdmin, ErrForbidden},
		{"unknown user", adminU, 999, model.RoleStaff, ErrNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, err := svc.SetRole(ctx, tc.actor, tc.id, tc.role)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if err == nil && u.Role != tc.role {
				t.Errorf("role = %q, want %q", u.Role, tc.role)
			}
		})
	}
	var inv *InvalidError
	if _, err := svc.SetRole(ctx, adminU, cust.ID, "root"); !errors.As(err, &inv) {
		t.Errorf("unknown role: err = %v", err)
	}
	var conflict *ConflictError
	if _, err := svc.SetRole(ctx, adminU, admin.ID, model.RoleCustomer); !errors.As(err, &conflict) {
		t.Errorf("changing own role: err = %v, want ConflictError", err)
	}
	if _, err := svc.List(ctx, CurrentUser{Role: model.RoleStaff}); !errors.Is(err, ErrForbidden) {
		t.Errorf("staff listing users: err = %v", err)
	}
	if list, err := svc.List(ctx, adminU); err != nil || len(list) != 2 {
		t.Errorf("admin list = %v, %v", list, err)
	}
}
