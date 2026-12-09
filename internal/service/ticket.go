package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

const (
	maxSubject   = 200
	maxBody      = 10000
	DefaultLimit = 20
	MaxLimit     = 100
)

// TicketQuery is what the repository filters and sorts by.
type TicketQuery struct {
	CustomerID *uint // set for customers: only their own tickets
	Status     string
	Priority   string
	Category   string
	AssigneeID *uint
	Page       int
	Limit      int
	// ByPriority sorts the staff queue: urgent first, then oldest first.
	// Without it, the most recently updated ticket comes first.
	ByPriority bool
}

type TicketRepository interface {
	Create(ctx context.Context, t model.Ticket) (model.Ticket, error)
	// Find returns ErrNotFound when there is no such ticket.
	Find(ctx context.Context, id uint) (model.Ticket, error)
	// Messages returns the conversation oldest first; internal notes only if includeInternal.
	Messages(ctx context.Context, ticketID uint, includeInternal bool) ([]model.Message, error)
	List(ctx context.Context, q TicketQuery) ([]model.Ticket, int64, error)
	// Update writes status, priority, category, assignee, first_reply_at and
	// resolved_at, and bumps updated_at.
	Update(ctx context.Context, t model.Ticket) (model.Ticket, error)
	// SetTriageStatus sets triage_status (pending | done | failed) and nothing else.
	SetTriageStatus(ctx context.Context, id uint, status string) error
	// AddMessage stores the message and, if t is not nil, updates the ticket, in one transaction.
	AddMessage(ctx context.Context, m model.Message, t *model.Ticket) (model.Message, error)
}

// TicketView is what the API returns. The staff-only fields are left empty
// (and so omitted) for customers: the server decides what a customer sees.
type TicketView struct {
	ID           uint       `json:"id"`
	Subject      string     `json:"subject"`
	Body         string     `json:"body"`
	Status       string     `json:"status"`
	Priority     string     `json:"priority"`
	Category     string     `json:"category"`
	CustomerID   uint       `json:"customer_id"`
	AssigneeID   *uint      `json:"assignee_id,omitempty"`   // staff only
	TriageStatus string     `json:"triage_status,omitempty"` // staff only
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	FirstReplyAt *time.Time `json:"first_reply_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
}

// TicketDetail is a ticket with its conversation.
type TicketDetail struct {
	TicketView
	Messages []model.Message `json:"messages"`
}

// TicketPage is one page of a ticket list.
type TicketPage struct {
	Items []TicketView `json:"items"`
	Page  int          `json:"page"`
	Limit int          `json:"limit"`
	Total int64        `json:"total"`
}

// ListFilter is the raw (already parsed, not yet checked) list request.
type ListFilter struct {
	Status, Priority, Category string
	AssignedToMe               bool
	Page, Limit                int
}

// UpdateInput is a partial update: nil means "leave as it is". AssigneeID 0 unassigns.
type UpdateInput struct {
	Status, Priority, Category *string
	AssigneeID                 *uint
}

type TicketService struct {
	tickets TicketRepository
	users   UserRepository
	queue   TriageQueue
	now     func() time.Time
}

// TriageQueue accepts a ticket for background triage. Enqueue never blocks and
// returns false when the queue is full; the ticket then stays "pending" in the
// database and is picked up on the next start.
type TriageQueue interface {
	Enqueue(ticketID uint) bool
}

func NewTicketService(tickets TicketRepository, users UserRepository) *TicketService {
	return &TicketService{tickets: tickets, users: users, now: time.Now}
}

// Create saves a customer's ticket as open and pending triage. Staff do not raise tickets.
func (s *TicketService) Create(ctx context.Context, u CurrentUser, subject, body string) (TicketView, error) {
	if u.Role != model.RoleCustomer {
		return TicketView{}, ErrForbidden
	}
	subject, body = strings.TrimSpace(subject), strings.TrimSpace(body)
	if subject == "" || len(subject) > maxSubject {
		return TicketView{}, &InvalidError{Field: "subject", Message: "must be 1 to 200 characters"}
	}
	if body == "" || len(body) > maxBody {
		return TicketView{}, &InvalidError{Field: "body", Message: "must be 1 to 10000 characters"}
	}
	t, err := s.tickets.Create(ctx, model.Ticket{
		Subject: subject, Body: body, CustomerID: u.ID,
		Status: model.StatusOpen, Priority: "medium", Category: "other", TriageStatus: model.TriagePending,
	})
	if err != nil {
		return TicketView{}, err
	}
	if s.queue != nil {
		s.queue.Enqueue(t.ID) // never blocks; a full queue is recovered from the database
	}
	return viewOf(u, t), nil
}

// SetQueue connects background triage; without it tickets just stay pending.
func (s *TicketService) SetQueue(q TriageQueue) { s.queue = q }

// List returns a customer's own tickets, or the staff queue (filters, sorted by priority).
func (s *TicketService) List(ctx context.Context, u CurrentUser, f ListFilter) (TicketPage, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Limit == 0 {
		f.Limit = DefaultLimit
	}
	if f.Limit < 1 || f.Limit > MaxLimit {
		return TicketPage{}, &InvalidError{Field: "limit", Message: "must be between 1 and 100"}
	}
	q := TicketQuery{Page: f.Page, Limit: f.Limit}
	if u.IsStaff() {
		if f.Status != "" && !slices.Contains(model.Statuses, f.Status) {
			return TicketPage{}, &InvalidError{Field: "status", Message: "must be one of: " + strings.Join(model.Statuses, ", ")}
		}
		if f.Priority != "" && !slices.Contains(model.Priorities, f.Priority) {
			return TicketPage{}, &InvalidError{Field: "priority", Message: "must be one of: " + strings.Join(model.Priorities, ", ")}
		}
		if f.Category != "" && !slices.Contains(model.Categories, f.Category) {
			return TicketPage{}, &InvalidError{Field: "category", Message: "must be one of: " + strings.Join(model.Categories, ", ")}
		}
		q.Status, q.Priority, q.Category, q.ByPriority = f.Status, f.Priority, f.Category, true
		if f.AssignedToMe {
			id := u.ID
			q.AssigneeID = &id
		}
	} else {
		id := u.ID // a customer can only ever ask for their own tickets
		q.CustomerID = &id
	}
	tickets, total, err := s.tickets.List(ctx, q)
	if err != nil {
		return TicketPage{}, err
	}
	items := make([]TicketView, 0, len(tickets))
	for _, t := range tickets {
		items = append(items, viewOf(u, t))
	}
	return TicketPage{Items: items, Page: f.Page, Limit: f.Limit, Total: total}, nil
}

// Get returns a ticket with its messages. Another customer's ticket is
// "not found", not "forbidden", so ticket IDs cannot be guessed; internal
// notes are never loaded for a customer.
func (s *TicketService) Get(ctx context.Context, u CurrentUser, id uint) (TicketDetail, error) {
	t, err := s.visible(ctx, u, id)
	if err != nil {
		return TicketDetail{}, err
	}
	msgs, err := s.tickets.Messages(ctx, id, u.IsStaff())
	if err != nil {
		return TicketDetail{}, err
	}
	if msgs == nil {
		msgs = []model.Message{}
	}
	return TicketDetail{TicketView: viewOf(u, t), Messages: msgs}, nil
}

// AddMessage posts a reply (or, for staff, an internal note) and applies the status rules.
func (s *TicketService) AddMessage(ctx context.Context, u CurrentUser, id uint, body string, internal bool) (model.Message, error) {
	t, err := s.visible(ctx, u, id)
	if err != nil {
		return model.Message{}, err
	}
	body = strings.TrimSpace(body)
	if body == "" || len(body) > maxBody {
		return model.Message{}, &InvalidError{Field: "body", Message: "must be 1 to 10000 characters"}
	}
	if internal && !u.IsStaff() {
		return model.Message{}, ErrForbidden
	}
	if t.Status == model.StatusClosed && !internal {
		return model.Message{}, &ConflictError{Message: "This ticket is closed and takes no more replies"}
	}

	now := s.now()
	msg := model.Message{TicketID: id, AuthorID: u.ID, Body: body, Internal: internal}
	if internal { // a note changes nothing about the ticket's state
		return s.tickets.AddMessage(ctx, msg, nil)
	}
	applyReply(&t, u, now)
	return s.tickets.AddMessage(ctx, msg, &t)
}

// applyReply is the status rule for a public reply, shared with draft approval.
func applyReply(t *model.Ticket, u CurrentUser, now time.Time) {
	if u.IsStaff() {
		t.Status = model.StatusWaitingCustomer
		t.ResolvedAt = nil
		if t.FirstReplyAt == nil {
			t.FirstReplyAt = &now
		}
		return
	}
	if t.Status == model.StatusWaitingCustomer || t.Status == model.StatusResolved {
		t.Status = model.StatusOpen
		t.ResolvedAt = nil
	}
}

// Update changes status, priority, category or assignee. Staff may change any
// of them; a customer may only close their own ticket.
func (s *TicketService) Update(ctx context.Context, u CurrentUser, id uint, in UpdateInput) (TicketView, error) {
	t, err := s.visible(ctx, u, id)
	if err != nil {
		return TicketView{}, err
	}
	if in.Status == nil && in.Priority == nil && in.Category == nil && in.AssigneeID == nil {
		return TicketView{}, &InvalidError{Field: "body", Message: "must change at least one field"}
	}
	if !u.IsStaff() {
		if in.Status == nil || *in.Status != model.StatusClosed || in.Priority != nil || in.Category != nil || in.AssigneeID != nil {
			return TicketView{}, ErrForbidden // customers may only close their own ticket
		}
	}
	if in.Status != nil {
		if !slices.Contains(model.Statuses, *in.Status) {
			return TicketView{}, &InvalidError{Field: "status", Message: "must be one of: " + strings.Join(model.Statuses, ", ")}
		}
		t.Status = *in.Status
		if t.Status == model.StatusResolved && t.ResolvedAt == nil {
			now := s.now()
			t.ResolvedAt = &now
		} else if t.Status != model.StatusResolved {
			t.ResolvedAt = nil
		}
	}
	if in.Priority != nil {
		if !slices.Contains(model.Priorities, *in.Priority) {
			return TicketView{}, &InvalidError{Field: "priority", Message: "must be one of: " + strings.Join(model.Priorities, ", ")}
		}
		t.Priority = *in.Priority
	}
	if in.Category != nil {
		if !slices.Contains(model.Categories, *in.Category) {
			return TicketView{}, &InvalidError{Field: "category", Message: "must be one of: " + strings.Join(model.Categories, ", ")}
		}
		t.Category = *in.Category
	}
	if in.AssigneeID != nil {
		if *in.AssigneeID == 0 {
			t.AssigneeID = nil
		} else {
			a, err := s.users.FindByID(ctx, *in.AssigneeID)
			if errors.Is(err, ErrNotFound) || (err == nil && a.Role == model.RoleCustomer) {
				return TicketView{}, &InvalidError{Field: "assignee_id", Message: "must be a staff member or admin"}
			}
			if err != nil {
				return TicketView{}, err
			}
			id := a.ID
			t.AssigneeID = &id
		}
	}
	saved, err := s.tickets.Update(ctx, t)
	if err != nil {
		return TicketView{}, err
	}
	return viewOf(u, saved), nil
}

// visible loads a ticket the caller may see: staff any, a customer only their own.
func (s *TicketService) visible(ctx context.Context, u CurrentUser, id uint) (model.Ticket, error) {
	t, err := s.tickets.Find(ctx, id)
	if err != nil {
		return model.Ticket{}, err
	}
	if !u.IsStaff() && t.CustomerID != u.ID {
		return model.Ticket{}, ErrNotFound // do not reveal that the ticket exists
	}
	return t, nil
}

func viewOf(u CurrentUser, t model.Ticket) TicketView {
	v := TicketView{
		ID: t.ID, Subject: t.Subject, Body: t.Body, Status: t.Status, Priority: t.Priority, Category: t.Category,
		CustomerID: t.CustomerID, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, FirstReplyAt: t.FirstReplyAt, ResolvedAt: t.ResolvedAt,
	}
	if u.IsStaff() {
		v.AssigneeID, v.TriageStatus = t.AssigneeID, t.TriageStatus
	}
	return v
}
