// Command triage runs the triage agent once, against the configured model, and
// prints what it proposes. It saves nothing, so it is safe for trying prompts
// and models:
//
//	go run ./cmd/triage -ticket 12
//	go run ./cmd/triage -subject "Password reset email never arrives" -body "I asked three times."
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/ai"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/config"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/database"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/repository"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/triage"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "triage:", err)
		os.Exit(1)
	}
}

func run() error {
	id := flag.Uint("ticket", 0, "ID of an existing ticket to triage")
	subject := flag.String("subject", "", "subject of an ad-hoc ticket (instead of -ticket)")
	body := flag.String("body", "", "body of an ad-hoc ticket")
	verbose := flag.Bool("v", false, "print every model reply and tool call (the ticket text, never the API key)")
	timeout := flag.Duration("timeout", 0, "give up after this long (default: TRIAGE_TIMEOUT)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := database.Connect(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()

	var t model.Ticket
	switch {
	case *id != 0:
		t, err = repository.NewTicketRepo(db).Find(context.Background(), *id)
		if errors.Is(err, service.ErrNotFound) {
			return fmt.Errorf("ticket %d does not exist", *id)
		}
		if err != nil {
			return err
		}
	case *subject != "" && *body != "":
		t = model.Ticket{Subject: *subject, Body: *body}
	default:
		return errors.New("give -ticket ID, or both -subject and -body")
	}

	if *timeout == 0 {
		*timeout = cfg.TriageTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	var llm ai.LLM = ai.NewClient(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMTimeout)
	if *verbose {
		llm = tracing{llm}
	}
	start := time.Now()
	res, err := triage.Run(ctx, llm, repository.NewSearchRepo(db), t)
	if err != nil {
		return fmt.Errorf("agent failed after %s: %w", time.Since(start).Round(time.Millisecond), err)
	}
	// The key is never printed; the model name and step count are safe to show.
	fmt.Printf("model:    %s (%d model calls, %s)\n", cfg.LLMModel, res.Steps, time.Since(start).Round(time.Millisecond))
	fmt.Printf("category: %s\npriority: %s\nsummary:  %s\n\nreply draft:\n%s\n", res.Category, res.Priority, res.Summary, res.Reply)
	return nil
}

// tracing prints each model reply to stderr, to see why an agent run went wrong.
type tracing struct{ ai.LLM }

func (t tracing) Chat(ctx context.Context, msgs []ai.Message, tools []ai.Tool) (ai.Message, error) {
	start := time.Now()
	reply, err := t.LLM.Chat(ctx, msgs, tools)
	fmt.Fprintf(os.Stderr, "--- model reply after %s (err=%v)\n", time.Since(start).Round(time.Millisecond), err)
	if reply.Content != "" {
		fmt.Fprintf(os.Stderr, "text: %s\n", reply.Content)
	}
	for _, c := range reply.ToolCalls {
		fmt.Fprintf(os.Stderr, "call: %s %s\n", c.Function.Name, c.Function.Arguments)
	}
	if n := len(msgs); n > 0 && msgs[n-1].Role == "tool" {
		fmt.Fprintf(os.Stderr, "(last tool result was: %.200s)\n", msgs[n-1].Content)
	}
	return reply, err
}
