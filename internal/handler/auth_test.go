package handler

import (
	"fmt"
	"testing"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

func TestRegisterAlwaysCreatesCustomer(t *testing.T) {
	r := newTestRouter(t)
	// A client cannot pick its own role: unknown JSON fields are ignored.
	rec := serve(r, "POST", "/api/v1/auth/register", `{"name":"Asha","email":"asha@example.com","password":"password1","role":"admin"}`)
	if rec.Code != 201 {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	u := decodeJSON[model.User](t, rec)
	if u.Role != model.RoleCustomer || u.Name != "Asha" {
		t.Fatalf("user = %+v, want a customer", u)
	}
	if body := rec.Body.String(); len(body) == 0 || contains(body, "password") {
		t.Errorf("response leaks password data: %s", body)
	}
}

func TestAuthEndpoints(t *testing.T) {
	r := newTestRouter(t)
	reg := `{"name":"Asha","email":"asha@example.com","password":"password1"}`
	tests := []struct {
		name, method, path, body string
		want                     int
		code                     string
	}{
		{"register ok", "POST", "/api/v1/auth/register", reg, 201, ""},
		{"register duplicate", "POST", "/api/v1/auth/register", reg, 409, "CONFLICT"},
		{"register without name", "POST", "/api/v1/auth/register", `{"email":"b@example.com","password":"password1"}`, 400, "VALIDATION_FAILED"},
		{"register bad email", "POST", "/api/v1/auth/register", `{"name":"B","email":"nope","password":"password1"}`, 400, "VALIDATION_FAILED"},
		{"register short password", "POST", "/api/v1/auth/register", `{"name":"B","email":"b@example.com","password":"1"}`, 400, "VALIDATION_FAILED"},
		{"register malformed json", "POST", "/api/v1/auth/register", `{`, 400, "VALIDATION_FAILED"},
		{"login ok", "POST", "/api/v1/auth/login", `{"email":"asha@example.com","password":"password1"}`, 200, ""},
		{"login wrong password", "POST", "/api/v1/auth/login", `{"email":"asha@example.com","password":"nope-nope"}`, 401, "UNAUTHORIZED"},
		{"login unknown user", "POST", "/api/v1/auth/login", `{"email":"x@example.com","password":"password1"}`, 401, "UNAUTHORIZED"},
		{"login empty body", "POST", "/api/v1/auth/login", `{}`, 400, "VALIDATION_FAILED"},
		{"refresh unknown token", "POST", "/api/v1/auth/refresh", `{"refresh_token":"nope"}`, 401, "UNAUTHORIZED"},
		{"refresh empty body", "POST", "/api/v1/auth/refresh", `{}`, 400, "VALIDATION_FAILED"},
		{"logout empty body", "POST", "/api/v1/auth/logout", `{}`, 400, "VALIDATION_FAILED"},
		{"me without token", "GET", "/api/v1/auth/me", "", 401, "UNAUTHORIZED"},
		{"unknown route", "GET", "/api/v1/nothing", "", 404, "NOT_FOUND"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := serve(r, tc.method, tc.path, tc.body)
			if rec.Code != tc.want || errCode(rec) != tc.code {
				t.Fatalf("%s %s = %d %s, want %d %q", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want, tc.code)
			}
		})
	}
}

func TestRefreshRotationLogoutAndMe(t *testing.T) {
	e := newEnv(t)
	asha := e.customer(t, "Asha")
	if rec := serveAs(e.r, asha.Token, "GET", "/api/v1/auth/me", ""); rec.Code != 200 || decodeJSON[model.User](t, rec).Email != asha.Email {
		t.Fatalf("me = %d %s", rec.Code, rec.Body.String())
	}
	login := serve(e.r, "POST", "/api/v1/auth/login", `{"email":"`+asha.Email+`","password":"`+testPassword+`"}`)
	first := decodeJSON[tokenPair](t, login)
	body := func(tok string) string { return fmt.Sprintf(`{"refresh_token":%q}`, tok) }

	rec := serve(e.r, "POST", "/api/v1/auth/refresh", body(first.RefreshToken))
	second := decodeJSON[tokenPair](t, rec)
	if rec.Code != 200 || second.RefreshToken == "" || second.RefreshToken == first.RefreshToken {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(e.r, "POST", "/api/v1/auth/refresh", body(first.RefreshToken)); rec.Code != 401 {
		t.Errorf("reusing a rotated refresh token = %d, want 401", rec.Code)
	}
	if rec := serve(e.r, "POST", "/api/v1/auth/logout", body(second.RefreshToken)); rec.Code != 204 {
		t.Errorf("logout = %d, want 204", rec.Code)
	}
	if rec := serve(e.r, "POST", "/api/v1/auth/refresh", body(second.RefreshToken)); rec.Code != 401 {
		t.Errorf("refresh after logout = %d, want 401", rec.Code)
	}
}

func TestAuthHeaderMustBeBearer(t *testing.T) {
	e := newEnv(t)
	asha := e.customer(t, "Asha")
	for _, tc := range []struct{ name, header string }{
		{"basic scheme", "Basic " + asha.Token},
		{"no scheme", asha.Token},
		{"two spaces", "Bearer  " + asha.Token},
		{"garbage token", "Bearer abc.def.ghi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, rec := newReq("GET", "/api/v1/auth/me", tc.header)
			e.r.ServeHTTP(rec, req)
			if rec.Code != 401 {
				t.Errorf("status = %d, want 401", rec.Code)
			}
		})
	}
}
