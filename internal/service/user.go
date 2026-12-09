package service

import (
	"context"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

// UserService is the admin's view of accounts.
type UserService struct {
	users UserRepository
}

func NewUserService(users UserRepository) *UserService { return &UserService{users: users} }

func (s *UserService) List(ctx context.Context, actor CurrentUser) ([]model.User, error) {
	if !actor.IsAdmin() {
		return nil, ErrForbidden
	}
	return s.users.List(ctx)
}

// SetRole lets an admin make someone customer, staff or admin. An admin cannot
// change their own role, so the last admin can never lock everybody out.
func (s *UserService) SetRole(ctx context.Context, actor CurrentUser, id uint, role string) (model.User, error) {
	if !actor.IsAdmin() {
		return model.User{}, ErrForbidden
	}
	if !ValidRole(role) {
		return model.User{}, &InvalidError{Field: "role", Message: "must be customer, staff or admin"}
	}
	if id == actor.ID {
		return model.User{}, &ConflictError{Message: "You cannot change your own role"}
	}
	return s.users.UpdateRole(ctx, id, role)
}
