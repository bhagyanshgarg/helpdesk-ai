package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// toolCallResponse is what an OpenAI-compatible server (Ollama, OpenAI, Gemini)
// sends when the model wants to call a tool.
const toolCallResponse = `{"id":"x","object":"chat.completion","choices":[{"index":0,"finish_reason":"tool_calls","message":{
  "role":"assistant","content":"",
  "tool_calls":[{"id":"call_1","type":"function","function":{"name":"search_kb","arguments":"{\"query\":\"password reset\"}"}}]}}]}`

func TestClientSendsOpenAIRequestAndParsesToolCall(t *testing.T) {
	var gotAuth, gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(toolCallResponse))
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/v1/", "secret-key", "llama3.1:8b", time.Minute) // trailing slash is tolerated
	tools := []Tool{{Type: "function", Function: FunctionDef{Name: "search_kb", Description: "d", Parameters: json.RawMessage(`{"type":"object"}`)}}}
	reply, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/chat/completions" || gotAuth != "Bearer secret-key" {
		t.Errorf("path %q auth %q", gotPath, gotAuth)
	}
	if gotBody["model"] != "llama3.1:8b" || gotBody["tools"] == nil || gotBody["messages"] == nil {
		t.Errorf("request body = %v; it must carry model, messages and tools", gotBody)
	}
	if reply.Role != "assistant" || len(reply.ToolCalls) != 1 {
		t.Fatalf("reply = %+v", reply)
	}
	call := reply.ToolCalls[0]
	if call.ID != "call_1" || call.Function.Name != "search_kb" || !strings.Contains(call.Function.Arguments, "password reset") {
		t.Errorf("tool call = %+v", call)
	}
}

func TestClientOmitsToolsWhenThereAreNone(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`))
	}))
	defer srv.Close()
	reply, err := NewClient(srv.URL, "k", "m", time.Minute).Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil)
	if err != nil || reply.Content != "hello" {
		t.Fatalf("reply = %+v, %v", reply, err)
	}
	if _, has := gotBody["tools"]; has {
		t.Error("an empty tool list must not be sent")
	}
}

func TestClientErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"model not found", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":{"message":"model \"llama3.1:8b\" not found"}}`))
		}, "llm status 404"},
		{"unauthorized", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }, "llm status 401"},
		{"bad json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not json")) }, "llm decode"},
		{"no choices", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"choices":[]}`)) }, "no choices"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			_, err := NewClient(srv.URL, "k", "m", time.Minute).Chat(context.Background(), nil, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestClientCapsTheErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(strings.Repeat("x", 100000)))
	}))
	defer srv.Close()
	_, err := NewClient(srv.URL, "k", "m", time.Minute).Chat(context.Background(), nil, nil)
	if err == nil || len(err.Error()) > 600 {
		t.Fatalf("a huge error body must be cut to a short snippet; got %d chars", len(err.Error()))
	}
}

func TestClientDoesNotLeakTheAPIKeyInErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	_, err := NewClient(srv.URL, "super-secret-key", "m", time.Minute).Chat(context.Background(), nil, nil)
	if err == nil || strings.Contains(err.Error(), "super-secret-key") {
		t.Fatalf("err = %v; the API key must never appear in an error", err)
	}
}

func TestClientHonoursContextCancellation(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := NewClient(srv.URL, "k", "m", time.Minute).Chat(ctx, nil, nil); err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err = %v after %v, want a quick context error", err, time.Since(start))
	}
}
