package model

import "time"

// Draft statuses. Only a staff member moves a draft out of pending_review.
const (
	DraftPending  = "pending_review"
	DraftApproved = "approved"
	DraftRejected = "rejected"
)

// AIDraft is what the triage agent proposed for one ticket. It is only a
// suggestion: nothing reaches the customer until staff approve it.
type AIDraft struct {
	ID                uint      `gorm:"primaryKey" json:"id"`
	TicketID          uint      `gorm:"not null;index" json:"ticket_id"`
	SuggestedCategory string    `gorm:"size:20" json:"suggested_category"`
	SuggestedPriority string    `gorm:"size:10" json:"suggested_priority"`
	Reply             string    `gorm:"type:text" json:"reply"`
	Summary           string    `gorm:"type:text" json:"summary"`
	Status            string    `gorm:"size:20;not null;default:pending_review" json:"status"` // pending_review | approved | rejected
	ReviewedBy        *uint     `json:"reviewed_by"`
	ReviewNote        string    `gorm:"type:text" json:"review_note,omitempty"`
	Model             string    `gorm:"size:100" json:"model"`
	Steps             int       `json:"steps"`
	CreatedAt         time.Time `json:"created_at"`
}

// Stats is the admin dashboard.
type Stats struct {
	TicketsByStatus map[string]int64 `json:"tickets_by_status"`
	// AvgFirstResponseSeconds is over tickets that have had a staff reply; null if none.
	AvgFirstResponseSeconds *float64 `json:"avg_first_response_seconds"`
	Drafts                  struct {
		Pending  int64 `json:"pending_review"`
		Approved int64 `json:"approved"`
		Rejected int64 `json:"rejected"`
		// ApprovalRate is approved / (approved + rejected); null until a draft has been reviewed.
		ApprovalRate *float64 `json:"approval_rate"`
	} `json:"drafts"`
	TriageByStatus map[string]int64 `json:"triage_by_status"`
}

// TableName is explicit: GORM's default would split "AI" into "a_i_drafts".
func (AIDraft) TableName() string { return "ai_drafts" }
