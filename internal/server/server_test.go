package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func waitUp(t *testing.T, addr string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("server did not start")
}

// A request that is already running when the signal arrives must finish, and
// the "shutdown complete" line must come after it.
func TestRunFinishesRunningRequestBeforeShutdownCompletes(t *testing.T) {
	started := make(chan struct{})
	var finished atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		time.Sleep(500 * time.Millisecond)
		finished.Store(true)
		_, _ = w.Write([]byte("done"))
	})
	addr := freeAddr(t)
	core, logs := observer.New(zap.InfoLevel)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() {
		runErr <- Run(ctx, &http.Server{Addr: addr, Handler: mux}, 5*time.Second, zap.New(core))
	}()
	waitUp(t, addr)

	type result struct {
		body string
		err  error
	}
	res := make(chan result, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/slow")
		if err != nil {
			res <- result{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		res <- result{string(b), err}
	}()
	<-started
	cancel() // "Ctrl+C" while the request is running

	if err := <-runErr; err != nil {
		t.Fatalf("Run = %v", err)
	}
	if !finished.Load() {
		t.Error("Run returned before the running request finished")
	}
	if r := <-res; r.err != nil || r.body != "done" {
		t.Errorf("client got %q, %v; the request must complete normally", r.body, r.err)
	}
	if len(logs.FilterMessageSnippet("shutting down").All()) != 1 || len(logs.FilterMessage("shutdown complete").All()) != 1 {
		t.Errorf("log lines = %v", logs.All())
	}
	if _, err := http.Get("http://" + addr + "/slow"); err == nil {
		t.Error("server still accepting connections after shutdown")
	}
}

func TestRunGivesUpAfterTimeout(t *testing.T) {
	started := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/stuck", func(http.ResponseWriter, *http.Request) {
		close(started)
		time.Sleep(3 * time.Second)
	})
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- Run(ctx, &http.Server{Addr: addr, Handler: mux}, 200*time.Millisecond, zap.NewNop()) }()
	waitUp(t, addr)
	go func() { _, _ = http.Get("http://" + addr + "/stuck") }()
	<-started
	start := time.Now()
	cancel()
	if err := <-runErr; err == nil {
		t.Error("Run should report the shutdown timeout")
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("Run waited %v, want about the 200ms timeout", time.Since(start))
	}
}

func TestRunReturnsListenError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	err = Run(context.Background(), &http.Server{Addr: l.Addr().String()}, time.Second, zap.NewNop())
	if err == nil {
		t.Fatal("expected an address-in-use error")
	}
}
