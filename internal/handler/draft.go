package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/middleware"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

// DraftHandler is the staff review of AI drafts, plus re-running triage.
type DraftHandler struct {
	drafts  *service.DraftService
	tickets *service.TicketService
}

func NewDraftHandler(drafts *service.DraftService, tickets *service.TicketService) *DraftHandler {
	return &DraftHandler{drafts: drafts, tickets: tickets}
}

// ApproveRequest is the optional body of approve: an edited reply.
type ApproveRequest struct {
	Reply string `json:"reply" binding:"max=10000"`
}

// RejectRequest is the optional body of reject.
type RejectRequest struct {
	Reason string `json:"reason" binding:"max=1000"`
}

// register mounts the review routes. Customers get 403 here: they may not even
// learn that a draft exists.
func (h *DraftHandler) register(g *gin.RouterGroup) {
	staff := g.Group("/tickets/:id", middleware.RequireRole(model.RoleStaff, model.RoleAdmin))
	staff.GET("/ai-draft", h.get)
	staff.POST("/ai-draft/approve", h.approve)
	staff.POST("/ai-draft/reject", h.reject)
	staff.POST("/triage", h.retriage)
}

// bindOptional binds a JSON body that may be absent.
func bindOptional(c *gin.Context, v any) error {
	if err := c.ShouldBindJSON(v); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (h *DraftHandler) get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	d, err := h.drafts.Get(c.Request.Context(), currentUser(c), id)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, d)
}

func (h *DraftHandler) approve(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req ApproveRequest
	if err := bindOptional(c, &req); err != nil {
		_ = c.Error(err)
		return
	}
	msg, err := h.drafts.Approve(c.Request.Context(), currentUser(c), id, req.Reply)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, msg) // the message now on the ticket, written as the staff member
}

func (h *DraftHandler) reject(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req RejectRequest
	if err := bindOptional(c, &req); err != nil {
		_ = c.Error(err)
		return
	}
	d, err := h.drafts.Reject(c.Request.Context(), currentUser(c), id, req.Reason)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// retriage answers 202: the run happens in the background.
func (h *DraftHandler) retriage(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	t, err := h.tickets.Retriage(c.Request.Context(), currentUser(c), id)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusAccepted, t)
}
