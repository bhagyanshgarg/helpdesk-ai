package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/ai"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/repository"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/testutil"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/triage"
)

const (
	testSecret   = "0123456789abcdef0123456789abcdef"
	testPassword = "password1"
)

// testEnv is the real router on a real (empty) PostgreSQL schema, wired like
// cmd/api/main.go. These tests are skipped with -short or without TEST_DATABASE_URL.
type testEnv struct {
	r    *gin.Engine
	db   *gorm.DB
	auth *service.AuthService
	pool *triage.Pool
	llm  *fakeModel
}

// fakeModel stands in for Ollama: it searches, sets "account"/"high", drafts a
// reply and summarises. Set fail to make every run fail, and gate to hold runs
// until the test releases them.
type fakeModel struct {
	fail atomic.Bool
	gate chan struct{}
	runs atomic.Int32
}

func (m *fakeModel) Chat(_ context.Context, msgs []ai.Message, _ []ai.Tool) (ai.Message, error) {
	m.runs.Add(1)
	if m.gate != nil {
		<-m.gate
	}
	if m.fail.Load() {
		return ai.Message{}, errors.New("llm status 500: boom")
	}
	if msgs[len(msgs)-1].Role == "tool" {
		return ai.Message{Role: "assistant", Content: "Customer cannot reset password."}, nil
	}
	call := func(id, name, args string) ai.ToolCall {
		return ai.ToolCall{ID: id, Type: "function", Function: ai.FunctionCall{Name: name, Arguments: args}}
	}
	return ai.Message{Role: "assistant", ToolCalls: []ai.ToolCall{
		call("1", "search_kb", `{"query":"password reset"}`),
		call("2", "set_triage", `{"category":"account","priority":"high"}`),
		call("3", "draft_reply", `{"reply":"Hi, reset emails can land in spam. Please check there."}`),
	}}, nil
}

func newTestRouter(t *testing.T) *gin.Engine { return newEnv(t).r }

func newEnv(t *testing.T) *testEnv { return newEnvWith(t, Options{}) }

func newEnvWith(t *testing.T, opts Options) *testEnv {
	t.Helper()
	db := testutil.DB(t, "handler")
	gin.SetMode(gin.TestMode)
	users := repository.NewUserRepo(db)
	auth := service.NewAuthService(users, repository.NewRefreshTokenRepo(db), testSecret, service.WithBcryptCost(4))
	ticketRepo, draftRepo := repository.NewTicketRepo(db), repository.NewDraftRepo(db)
	tickets := service.NewTicketService(ticketRepo, users)

	// The real pool, store and search, with a scripted model instead of Ollama.
	llm := &fakeModel{}
	pool := triage.NewPool(llm, repository.NewSearchRepo(db), repository.NewTriageStore(db), 1,
		triage.WithModel("fake-model"), triage.WithTimeout(10*time.Second))
	tickets.SetQueue(pool)
	t.Cleanup(func() {
		grace, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		pool.Stop(grace)
	})

	deps := Deps{
		Auth:    NewAuthHandler(auth),
		Admin:   NewAdminHandler(service.NewUserService(users), service.NewStatsService(draftRepo)),
		Tickets: NewTicketHandler(tickets),
		KB:      NewKBHandler(service.NewKBService(repository.NewKBRepo(db))),
		Drafts:  NewDraftHandler(service.NewDraftService(draftRepo, ticketRepo), tickets),
	}
	return &testEnv{db: db, auth: auth, pool: pool, llm: llm, r: NewRouter(deps, opts)}
}

type tokenPair struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
}

// account is a logged-in test user.
type account struct {
	ID    uint
	Email string
	Token string
}

// user creates an account with the role (through the service, as the seed
// command does) and logs in over HTTP.
func (e *testEnv) user(t *testing.T, name, role string) account {
	t.Helper()
	email := strings.ToLower(name) + "@example.com"
	u, err := e.auth.CreateAccount(context.Background(), name, email, testPassword, role)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	rec := serve(e.r, "POST", "/api/v1/auth/login", `{"email":"`+email+`","password":"`+testPassword+`"}`)
	var p tokenPair
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Token == "" {
		t.Fatalf("login %s: %d %s", name, rec.Code, rec.Body.String())
	}
	return account{ID: u.ID, Email: email, Token: p.Token}
}

func (e *testEnv) customer(t *testing.T, name string) account {
	return e.user(t, name, model.RoleCustomer)
}
func (e *testEnv) staff(t *testing.T, name string) account { return e.user(t, name, model.RoleStaff) }
func (e *testEnv) admin(t *testing.T, name string) account { return e.user(t, name, model.RoleAdmin) }

func serve(r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	return serveAs(r, "", method, path, body)
}

// serveAs sends the request with "Authorization: Bearer <token>" (none if token is empty).
func serveAs(r http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// errCode returns the "code" of an error body ("" if it is not one).
func errCode(rec *httptest.ResponseRecorder) string {
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return e.Code
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("bad body %q: %v", rec.Body.String(), err)
	}
	return v
}

func contains(s, sub string) bool { return strings.Contains(strings.ToLower(s), sub) }

// newReq builds a request with a raw Authorization header value.
func newReq(method, path, authHeader string) (*http.Request, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	return req, httptest.NewRecorder()
}
