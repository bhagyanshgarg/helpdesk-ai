package service

import (
	"context"
	"sync"
	"time"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
)

// memTickets is an in-memory TicketRepository. It records the last List query
// so tests can check what a caller is allowed to ask for.
type memTickets struct {
	mu        sync.Mutex
	tickets   map[uint]model.Ticket
	messages  []model.Message
	nextT     uint
	nextM     uint
	lastQuery TicketQuery
}

func newMemTickets() *memTickets {
	return &memTickets{tickets: map[uint]model.Ticket{}, nextT: 1, nextM: 1}
}

func (m *memTickets) Create(_ context.Context, t model.Ticket) (model.Ticket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.ID = m.nextT
	m.nextT++
	t.CreatedAt, t.UpdatedAt = time.Now(), time.Now()
	m.tickets[t.ID] = t
	return t, nil
}

func (m *memTickets) Find(_ context.Context, id uint) (model.Ticket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.tickets[id]; ok {
		return t, nil
	}
	return model.Ticket{}, ErrNotFound
}

func (m *memTickets) Messages(_ context.Context, id uint, includeInternal bool) ([]model.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []model.Message
	for _, msg := range m.messages {
		if msg.TicketID == id && (includeInternal || !msg.Internal) {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (m *memTickets) List(_ context.Context, q TicketQuery) ([]model.Ticket, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastQuery = q
	out := []model.Ticket{}
	for _, t := range m.tickets {
		if q.CustomerID == nil || t.CustomerID == *q.CustomerID {
			out = append(out, t)
		}
	}
	return out, int64(len(out)), nil
}

func (m *memTickets) Update(_ context.Context, t model.Ticket) (model.Ticket, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tickets[t.ID]; !ok {
		return model.Ticket{}, ErrNotFound
	}
	t.UpdatedAt = time.Now()
	m.tickets[t.ID] = t
	return t, nil
}

func (m *memTickets) SetTriageStatus(_ context.Context, id uint, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tickets[id]
	if !ok {
		return ErrNotFound
	}
	t.TriageStatus = status
	m.tickets[id] = t
	return nil
}

func (m *memTickets) AddMessage(_ context.Context, msg model.Message, t *model.Ticket) (model.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg.ID = m.nextM
	m.nextM++
	m.messages = append(m.messages, msg)
	if t != nil {
		m.tickets[t.ID] = *t
	}
	return msg, nil
}

// ticketEnv is a TicketService over fakes, with one user of each role.
type ticketEnv struct {
	svc                           *TicketService
	repo                          *memTickets
	customer, other, staff, admin CurrentUser
}

func newTicketEnv(t interface{ Fatal(...any) }) *ticketEnv {
	users := newMemUsers()
	auth := newAuth(users)
	mk := func(name, role string) CurrentUser {
		u, err := auth.CreateAccount(context.Background(), name, name+"@example.com", "password1", role)
		if err != nil {
			t.Fatal(err)
		}
		return CurrentUser{ID: u.ID, Role: role}
	}
	repo := newMemTickets()
	return &ticketEnv{
		svc: NewTicketService(repo, users), repo: repo,
		customer: mk("asha", model.RoleCustomer), other: mk("bela", model.RoleCustomer),
		staff: mk("ravi", model.RoleStaff), admin: mk("meera", model.RoleAdmin),
	}
}
