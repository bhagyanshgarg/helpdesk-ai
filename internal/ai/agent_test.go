package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type scripted struct {
	replies []Message
	calls   int
	seen    [][]Message
}

func (s *scripted) Chat(_ context.Context, msgs []Message, _ []Tool) (Message, error) {
	s.calls++
	s.seen = append(s.seen, append([]Message(nil), msgs...))
	if len(s.replies) == 0 {
		return Message{}, errors.New("script finished")
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	return r, nil
}

func call(id, name, args string) ToolCall {
	return ToolCall{ID: id, Type: "function", Function: FunctionCall{Name: name, Arguments: args}}
}

func TestAgentRunsToolsAndReturnsFinalText(t *testing.T) {
	llm := &scripted{replies: []Message{
		{Role: "assistant", ToolCalls: []ToolCall{call("a", "echo", `{"text":"hi"}`), call("b", "echo", `{"text":"yo"}`)}},
		{Role: "assistant", Content: "done"},
	}}
	a := &Agent{LLM: llm, MaxSteps: 5, Funcs: map[string]ToolFunc{
		"echo": func(_ context.Context, args json.RawMessage) (string, error) {
			var in struct{ Text string }
			if err := json.Unmarshal(args, &in); err != nil {
				return "", err
			}
			return "got " + in.Text, nil
		}}}
	text, msgs, err := a.Run(context.Background(), "sys", "user")
	if err != nil || text != "done" {
		t.Fatalf("Run = %q, %v", text, err)
	}
	// system, user, assistant(2 calls), tool, tool, assistant
	if len(msgs) != 6 || Steps(msgs) != 2 {
		t.Fatalf("conversation has %d messages and %d steps: %+v", len(msgs), Steps(msgs), msgs)
	}
	if msgs[3].Role != "tool" || msgs[3].ToolCallID != "a" || msgs[3].Content != "got hi" || msgs[4].ToolCallID != "b" {
		t.Errorf("tool results = %+v %+v, want one per call, matched by id", msgs[3], msgs[4])
	}
	if len(llm.seen[1]) != 5 {
		t.Errorf("second model call saw %d messages, want the tool results included", len(llm.seen[1]))
	}
}

func TestAgentTurnsToolProblemsIntoText(t *testing.T) {
	llm := &scripted{replies: []Message{
		{Role: "assistant", ToolCalls: []ToolCall{
			call("1", "missing", `{}`),
			call("2", "fail", ``), // empty arguments become {}
			call("3", "echo", `not json`),
		}},
		{Role: "assistant", Content: "ok"},
	}}
	a := &Agent{LLM: llm, MaxSteps: 3, Funcs: map[string]ToolFunc{
		"fail": func(_ context.Context, args json.RawMessage) (string, error) {
			if string(args) != "{}" {
				t.Errorf("args = %q, want {}", args)
			}
			return "", errors.New("boom")
		},
		"echo": func(_ context.Context, args json.RawMessage) (string, error) {
			var v map[string]any
			return "", json.Unmarshal(args, &v)
		}}}
	_, msgs, err := a.Run(context.Background(), "s", "u")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msgs[3].Content, `unknown tool "missing"`) || msgs[4].Content != "error: boom" || !strings.HasPrefix(msgs[5].Content, "error: ") {
		t.Errorf("tool errors must reach the model as text: %q | %q | %q", msgs[3].Content, msgs[4].Content, msgs[5].Content)
	}
}

func TestAgentStopsAtMaxSteps(t *testing.T) {
	forever := make([]Message, 20)
	for i := range forever {
		forever[i] = Message{Role: "assistant", ToolCalls: []ToolCall{call("x", "loop", `{}`)}}
	}
	llm := &scripted{replies: forever}
	a := &Agent{LLM: llm, MaxSteps: 4, Funcs: map[string]ToolFunc{"loop": func(context.Context, json.RawMessage) (string, error) { return "again", nil }}}
	_, _, err := a.Run(context.Background(), "s", "u")
	if !errors.Is(err, ErrTooManySteps) || llm.calls != 4 {
		t.Fatalf("err = %v after %d model calls, want ErrTooManySteps after exactly 4", err, llm.calls)
	}
}

func TestAgentPropagatesModelErrors(t *testing.T) {
	_, msgs, err := (&Agent{LLM: &scripted{}, MaxSteps: 3}).Run(context.Background(), "s", "u")
	if err == nil || len(msgs) != 2 {
		t.Fatalf("err = %v, msgs = %d", err, len(msgs))
	}
}

func TestAgentCheckSendsAReminderAndTheModelRetries(t *testing.T) {
	llm := &scripted{replies: []Message{
		{Role: "assistant", Content: "all done"}, // too early
		{Role: "assistant", ToolCalls: []ToolCall{call("1", "finish", `{}`)}},
		{Role: "assistant", Content: "really done"},
	}}
	finished := false
	a := &Agent{LLM: llm, MaxSteps: 5,
		Funcs: map[string]ToolFunc{"finish": func(context.Context, json.RawMessage) (string, error) { finished = true; return "ok", nil }},
		Check: func() string {
			if !finished {
				return "call finish first"
			}
			return ""
		}}
	text, msgs, err := a.Run(context.Background(), "s", "u")
	if err != nil || text != "really done" {
		t.Fatalf("Run = %q, %v", text, err)
	}
	if msgs[3].Role != "user" || msgs[3].Content != "call finish first" {
		t.Errorf("the reminder should follow the early answer: %+v", msgs[2:4])
	}
}
