package repository

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

type DraftRepo struct{ db *gorm.DB }

func NewDraftRepo(db *gorm.DB) *DraftRepo { return &DraftRepo{db: db} }

func (r *DraftRepo) Latest(ctx context.Context, ticketID uint) (model.AIDraft, error) {
	var d model.AIDraft
	err := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID).Order("id DESC").First(&d).Error
	return d, mapError(err)
}

var errAlreadyReviewed = &service.ConflictError{Message: "This draft has already been reviewed"}

// lockPending loads the draft with SELECT ... FOR UPDATE and checks that it is
// still pending_review. Two staff approving at the same moment: the second one
// waits for the first, then sees "approved" and gets a conflict.
func lockPending(tx *gorm.DB, id uint) (model.AIDraft, error) {
	var d model.AIDraft
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&d, id).Error; err != nil {
		return model.AIDraft{}, mapError(err)
	}
	if d.Status != model.DraftPending {
		return model.AIDraft{}, errAlreadyReviewed
	}
	return d, nil
}

func (r *DraftRepo) Approve(ctx context.Context, draftID, reviewerID uint, msg model.Message, t model.Ticket) (model.Message, error) {
	msg.ID = 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockPending(tx, draftID); err != nil {
			return err
		}
		if err := tx.Create(&msg).Error; err != nil { // 1. the reply, as the staff member
			return err
		}
		if _, err := updateTicket(tx, t); err != nil { // 2. category, priority, waiting_customer, first_reply_at
			return err
		}
		return tx.Model(&model.AIDraft{}).Where("id = ?", draftID). // 3. the draft is approved
										Updates(map[string]any{"status": model.DraftApproved, "reviewed_by": reviewerID}).Error
	})
	if err != nil {
		return model.Message{}, err
	}
	return msg, nil
}

func (r *DraftRepo) Reject(ctx context.Context, draftID, reviewerID uint, note string) (model.AIDraft, error) {
	var out model.AIDraft
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockPending(tx, draftID); err != nil {
			return err
		}
		if err := tx.Model(&model.AIDraft{}).Where("id = ?", draftID).
			Updates(map[string]any{"status": model.DraftRejected, "reviewed_by": reviewerID, "review_note": note}).Error; err != nil {
			return err
		}
		return tx.First(&out, draftID).Error
	})
	return out, err
}

// Stats computes the admin numbers with a few small aggregate queries.
func (r *DraftRepo) Stats(ctx context.Context) (model.Stats, error) {
	db := r.db.WithContext(ctx)
	st := model.Stats{TicketsByStatus: map[string]int64{}, TriageByStatus: map[string]int64{}}
	for _, s := range model.Statuses { // zero-filled, so a dashboard always has every key
		st.TicketsByStatus[s] = 0
	}
	for _, s := range []string{model.TriagePending, model.TriageDone, model.TriageFailed} {
		st.TriageByStatus[s] = 0
	}

	type row struct {
		K string
		N int64
	}
	var rows []row
	if err := db.Model(&model.Ticket{}).Select("status AS k, count(*) AS n").Group("status").Scan(&rows).Error; err != nil {
		return st, err
	}
	for _, x := range rows {
		st.TicketsByStatus[x.K] = x.N
	}
	rows = nil
	if err := db.Model(&model.Ticket{}).Select("triage_status AS k, count(*) AS n").Group("triage_status").Scan(&rows).Error; err != nil {
		return st, err
	}
	for _, x := range rows {
		st.TriageByStatus[x.K] = x.N
	}
	rows = nil
	if err := db.Model(&model.AIDraft{}).Select("status AS k, count(*) AS n").Group("status").Scan(&rows).Error; err != nil {
		return st, err
	}
	for _, x := range rows {
		switch x.K {
		case model.DraftPending:
			st.Drafts.Pending = x.N
		case model.DraftApproved:
			st.Drafts.Approved = x.N
		case model.DraftRejected:
			st.Drafts.Rejected = x.N
		}
	}
	if reviewed := st.Drafts.Approved + st.Drafts.Rejected; reviewed > 0 {
		rate := float64(st.Drafts.Approved) / float64(reviewed)
		st.Drafts.ApprovalRate = &rate
	}

	var avg *float64
	err := db.Model(&model.Ticket{}).Where("first_reply_at IS NOT NULL").
		Select("AVG(EXTRACT(EPOCH FROM (first_reply_at - created_at)))").Scan(&avg).Error
	st.AvgFirstResponseSeconds = avg
	return st, err
}
