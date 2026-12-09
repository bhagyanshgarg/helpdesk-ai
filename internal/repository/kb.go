package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

type KBRepo struct{ db *gorm.DB }

func NewKBRepo(db *gorm.DB) *KBRepo { return &KBRepo{db: db} }

func (r *KBRepo) Create(ctx context.Context, a model.KBArticle) (model.KBArticle, error) {
	a.ID = 0
	a.UpdatedAt = time.Now()
	if err := r.db.WithContext(ctx).Create(&a).Error; err != nil {
		return model.KBArticle{}, err
	}
	return a, nil
}

func (r *KBRepo) Find(ctx context.Context, id uint) (model.KBArticle, error) {
	var a model.KBArticle
	err := r.db.WithContext(ctx).First(&a, id).Error
	return a, mapError(err)
}

func (r *KBRepo) List(ctx context.Context, search string) ([]model.KBArticle, error) {
	if search != "" {
		return searchKB(ctx, r.db, search, 100)
	}
	out := []model.KBArticle{}
	if err := r.db.WithContext(ctx).Order("title, id").Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *KBRepo) Update(ctx context.Context, a model.KBArticle) (model.KBArticle, error) {
	a.UpdatedAt = time.Now()
	res := r.db.WithContext(ctx).Model(&model.KBArticle{}).Where("id = ?", a.ID).
		Select("title", "body", "updated_at").Updates(&a)
	if res.Error != nil {
		return model.KBArticle{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.KBArticle{}, service.ErrNotFound
	}
	return r.Find(ctx, a.ID)
}

func (r *KBRepo) Delete(ctx context.Context, id uint) error {
	res := r.db.WithContext(ctx).Delete(&model.KBArticle{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return service.ErrNotFound
	}
	return nil
}
