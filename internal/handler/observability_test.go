package handler

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/gin-gonic/gin"
)

// bareRouter needs no database: probes and middleware do not touch storage.
func bareRouter(opts Options) (*gin.Engine, *observer.ObservedLogs) {
	gin.SetMode(gin.TestMode)
	core, logs := observer.New(zapcore.DebugLevel)
	opts.Logger = zap.New(core)
	return NewRouter(Deps{Auth: NewAuthHandler(nil), Admin: NewAdminHandler(nil, nil), Tickets: NewTicketHandler(nil), KB: NewKBHandler(nil), Drafts: NewDraftHandler(nil, nil)}, opts), logs
}

func TestRequestIDHeaderMatchesLogLine(t *testing.T) {
	r, logs := bareRouter(Options{})
	rec := serve(r, "GET", "/api/v1/nothing-here", "")
	id := rec.Header().Get("X-Request-ID")
	if len(id) != 32 {
		t.Fatalf("X-Request-ID = %q, want a generated 32-char id", id)
	}
	entries := logs.FilterMessage("request").All()
	if len(entries) != 1 {
		t.Fatalf("got %d request log lines, want exactly 1", len(entries))
	}
	f := entries[0].ContextMap()
	if f["request_id"] != id || f["method"] != "GET" || f["path"] != "/api/v1/nothing-here" || f["status"] != int64(404) {
		t.Errorf("log fields = %v (id %s)", f, id)
	}
}

func TestRequestIDKeepsSaneCallerIDAndReplacesBadOnes(t *testing.T) {
	r, _ := bareRouter(Options{})
	for _, tc := range []struct {
		name, in string
		keep     bool
	}{
		{"sane", "abc-123_X.y", true},
		{"newline", "abc\nforged line", false},
		{"too long", strings.Repeat("a", 65), false},
		{"space", "a b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/healthz", nil)
			req.Header.Set("X-Request-ID", tc.in)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			got := rec.Header().Get("X-Request-ID")
			if (got == tc.in) != tc.keep || got == "" {
				t.Errorf("in %q -> %q, keep=%v", tc.in, got, tc.keep)
			}
		})
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	r, _ := bareRouter(Options{})
	for _, path := range []string{"/healthz", "/api/v1/nothing", "/api/v1/auth/me"} {
		rec := serve(r, "GET", path, "")
		for _, h := range []string{"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy", "Strict-Transport-Security", "Cache-Control"} {
			if rec.Header().Get(h) == "" {
				t.Errorf("%s (%d) is missing %s", path, rec.Code, h)
			}
		}
	}
}

func TestHealthzAndReadyz(t *testing.T) {
	var readyErr error
	r, logs := bareRouter(Options{Ready: func(context.Context) error { return readyErr }})
	if rec := serve(r, "GET", "/healthz", ""); rec.Code != 200 {
		t.Fatalf("healthz = %d", rec.Code)
	}
	if rec := serve(r, "GET", "/readyz", ""); rec.Code != 200 {
		t.Fatalf("ready = %d, want 200", rec.Code)
	}
	readyErr = errors.New("connection refused")
	rec := serve(r, "GET", "/readyz", "")
	if rec.Code != 503 || strings.Contains(rec.Body.String(), "refused") {
		t.Fatalf("not ready = %d %s, want 503 without internals", rec.Code, rec.Body.String())
	}
	if serve(r, "GET", "/healthz", "").Code != 200 {
		t.Error("healthz must stay 200 while the database is down")
	}
	if len(logs.FilterMessage("not ready").All()) != 1 {
		t.Error("the reason was not logged")
	}
}

func TestReadyzTimesOutSlowDatabase(t *testing.T) {
	r, _ := bareRouter(Options{Ready: func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return nil
		}
	}})
	start := time.Now()
	if rec := serve(r, "GET", "/readyz", ""); rec.Code != 503 || time.Since(start) > 5*time.Second {
		t.Fatalf("slow db: %d after %v, want 503 within the 2s timeout", rec.Code, time.Since(start))
	}
}

func TestProbesAreNotRateLimited(t *testing.T) {
	r, _ := bareRouter(Options{RateLimit: 1, Window: time.Minute})
	for i := 0; i < 5; i++ {
		if rec := serve(r, "GET", "/healthz", ""); rec.Code != 200 {
			t.Fatalf("probe %d = %d, want 200", i+1, rec.Code)
		}
	}
}

func TestRateLimitsAndCORS(t *testing.T) {
	r, _ := bareRouter(Options{RateLimit: 100, LoginRateLimit: 2, Window: time.Minute})
	login := `{"email":"x@example.com","password":"password1"}`
	// bareRouter has no real auth service, so check the limiter alone with the 400 a bad body gives.
	for i := 1; i <= 2; i++ {
		if rec := serve(r, "POST", "/api/v1/auth/login", `{}`); rec.Code != 400 {
			t.Fatalf("attempt %d = %d, want 400", i, rec.Code)
		}
	}
	rec := serve(r, "POST", "/api/v1/auth/login", login)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || errCode(rec) != "RATE_LIMITED" {
		t.Fatalf("third login attempt = %d %s, want 429 RATE_LIMITED with Retry-After", rec.Code, rec.Body.String())
	}

	r, _ = bareRouter(Options{CORSAllowedOrigins: []string{"http://localhost:3000"}})
	pre := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("OPTIONS", "/api/v1/tickets", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "PATCH")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	if rec := pre("http://localhost:3000"); rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
		t.Errorf("allowed origin preflight = %d %v", rec.Code, rec.Header())
	}
	if rec := pre("https://evil.example"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("other origin got CORS headers: %v", rec.Header())
	}
}
