package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/triage"
)

// TriageStore is what the background workers need from the database.
type TriageStore struct{ db *gorm.DB }

func NewTriageStore(db *gorm.DB) *TriageStore { return &TriageStore{db: db} }

func (s *TriageStore) Ticket(ctx context.Context, id uint) (model.Ticket, error) {
	var t model.Ticket
	err := s.db.WithContext(ctx).First(&t, id).Error
	return t, mapError(err)
}

// Pending returns the IDs of tickets still waiting for triage, oldest first
// (used at startup, so nothing queued in memory is ever lost).
func (s *TriageStore) Pending(ctx context.Context, limit int) ([]uint, error) {
	var ids []uint
	err := s.db.WithContext(ctx).Model(&model.Ticket{}).Where("triage_status = ?", model.TriagePending).
		Order("id").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}

// SaveDraft stores the proposal and marks the ticket triaged, together. An older
// draft that nobody reviewed is superseded (rejected), so there is only ever one
// draft a staff member can approve: the latest.
func (s *TriageStore) SaveDraft(ctx context.Context, ticketID uint, res triage.Result, modelName string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.AIDraft{}).Where("ticket_id = ? AND status = ?", ticketID, model.DraftPending).
			Updates(map[string]any{"status": model.DraftRejected, "review_note": "superseded by a newer draft"}).Error; err != nil {
			return err
		}
		d := model.AIDraft{
			TicketID: ticketID, SuggestedCategory: res.Category, SuggestedPriority: res.Priority,
			Reply: res.Reply, Summary: res.Summary, Status: model.DraftPending, Model: modelName, Steps: res.Steps,
			CreatedAt: time.Now(),
		}
		if err := tx.Create(&d).Error; err != nil {
			return err
		}
		return tx.Model(&model.Ticket{}).Where("id = ?", ticketID).Update("triage_status", model.TriageDone).Error
	})
}

// MarkFailed records that triage failed, so staff can re-run it.
func (s *TriageStore) MarkFailed(ctx context.Context, ticketID uint) error {
	return s.db.WithContext(ctx).Model(&model.Ticket{}).Where("id = ?", ticketID).Update("triage_status", model.TriageFailed).Error
}
