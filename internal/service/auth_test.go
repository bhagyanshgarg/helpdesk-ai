package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

func TestRegisterAlwaysCreatesCustomerAndValidates(t *testing.T) {
	tests := []struct {
		name, uname, email, password string
		wantErr                      error
		field                        string
	}{
		{"ok", "Asha", "asha@example.com", "password1", nil, ""},
		{"email is normalised", "Asha", "  ASHA@Example.com ", "password1", nil, ""},
		{"empty name", " ", "a@example.com", "password1", &InvalidError{}, "name"},
		{"bad email", "Asha", "not-an-email", "password1", &InvalidError{}, "email"},
		{"short password", "Asha", "a@example.com", "short", &InvalidError{}, "password"},
		{"password over 72 bytes", "Asha", "a@example.com", strings.Repeat("a", 73), &InvalidError{}, "password"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, err := newAuth(newMemUsers()).Register(context.Background(), tc.uname, tc.email, tc.password)
			if tc.wantErr == nil {
				if err != nil || u.Role != model.RoleCustomer || u.Email != "asha@example.com" {
					t.Fatalf("Register = %+v, %v; want a customer with a normalised email", u, err)
				}
				if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(tc.password)) != nil {
					t.Error("password must be stored as a bcrypt hash")
				}
				return
			}
			var inv *InvalidError
			if !errors.As(err, &inv) || inv.Field != tc.field {
				t.Fatalf("err = %v, want InvalidError on %q", err, tc.field)
			}
		})
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	svc := newAuth(newMemUsers())
	if _, err := svc.Register(context.Background(), "A", "a@example.com", "password1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Register(context.Background(), "B", "A@example.com", "password1"); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("err = %v, want ErrEmailTaken", err)
	}
}

func TestCreateAccountSetsRoleButRejectsUnknownRole(t *testing.T) {
	svc := newAuth(newMemUsers())
	u, err := svc.CreateAccount(context.Background(), "Ravi", "ravi@example.com", "password1", model.RoleStaff)
	if err != nil || u.Role != model.RoleStaff {
		t.Fatalf("CreateAccount = %+v, %v", u, err)
	}
	if _, err := svc.CreateAccount(context.Background(), "X", "x@example.com", "password1", "root"); err == nil {
		t.Fatal("unknown role must be rejected")
	}
}

func TestLogin(t *testing.T) {
	tests := []struct {
		name, email, password string
		wantErr               error
	}{
		{"success", "asha@example.com", "password1", nil},
		{"success with different email case", "ASHA@example.com", "password1", nil},
		{"wrong password", "asha@example.com", "wrong-password", ErrInvalidCredentials},
		{"unknown email", "nobody@example.com", "password1", ErrInvalidCredentials},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := newAuth(newMemUsers())
			if _, err := svc.Register(context.Background(), "Asha", "asha@example.com", "password1"); err != nil {
				t.Fatal(err)
			}
			pair, err := svc.Login(context.Background(), tc.email, tc.password)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				if pair.AccessToken != "" || pair.RefreshToken != "" {
					t.Error("failed login returned a token")
				}
				return
			}
			claims, err := svc.ParseToken(pair.AccessToken)
			if err != nil || claims.UserID != 1 || claims.Role != model.RoleCustomer {
				t.Fatalf("claims = %+v, %v", claims, err)
			}
		})
	}
}

func TestParseTokenRejectsBadTokens(t *testing.T) {
	svc := newAuth(newMemUsers())
	sign := func(method jwt.SigningMethod, key any, exp time.Time) string {
		s, err := jwt.NewWithClaims(method, accessClaims{Role: "admin", RegisteredClaims: jwt.RegisteredClaims{
			Subject: "1", ExpiresAt: jwt.NewNumericDate(exp)}}).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	future := time.Now().Add(time.Hour)
	tests := []struct {
		name  string
		token string
		want  error
	}{
		{"valid", sign(jwt.SigningMethodHS256, []byte(testSecret), future), nil},
		{"expired", sign(jwt.SigningMethodHS256, []byte(testSecret), time.Now().Add(-time.Hour)), ErrTokenExpired},
		{"wrong secret", sign(jwt.SigningMethodHS256, []byte("another-secret-another-secret-0000"), future), ErrInvalidToken},
		{"other algorithm", sign(jwt.SigningMethodHS512, []byte(testSecret), future), ErrInvalidToken},
		{"garbage", "not.a.jwt", ErrInvalidToken},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.ParseToken(tc.token); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRefreshRotatesAndPicksUpRoleChange(t *testing.T) {
	users := newMemUsers()
	svc := newAuth(users)
	ctx := context.Background()
	if _, err := svc.Register(ctx, "Ravi", "ravi@example.com", "password1"); err != nil {
		t.Fatal(err)
	}
	first, err := svc.Login(ctx, "ravi@example.com", "password1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := users.UpdateRole(ctx, 1, model.RoleStaff); err != nil {
		t.Fatal(err)
	}
	second, err := svc.Refresh(ctx, first.RefreshToken)
	if err != nil || second.RefreshToken == first.RefreshToken {
		t.Fatalf("Refresh = %+v, %v; want a new refresh token", second, err)
	}
	if c, _ := svc.ParseToken(second.AccessToken); c.Role != model.RoleStaff {
		t.Errorf("role after refresh = %q, want staff", c.Role)
	}
	if _, err := svc.Refresh(ctx, first.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Fatalf("reusing the old refresh token: err = %v, want ErrInvalidRefreshToken", err)
	}
}

func TestRefreshRejectsExpiredUnknownAndLoggedOutTokens(t *testing.T) {
	svc := newAuth(newMemUsers())
	ctx := context.Background()
	if _, err := svc.Register(ctx, "A", "a@example.com", "password1"); err != nil {
		t.Fatal(err)
	}
	pair, _ := svc.Login(ctx, "a@example.com", "password1")
	if err := svc.Logout(ctx, pair.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(ctx, pair.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("after logout: err = %v", err)
	}
	if _, err := svc.Refresh(ctx, "never-issued"); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("unknown token: err = %v", err)
	}
	if err := svc.Logout(ctx, "never-issued"); err != nil {
		t.Errorf("logout of unknown token should be a no-op, got %v", err)
	}
	pair, _ = svc.Login(ctx, "a@example.com", "password1")
	svc.now = func() time.Time { return time.Now().Add(RefreshTokenTTL + time.Minute) }
	if _, err := svc.Refresh(ctx, pair.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Errorf("expired token: err = %v", err)
	}
}

func TestMe(t *testing.T) {
	svc := newAuth(newMemUsers())
	u, _ := svc.Register(context.Background(), "Asha", "a@example.com", "password1")
	if got, err := svc.Me(context.Background(), u.ID); err != nil || got.Name != "Asha" {
		t.Fatalf("Me = %+v, %v", got, err)
	}
	if _, err := svc.Me(context.Background(), 99); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("deleted account: err = %v, want ErrInvalidToken", err)
	}
}

func TestProductionBcryptCostIs12(t *testing.T) {
	u, err := NewAuthService(newMemUsers(), newMemRefresh(), testSecret).Register(context.Background(), "A", "a@example.com", "password1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u.PasswordHash, "$2a$12$") {
		t.Errorf("hash = %.7s..., want prefix $2a$12$", u.PasswordHash)
	}
}
