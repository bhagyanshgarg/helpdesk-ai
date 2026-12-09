// Package ai talks to a chat model through the OpenAI-compatible Chat
// Completions API (Ollama, OpenAI, Gemini, ...) and runs the tool-calling loop.
package ai

import (
	"context"
	"encoding/json"
)

// Message is one chat message. Role is "system", "user", "assistant" or "tool".
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"` // always "function"
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // a JSON object, sent as a string
}

type Tool struct {
	Type     string      `json:"type"` // "function"
	Function FunctionDef `json:"function"`
}

type FunctionDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"` // JSON Schema
}

// LLM is what the agent needs. The real client and test fakes both implement it.
type LLM interface {
	Chat(ctx context.Context, msgs []Message, tools []Tool) (Message, error)
}
