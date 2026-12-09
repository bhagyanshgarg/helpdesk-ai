package logger

import "testing"

func TestNew(t *testing.T) {
	tests := []struct {
		name, env, level string
		wantErr          bool
		wantDebug        bool
	}{
		{"production info", "production", "info", false, false},
		{"production debug", "production", "debug", false, true},
		{"development", "development", "debug", false, true},
		{"bad env", "staging", "info", true, false},
		{"bad level", "production", "loud", true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l, err := New(tc.env, tc.level)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && l.Core().Enabled(-1) != tc.wantDebug {
				t.Errorf("debug enabled = %v, want %v", !tc.wantDebug, tc.wantDebug)
			}
		})
	}
}
