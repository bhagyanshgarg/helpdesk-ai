package handler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/middleware"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

type TicketHandler struct {
	svc *service.TicketService
}

func NewTicketHandler(svc *service.TicketService) *TicketHandler { return &TicketHandler{svc: svc} }

// CreateTicketRequest is the body of POST /tickets.
type CreateTicketRequest struct {
	Subject string `json:"subject" binding:"required,max=200"`
	Body    string `json:"body" binding:"required,max=10000"`
}

// MessageRequest is the body of POST /tickets/:id/messages.
type MessageRequest struct {
	Body     string `json:"body" binding:"required,max=10000"`
	Internal bool   `json:"internal"` // staff only
}

// UpdateTicketRequest is the body of PATCH /tickets/:id; absent fields are left alone.
// assignee_id 0 unassigns.
type UpdateTicketRequest struct {
	Status     *string `json:"status" binding:"omitempty,oneof=open in_progress waiting_customer resolved closed"`
	Priority   *string `json:"priority" binding:"omitempty,oneof=low medium high urgent"`
	Category   *string `json:"category" binding:"omitempty,oneof=billing technical account other"`
	AssigneeID *uint   `json:"assignee_id"`
}

func (h *TicketHandler) register(g *gin.RouterGroup) {
	g.POST("/tickets", middleware.RequireRole(model.RoleCustomer), h.create)
	g.GET("/tickets", h.list)
	g.GET("/tickets/:id", h.get)
	g.POST("/tickets/:id/messages", h.reply)
	g.PATCH("/tickets/:id", h.update)
}

func (h *TicketHandler) create(c *gin.Context) {
	var req CreateTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}
	t, err := h.svc.Create(c.Request.Context(), currentUser(c), req.Subject, req.Body)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, t) // triage runs in the background; the customer does not wait for it
}

func (h *TicketHandler) list(c *gin.Context) {
	page, ok := intQuery(c, "page")
	if !ok {
		return
	}
	limit, ok := intQuery(c, "limit")
	if !ok {
		return
	}
	res, err := h.svc.List(c.Request.Context(), currentUser(c), service.ListFilter{
		Status: c.Query("status"), Priority: c.Query("priority"), Category: c.Query("category"),
		AssignedToMe: c.Query("assignee") == "me", Page: page, Limit: limit,
	})
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// intQuery reads an optional integer query parameter (0 when absent).
func intQuery(c *gin.Context, name string) (int, bool) {
	raw := c.Query(name)
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		_ = c.Error(&service.InvalidError{Field: name, Message: "must be a number"})
		return 0, false
	}
	return n, true
}

func (h *TicketHandler) get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	t, err := h.svc.Get(c.Request.Context(), currentUser(c), id)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *TicketHandler) reply(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req MessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}
	m, err := h.svc.AddMessage(c.Request.Context(), currentUser(c), id, req.Body, req.Internal)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, m)
}

func (h *TicketHandler) update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req UpdateTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}
	t, err := h.svc.Update(c.Request.Context(), currentUser(c), id, service.UpdateInput{
		Status: req.Status, Priority: req.Priority, Category: req.Category, AssigneeID: req.AssigneeID,
	})
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, t)
}
