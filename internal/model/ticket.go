package model

import "time"

// Ticket statuses. A customer reply on waiting_customer or resolved moves a
// ticket back to open; a staff reply moves it to waiting_customer.
const (
	StatusOpen            = "open"
	StatusInProgress      = "in_progress"
	StatusWaitingCustomer = "waiting_customer"
	StatusResolved        = "resolved"
	StatusClosed          = "closed"
)

// Triage states: the ticket is saved as pending before it is queued.
const (
	TriagePending = "pending"
	TriageDone    = "done"
	TriageFailed  = "failed"
)

var (
	Statuses   = []string{StatusOpen, StatusInProgress, StatusWaitingCustomer, StatusResolved, StatusClosed}
	Priorities = []string{"low", "medium", "high", "urgent"}
	Categories = []string{"billing", "technical", "account", "other"}
)

type Ticket struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	Subject      string     `gorm:"size:200;not null" json:"subject"`
	Body         string     `gorm:"type:text;not null" json:"body"`
	Status       string     `gorm:"size:20;not null;default:open;index" json:"status"`
	Priority     string     `gorm:"size:10;not null;default:medium;index" json:"priority"`
	Category     string     `gorm:"size:20;not null;default:other" json:"category"`
	CustomerID   uint       `gorm:"not null;index" json:"customer_id"`
	AssigneeID   *uint      `gorm:"index" json:"assignee_id"`                              // nil = unassigned
	TriageStatus string     `gorm:"size:10;not null;default:pending" json:"triage_status"` // pending | done | failed
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	FirstReplyAt *time.Time `json:"first_reply_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
}

type Message struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	TicketID  uint      `gorm:"not null;index" json:"ticket_id"`
	AuthorID  uint      `gorm:"not null" json:"author_id"`
	Body      string    `gorm:"type:text;not null" json:"body"`
	Internal  bool      `gorm:"not null;default:false" json:"internal"` // staff-only note
	CreatedAt time.Time `json:"created_at"`
}
