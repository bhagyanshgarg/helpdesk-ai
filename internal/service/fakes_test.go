package service

import (
	"context"
	"sort"
	"sync"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

const testSecret = "0123456789abcdef0123456789abcdef"

// memUsers is an in-memory UserRepository with a unique email, like the real index.
type memUsers struct {
	mu    sync.Mutex
	users map[uint]model.User
	next  uint
}

func newMemUsers() *memUsers { return &memUsers{users: map[uint]model.User{}, next: 1} }

func (m *memUsers) Create(_ context.Context, u model.User) (model.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.users {
		if e.Email == u.Email {
			return model.User{}, ErrEmailTaken
		}
	}
	u.ID = m.next
	m.next++
	m.users[u.ID] = u
	return u, nil
}

func (m *memUsers) FindByEmail(_ context.Context, email string) (model.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range m.users {
		if u.Email == email {
			return u, nil
		}
	}
	return model.User{}, ErrNotFound
}

func (m *memUsers) FindByID(_ context.Context, id uint) (model.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.users[id]; ok {
		return u, nil
	}
	return model.User{}, ErrNotFound
}

func (m *memUsers) List(context.Context) ([]model.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.User{}
	for _, u := range m.users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memUsers) UpdateRole(_ context.Context, id uint, role string) (model.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return model.User{}, ErrNotFound
	}
	u.Role = role
	m.users[id] = u
	return u, nil
}

// memRefresh is an in-memory RefreshTokenRepository; Consume deletes as it reads.
type memRefresh struct {
	mu     sync.Mutex
	tokens map[string]model.RefreshToken
}

func newMemRefresh() *memRefresh { return &memRefresh{tokens: map[string]model.RefreshToken{}} }

func (m *memRefresh) Create(_ context.Context, t model.RefreshToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[t.TokenHash] = t
	return nil
}

func (m *memRefresh) Consume(_ context.Context, hash string) (model.RefreshToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[hash]
	if !ok {
		return model.RefreshToken{}, ErrNotFound
	}
	delete(m.tokens, hash)
	return t, nil
}

func (m *memRefresh) Delete(_ context.Context, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tokens, hash)
	return nil
}

// newAuth builds an AuthService with fast hashing for tests.
func newAuth(users UserRepository) *AuthService {
	return NewAuthService(users, newMemRefresh(), testSecret, WithBcryptCost(4))
}
