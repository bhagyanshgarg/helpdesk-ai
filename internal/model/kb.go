package model

import "time"

type KBArticle struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Title     string    `gorm:"size:200;not null" json:"title"`
	Body      string    `gorm:"type:text;not null" json:"body"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SimilarTicket is what the triage agent may see of a past ticket: the subject,
// the category and how staff answered. The customer's own text, name and ID
// are deliberately left out, so one customer's details never reach a draft
// written for another.
type SimilarTicket struct {
	ID         uint   `json:"id"`
	Subject    string `json:"subject"`
	Category   string `json:"category"`
	Resolution string `json:"resolution"`
}

func (KBArticle) TableName() string { return "kb_articles" }
