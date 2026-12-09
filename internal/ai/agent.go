package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// ToolFunc runs one tool. Its error text goes back to the model, not to a user.
type ToolFunc func(ctx context.Context, args json.RawMessage) (string, error)

// Agent is a loop where the model may call your own Go functions as tools and
// see their results before it answers. MaxSteps (model calls) is the safety net.
type Agent struct {
	LLM      LLM
	Tools    []Tool
	Funcs    map[string]ToolFunc
	MaxSteps int
	// Check, if set, runs when the model answers without tool calls. It returns
	// "" to accept the answer, or a reminder that is sent to the model as a user
	// message so it can try again (small models often "forget" a required tool
	// call). Reminders use up steps, so MaxSteps still ends a stubborn model.
	Check func() string
}

var ErrTooManySteps = errors.New("agent: too many steps")

// Run returns the model's final text, the whole conversation, and an error. The
// loop ends when the model answers without tool calls, the context ends, or
// MaxSteps model calls have been made.
func (a *Agent) Run(ctx context.Context, system, user string) (string, []Message, error) {
	msgs := []Message{{Role: "system", Content: system}, {Role: "user", Content: user}}

	for step := 0; step < a.MaxSteps; step++ {
		reply, err := a.LLM.Chat(ctx, msgs, a.Tools)
		if err != nil {
			return "", msgs, err
		}
		msgs = append(msgs, reply)

		if len(reply.ToolCalls) == 0 {
			if a.Check != nil {
				if reminder := a.Check(); reminder != "" {
					msgs = append(msgs, Message{Role: "user", Content: reminder})
					continue
				}
			}
			return reply.Content, msgs, nil // the model is done
		}
		for _, call := range reply.ToolCalls {
			msgs = append(msgs, Message{Role: "tool", ToolCallID: call.ID, Content: a.runTool(ctx, call)})
		}
	}
	return "", msgs, ErrTooManySteps
}

// Steps is the number of model calls in a conversation.
func Steps(msgs []Message) int {
	n := 0
	for _, m := range msgs {
		if m.Role == "assistant" {
			n++
		}
	}
	return n
}

// runTool never fails the run: an unknown tool or bad arguments become text the
// model can read and correct.
func (a *Agent) runTool(ctx context.Context, call ToolCall) string {
	fn, ok := a.Funcs[call.Function.Name]
	if !ok {
		return fmt.Sprintf("error: unknown tool %q", call.Function.Name)
	}
	args := json.RawMessage(call.Function.Arguments)
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	out, err := fn(ctx, args)
	if err != nil {
		return "error: " + err.Error()
	}
	return out
}
