package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

const (
	BcryptCost      = 12
	AccessTokenTTL  = 15 * time.Minute
	RefreshTokenTTL = 7 * 24 * time.Hour

	minPasswordLength = 8
	maxPasswordBytes  = 72 // bcrypt ignores (and newer versions reject) anything longer
)

var (
	ErrEmailTaken          = errors.New("email already registered")
	ErrInvalidCredentials  = errors.New("invalid email or password")
	ErrInvalidToken        = errors.New("invalid token")
	ErrTokenExpired        = errors.New("token expired")
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
)

// UserRepository is what the services need from user storage.
type UserRepository interface {
	// Create stores the user; it returns ErrEmailTaken if the email exists.
	Create(ctx context.Context, u model.User) (model.User, error)
	// FindByEmail and FindByID return ErrNotFound when there is no such user.
	FindByEmail(ctx context.Context, email string) (model.User, error)
	FindByID(ctx context.Context, id uint) (model.User, error)
	List(ctx context.Context) ([]model.User, error)
	// UpdateRole changes the role and returns the user; ErrNotFound if there is no such user.
	UpdateRole(ctx context.Context, id uint, role string) (model.User, error)
}

// RefreshTokenRepository stores hashed refresh tokens.
type RefreshTokenRepository interface {
	Create(ctx context.Context, t model.RefreshToken) error
	// Consume deletes the token and returns it in one step, so a token can be
	// used only once. It returns ErrNotFound if there is no such token.
	Consume(ctx context.Context, hash string) (model.RefreshToken, error)
	Delete(ctx context.Context, hash string) error
}

// TokenPair is what login and refresh hand back.
type TokenPair struct {
	AccessToken  string
	RefreshToken string
}

// Claims is what a verified access token tells us about the caller.
type Claims struct {
	UserID uint
	Role   string
}

type accessClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

type AuthService struct {
	timingOnce sync.Once
	timing     []byte
	users      UserRepository
	refresh    RefreshTokenRepository
	secret     []byte
	cost       int
	now        func() time.Time
}

// AuthOption changes how an AuthService is built; tests use WithBcryptCost to stay fast.
type AuthOption func(*AuthService)

// WithBcryptCost sets the bcrypt cost. Production keeps the default, BcryptCost (12).
func WithBcryptCost(cost int) AuthOption { return func(s *AuthService) { s.cost = cost } }

func NewAuthService(users UserRepository, refresh RefreshTokenRepository, jwtSecret string, opts ...AuthOption) *AuthService {
	s := &AuthService{users: users, refresh: refresh, secret: []byte(jwtSecret), cost: BcryptCost, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Register is the public sign-up: it always creates a customer.
func (s *AuthService) Register(ctx context.Context, name, email, password string) (model.User, error) {
	return s.CreateAccount(ctx, name, email, password, model.RoleCustomer)
}

// CreateAccount creates a user with a bcrypt-hashed password and the given
// role. It is not reachable from the public API; the seed command uses it to
// create the first admin and the demo staff.
func (s *AuthService) CreateAccount(ctx context.Context, name, email, password, role string) (model.User, error) {
	name = strings.TrimSpace(name)
	email = normalizeEmail(email)
	if name == "" || len(name) > 120 {
		return model.User{}, &InvalidError{Field: "name", Message: "must be 1 to 120 characters"}
	}
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
		return model.User{}, &InvalidError{Field: "email", Message: "must be a valid email address"}
	}
	if len(password) < minPasswordLength {
		return model.User{}, &InvalidError{Field: "password", Message: "must be at least 8 characters"}
	}
	if len(password) > maxPasswordBytes {
		return model.User{}, &InvalidError{Field: "password", Message: "must be at most 72 bytes"}
	}
	if !ValidRole(role) {
		return model.User{}, &InvalidError{Field: "role", Message: "must be customer, staff or admin"}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.cost)
	if err != nil {
		return model.User{}, err
	}
	return s.users.Create(ctx, model.User{Name: name, Email: email, PasswordHash: string(hash), Role: role})
}

// ValidRole reports whether role is one of the three roles.
func ValidRole(role string) bool {
	return role == model.RoleCustomer || role == model.RoleStaff || role == model.RoleAdmin
}

// Login checks the password and returns an access token (JWT, HS256, claims
// sub, role, iat, exp) and a refresh token. Unknown email and wrong password
// return the same error, so callers cannot tell which accounts exist.
func (s *AuthService) Login(ctx context.Context, email, password string) (TokenPair, error) {
	u, err := s.users.FindByEmail(ctx, normalizeEmail(email))
	if errors.Is(err, ErrNotFound) {
		// Spend the same time as a real check so timing does not reveal the email.
		_ = bcrypt.CompareHashAndPassword(s.timingHash(), []byte(password))
		return TokenPair{}, ErrInvalidCredentials
	}
	if err != nil {
		return TokenPair{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return TokenPair{}, ErrInvalidCredentials
	}
	return s.issue(ctx, u)
}

// Refresh exchanges a refresh token for a new pair. The old token is deleted
// as it is read, so it works exactly once. The role is re-read from the
// database, so a promotion or demotion takes effect at the next refresh.
func (s *AuthService) Refresh(ctx context.Context, rawToken string) (TokenPair, error) {
	rt, err := s.refresh.Consume(ctx, hashToken(rawToken))
	if errors.Is(err, ErrNotFound) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	if err != nil {
		return TokenPair{}, err
	}
	if !rt.ExpiresAt.After(s.now()) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	u, err := s.users.FindByID(ctx, rt.UserID)
	if errors.Is(err, ErrNotFound) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	if err != nil {
		return TokenPair{}, err
	}
	return s.issue(ctx, u)
}

// Logout deletes the refresh token. An unknown token is not an error.
func (s *AuthService) Logout(ctx context.Context, rawToken string) error {
	return s.refresh.Delete(ctx, hashToken(rawToken))
}

// Me returns the user behind a verified access token.
func (s *AuthService) Me(ctx context.Context, id uint) (model.User, error) {
	u, err := s.users.FindByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return model.User{}, ErrInvalidToken // the account was deleted after the token was issued
	}
	return u, err
}

// ParseToken verifies an access token: HS256 only, a valid signature, and an
// expiry that has not passed. It returns ErrTokenExpired or ErrInvalidToken.
func (s *AuthService) ParseToken(token string) (Claims, error) {
	var claims accessClaims
	_, err := jwt.ParseWithClaims(token, &claims,
		func(*jwt.Token) (any, error) { return s.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(s.now),
	)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return Claims{}, ErrTokenExpired
	}
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	id, err := strconv.ParseUint(claims.Subject, 10, 64)
	if err != nil || id == 0 {
		return Claims{}, ErrInvalidToken
	}
	return Claims{UserID: uint(id), Role: claims.Role}, nil
}

func (s *AuthService) issue(ctx context.Context, u model.User) (TokenPair, error) {
	now := s.now()
	access, err := jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims{
		Role: u.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatUint(uint64(u.ID), 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(AccessTokenTTL)),
		},
	}).SignedString(s.secret)
	if err != nil {
		return TokenPair{}, err
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return TokenPair{}, err
	}
	refresh := base64.RawURLEncoding.EncodeToString(raw)
	err = s.refresh.Create(ctx, model.RefreshToken{UserID: u.ID, TokenHash: hashToken(refresh), ExpiresAt: now.Add(RefreshTokenTTL)})
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{AccessToken: access, RefreshToken: refresh}, nil
}

// hashToken is the SHA-256 hex digest stored in place of the token.
func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// timingHash is a valid bcrypt hash at the service's cost, made on first use
// (not at package init, so importing the package stays fast) and used only to
// equalise login timing for unknown emails.
func (s *AuthService) timingHash() []byte {
	s.timingOnce.Do(func() {
		s.timing, _ = bcrypt.GenerateFromPassword([]byte("not-a-real-password"), s.cost)
	})
	return s.timing
}
