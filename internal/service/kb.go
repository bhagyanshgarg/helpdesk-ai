package service

import (
	"context"
	"strings"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

type KBRepository interface {
	Create(ctx context.Context, a model.KBArticle) (model.KBArticle, error)
	Find(ctx context.Context, id uint) (model.KBArticle, error)
	// List returns every article by title, or, with a search text, the matching
	// ones best match first (PostgreSQL full-text search).
	List(ctx context.Context, search string) ([]model.KBArticle, error)
	Update(ctx context.Context, a model.KBArticle) (model.KBArticle, error)
	Delete(ctx context.Context, id uint) error
}

// KBService is the knowledge base: staff read it, only admins change it.
type KBService struct{ repo KBRepository }

func NewKBService(repo KBRepository) *KBService { return &KBService{repo: repo} }

func (s *KBService) List(ctx context.Context, u CurrentUser, search string) ([]model.KBArticle, error) {
	if !u.IsStaff() {
		return nil, ErrForbidden
	}
	return s.repo.List(ctx, strings.TrimSpace(search))
}

func (s *KBService) Get(ctx context.Context, u CurrentUser, id uint) (model.KBArticle, error) {
	if !u.IsStaff() {
		return model.KBArticle{}, ErrForbidden
	}
	return s.repo.Find(ctx, id)
}

func (s *KBService) Create(ctx context.Context, u CurrentUser, title, body string) (model.KBArticle, error) {
	if !u.IsAdmin() {
		return model.KBArticle{}, ErrForbidden
	}
	title, body, err := checkArticle(title, body)
	if err != nil {
		return model.KBArticle{}, err
	}
	return s.repo.Create(ctx, model.KBArticle{Title: title, Body: body})
}

func (s *KBService) Update(ctx context.Context, u CurrentUser, id uint, title, body string) (model.KBArticle, error) {
	if !u.IsAdmin() {
		return model.KBArticle{}, ErrForbidden
	}
	title, body, err := checkArticle(title, body)
	if err != nil {
		return model.KBArticle{}, err
	}
	return s.repo.Update(ctx, model.KBArticle{ID: id, Title: title, Body: body})
}

func (s *KBService) Delete(ctx context.Context, u CurrentUser, id uint) error {
	if !u.IsAdmin() {
		return ErrForbidden
	}
	return s.repo.Delete(ctx, id)
}

func checkArticle(title, body string) (string, string, error) {
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	if title == "" || len(title) > 200 {
		return "", "", &InvalidError{Field: "title", Message: "must be 1 to 200 characters"}
	}
	if body == "" || len(body) > 20000 {
		return "", "", &InvalidError{Field: "body", Message: "must be 1 to 20000 characters"}
	}
	return title, body, nil
}
