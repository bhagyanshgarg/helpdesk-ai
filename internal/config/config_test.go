package config

import (
	"strings"
	"testing"
	"time"
)

func setBase(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "x")
	t.Setenv("JWT_SECRET", strings.Repeat("s", 32))
	for _, k := range []string{"PORT", "LOG_LEVEL", "APP_ENV", "LLM_BASE_URL", "LLM_API_KEY", "LLM_MODEL", "TRIAGE_WORKERS", "TRIAGE_TIMEOUT", "LLM_TIMEOUT", "CORS_ALLOWED_ORIGINS", "TRUSTED_PROXIES"} {
		t.Setenv(k, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	setBase(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" || cfg.AppEnv != "production" || cfg.LLMBaseURL != "http://localhost:11434/v1" ||
		cfg.LLMModel != "llama3.1:8b" || cfg.TriageWorkers != 2 || cfg.TriageTimeout != 90*time.Second || cfg.LLMTimeout != 120*time.Second {
		t.Errorf("defaults wrong: %+v", cfg)
	}
}

func TestLoadRejectsBadSettings(t *testing.T) {
	tests := []struct{ name, key, val, want string }{
		{"weak secret", "JWT_SECRET", "short", "too weak"},
		{"missing database", "DATABASE_URL", "", "DATABASE_URL is required"},
		{"bad port", "PORT", "99999", "PORT"},
		{"bad log level", "LOG_LEVEL", "loud", "LOG_LEVEL"},
		{"bad env", "APP_ENV", "staging", "APP_ENV"},
		{"bad workers", "TRIAGE_WORKERS", "0", "TRIAGE_WORKERS"},
		{"llm timeout not a duration", "LLM_TIMEOUT", "later", "LLM_TIMEOUT"},
		{"timeout too short", "TRIAGE_TIMEOUT", "100ms", "TRIAGE_TIMEOUT"},
		{"timeout not a duration", "TRIAGE_TIMEOUT", "soon", "TRIAGE_TIMEOUT"},
		{"workers not a number", "TRIAGE_WORKERS", "many", "TRIAGE_WORKERS"},
		{"bad llm url", "LLM_BASE_URL", "ftp://x", "LLM_BASE_URL"},
		{"wildcard origin", "CORS_ALLOWED_ORIGINS", "*", "CORS_ALLOWED_ORIGINS"},
		{"origin with path", "CORS_ALLOWED_ORIGINS", "https://a.example.com/app", "CORS_ALLOWED_ORIGINS"},
		{"bad proxy", "TRUSTED_PROXIES", "not-an-ip", "TRUSTED_PROXIES"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setBase(t)
			t.Setenv(tc.key, tc.val)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadParsesLists(t *testing.T) {
	setBase(t)
	t.Setenv("CORS_ALLOWED_ORIGINS", "http://localhost:3000, https://app.example.com,")
	t.Setenv("TRUSTED_PROXIES", "10.0.0.1, 172.16.0.0/12")
	t.Setenv("APP_ENV", "DEVELOPMENT")
	t.Setenv("TRIAGE_WORKERS", "1")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.CORSAllowedOrigins) != 2 || len(cfg.TrustedProxies) != 2 || cfg.AppEnv != "development" || cfg.TriageWorkers != 1 {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestTriageTimeoutIsConfigurable(t *testing.T) {
	setBase(t)
	t.Setenv("TRIAGE_TIMEOUT", "5m")
	t.Setenv("LLM_TIMEOUT", "4m")
	cfg, err := Load()
	if err != nil || cfg.TriageTimeout != 5*time.Minute || cfg.LLMTimeout != 4*time.Minute {
		t.Fatalf("TriageTimeout = %v, %v", cfg.TriageTimeout, err)
	}
}
