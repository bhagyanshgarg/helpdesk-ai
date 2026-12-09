package ratelimit

import (
	"testing"
	"time"
)

func TestAllowUpToLimitThenBlock(t *testing.T) {
	l := New(5, time.Minute)
	for i := 1; i <= 5; i++ {
		if ok, _ := l.Allow("1.2.3.4"); !ok {
			t.Fatalf("request %d was blocked", i)
		}
	}
	ok, retry := l.Allow("1.2.3.4")
	if ok || retry <= 0 || retry > time.Minute {
		t.Errorf("6th request: ok=%v retry=%v, want blocked with a wait up to 1m", ok, retry)
	}
}

func TestKeysAreIndependent(t *testing.T) {
	l := New(1, time.Minute)
	l.Allow("a")
	if ok, _ := l.Allow("b"); !ok {
		t.Error("another key must have its own allowance")
	}
}

func TestWindowResets(t *testing.T) {
	l := New(1, time.Minute)
	now := time.Now()
	l.now = func() time.Time { return now }
	l.Allow("a")
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("second request in the window must be blocked")
	}
	now = now.Add(time.Minute + time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Error("a new window must allow again")
	}
}

func TestExpiredWindowsAreSwept(t *testing.T) {
	l := New(1, time.Minute)
	now := time.Now()
	l.now = func() time.Time { return now }
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	now = now.Add(2 * time.Minute)
	l.Allow("d")
	if len(l.buckets) != 1 {
		t.Errorf("%d buckets kept, want only the live one", len(l.buckets))
	}
}
