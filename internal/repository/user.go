// Package repository holds the PostgreSQL storage implementations (GORM).
package repository

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

type UserRepo struct{ db *gorm.DB }

func NewUserRepo(db *gorm.DB) *UserRepo { return &UserRepo{db: db} }

// Create relies on the unique index, not a check-then-insert, so two
// simultaneous registrations of one email cannot both succeed.
func (r *UserRepo) Create(ctx context.Context, u model.User) (model.User, error) {
	u.ID = 0
	if err := r.db.WithContext(ctx).Create(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return model.User{}, service.ErrEmailTaken
		}
		return model.User{}, err
	}
	return u, nil
}

func (r *UserRepo) FindByEmail(ctx context.Context, email string) (model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).Where("email = ?", email).First(&u).Error
	return u, mapError(err)
}

func (r *UserRepo) FindByID(ctx context.Context, id uint) (model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).First(&u, id).Error
	return u, mapError(err)
}

func (r *UserRepo) List(ctx context.Context) ([]model.User, error) {
	users := []model.User{}
	if err := r.db.WithContext(ctx).Order("id").Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

func (r *UserRepo) UpdateRole(ctx context.Context, id uint, role string) (model.User, error) {
	var u model.User
	res := r.db.WithContext(ctx).Model(&u).Where("id = ?", id).Update("role", role)
	if res.Error != nil {
		return model.User{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.User{}, service.ErrNotFound
	}
	return u, mapError(r.db.WithContext(ctx).First(&u, id).Error)
}

// mapError translates gorm's not-found error into the service's sentinel error.
func mapError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return service.ErrNotFound
	}
	return err
}
