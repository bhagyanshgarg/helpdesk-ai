// Package service holds the rules: who may do what, status changes, approvals.
// It knows nothing about HTTP or SQL; storage comes in through interfaces.
package service

import (
	"errors"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
)

// InvalidError is a request that is well-formed but breaks a rule (400).
type InvalidError struct{ Field, Message string }

func (e *InvalidError) Error() string { return e.Field + " " + e.Message }

// ConflictError is a request that clashes with the current state (409).
type ConflictError struct{ Message string }

func (e *ConflictError) Error() string { return e.Message }

// CurrentUser is the caller, taken from a verified access token.
type CurrentUser struct {
	ID   uint
	Role string
}

func (u CurrentUser) IsStaff() bool { return u.Role == model.RoleStaff || u.Role == model.RoleAdmin }
func (u CurrentUser) IsAdmin() bool { return u.Role == model.RoleAdmin }
