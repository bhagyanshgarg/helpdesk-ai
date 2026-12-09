package handler

import (
	"fmt"
	"testing"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

func TestAdminEndpointsByRole(t *testing.T) {
	e := newEnv(t)
	admin := e.admin(t, "Meera")
	staff := e.staff(t, "Ravi")
	asha := e.customer(t, "Asha")

	for _, tc := range []struct {
		name  string
		token string
		want  int
	}{
		{"admin", admin.Token, 200},
		{"staff", staff.Token, 403},
		{"customer", asha.Token, 403},
		{"anonymous", "", 401},
	} {
		t.Run("list users as "+tc.name, func(t *testing.T) {
			if rec := serveAs(e.r, tc.token, "GET", "/api/v1/admin/users", ""); rec.Code != tc.want {
				t.Errorf("= %d, want %d", rec.Code, tc.want)
			}
		})
	}
	users := decodeJSON[[]model.User](t, serveAs(e.r, admin.Token, "GET", "/api/v1/admin/users", ""))
	if len(users) != 3 {
		t.Errorf("listed %d users, want 3", len(users))
	}
}

func TestOnlyAdminCanTurnCustomerIntoStaff(t *testing.T) {
	e := newEnv(t)
	admin := e.admin(t, "Meera")
	staff := e.staff(t, "Ravi")
	asha := e.customer(t, "Asha")
	path := fmt.Sprintf("/api/v1/admin/users/%d/role", asha.ID)

	if rec := serveAs(e.r, asha.Token, "PATCH", path, `{"role":"admin"}`); rec.Code != 403 {
		t.Errorf("customer making herself admin = %d, want 403", rec.Code)
	}
	if rec := serveAs(e.r, staff.Token, "PATCH", path, `{"role":"staff"}`); rec.Code != 403 {
		t.Errorf("staff changing a role = %d, want 403", rec.Code)
	}
	if rec := serve(e.r, "PATCH", path, `{"role":"staff"}`); rec.Code != 401 {
		t.Errorf("anonymous = %d, want 401", rec.Code)
	}
	rec := serveAs(e.r, admin.Token, "PATCH", path, `{"role":"staff"}`)
	if rec.Code != 200 || decodeJSON[model.User](t, rec).Role != model.RoleStaff {
		t.Fatalf("admin promoting = %d %s", rec.Code, rec.Body.String())
	}

	// The new role is in the token Asha gets at her next login or refresh.
	login := serve(e.r, "POST", "/api/v1/auth/login", `{"email":"`+asha.Email+`","password":"`+testPassword+`"}`)
	if rec := serveAs(e.r, decodeJSON[tokenPair](t, login).Token, "GET", "/api/v1/auth/me", ""); decodeJSON[model.User](t, rec).Role != model.RoleStaff {
		t.Errorf("role after promotion = %s", rec.Body.String())
	}
}

func TestSetRoleValidation(t *testing.T) {
	e := newEnv(t)
	admin := e.admin(t, "Meera")
	asha := e.customer(t, "Asha")
	for _, tc := range []struct {
		name, path, body string
		want             int
		code             string
	}{
		{"unknown role", fmt.Sprintf("/api/v1/admin/users/%d/role", asha.ID), `{"role":"root"}`, 400, "VALIDATION_FAILED"},
		{"missing role", fmt.Sprintf("/api/v1/admin/users/%d/role", asha.ID), `{}`, 400, "VALIDATION_FAILED"},
		{"unknown user", "/api/v1/admin/users/9999/role", `{"role":"staff"}`, 404, "NOT_FOUND"},
		{"bad id", "/api/v1/admin/users/abc/role", `{"role":"staff"}`, 400, "VALIDATION_FAILED"},
		{"own role", fmt.Sprintf("/api/v1/admin/users/%d/role", admin.ID), `{"role":"customer"}`, 409, "CONFLICT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := serveAs(e.r, admin.Token, "PATCH", tc.path, tc.body)
			if rec.Code != tc.want || errCode(rec) != tc.code {
				t.Errorf("= %d %s, want %d %s", rec.Code, rec.Body.String(), tc.want, tc.code)
			}
		})
	}
}

var _ = model.RoleAdmin
