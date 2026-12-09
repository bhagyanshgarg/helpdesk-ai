package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

type TicketRepo struct{ db *gorm.DB }

func NewTicketRepo(db *gorm.DB) *TicketRepo { return &TicketRepo{db: db} }

func (r *TicketRepo) Create(ctx context.Context, t model.Ticket) (model.Ticket, error) {
	t.ID = 0
	if err := r.db.WithContext(ctx).Create(&t).Error; err != nil {
		return model.Ticket{}, err
	}
	return t, nil
}

func (r *TicketRepo) Find(ctx context.Context, id uint) (model.Ticket, error) {
	var t model.Ticket
	err := r.db.WithContext(ctx).First(&t, id).Error
	return t, mapError(err)
}

func (r *TicketRepo) Messages(ctx context.Context, ticketID uint, includeInternal bool) ([]model.Message, error) {
	q := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID)
	if !includeInternal {
		q = q.Where("internal = false")
	}
	msgs := []model.Message{}
	if err := q.Order("id").Find(&msgs).Error; err != nil {
		return nil, err
	}
	return msgs, nil
}

// priorityOrder is a fixed clause, never built from client input.
const priorityOrder = "CASE priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END, created_at ASC, id ASC"

func (r *TicketRepo) List(ctx context.Context, q service.TicketQuery) ([]model.Ticket, int64, error) {
	tx := r.db.WithContext(ctx).Model(&model.Ticket{})
	if q.CustomerID != nil {
		tx = tx.Where("customer_id = ?", *q.CustomerID)
	}
	if q.Status != "" {
		tx = tx.Where("status = ?", q.Status)
	}
	if q.Priority != "" {
		tx = tx.Where("priority = ?", q.Priority)
	}
	if q.Category != "" {
		tx = tx.Where("category = ?", q.Category)
	}
	if q.AssigneeID != nil {
		tx = tx.Where("assignee_id = ?", *q.AssigneeID)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	order := "updated_at DESC, id DESC"
	if q.ByPriority {
		order = priorityOrder
	}
	tickets := []model.Ticket{}
	err := tx.Order(order).Limit(q.Limit).Offset((q.Page - 1) * q.Limit).Find(&tickets).Error
	return tickets, total, err
}

var updatable = []string{"status", "priority", "category", "assignee_id", "first_reply_at", "resolved_at", "updated_at"}

func (r *TicketRepo) Update(ctx context.Context, t model.Ticket) (model.Ticket, error) {
	return updateTicket(r.db.WithContext(ctx), t)
}

// updateTicket writes only the mutable columns (so a concurrent change to
// another column is not overwritten) and returns the stored row.
func updateTicket(tx *gorm.DB, t model.Ticket) (model.Ticket, error) {
	t.UpdatedAt = time.Now()
	res := tx.Model(&model.Ticket{}).Where("id = ?", t.ID).Select(updatable).Updates(&t)
	if res.Error != nil {
		return model.Ticket{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.Ticket{}, service.ErrNotFound
	}
	var out model.Ticket
	return out, mapError(tx.First(&out, t.ID).Error)
}

func (r *TicketRepo) AddMessage(ctx context.Context, m model.Message, t *model.Ticket) (model.Message, error) {
	m.ID = 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		if t == nil {
			// An internal note still counts as activity on the ticket.
			return tx.Model(&model.Ticket{}).Where("id = ?", m.TicketID).Update("updated_at", time.Now()).Error
		}
		_, err := updateTicket(tx, *t)
		return err
	})
	if err != nil {
		return model.Message{}, err
	}
	return m, nil
}

func (r *TicketRepo) SetTriageStatus(ctx context.Context, id uint, status string) error {
	res := r.db.WithContext(ctx).Model(&model.Ticket{}).Where("id = ?", id).Update("triage_status", status)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return service.ErrNotFound
	}
	return nil
}
