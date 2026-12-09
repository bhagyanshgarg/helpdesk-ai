package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/middleware"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/model"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

type KBHandler struct {
	svc *service.KBService
}

func NewKBHandler(svc *service.KBService) *KBHandler { return &KBHandler{svc: svc} }

// ArticleRequest is the body of POST and PUT /kb.
type ArticleRequest struct {
	Title string `json:"title" binding:"required,max=200"`
	Body  string `json:"body" binding:"required,max=20000"`
}

// register mounts the knowledge base: staff and admins read, only admins write.
func (h *KBHandler) register(g *gin.RouterGroup) {
	read := g.Group("/kb", middleware.RequireRole(model.RoleStaff, model.RoleAdmin))
	read.GET("", h.list)
	read.GET("/:id", h.get)
	write := g.Group("/kb", middleware.RequireRole(model.RoleAdmin))
	write.POST("", h.create)
	write.PUT("/:id", h.update)
	write.DELETE("/:id", h.delete)
}

func (h *KBHandler) list(c *gin.Context) {
	items, err := h.svc.List(c.Request.Context(), currentUser(c), c.Query("search"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, items)
}

func (h *KBHandler) get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	a, err := h.svc.Get(c.Request.Context(), currentUser(c), id)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, a)
}

func (h *KBHandler) create(c *gin.Context) {
	var req ArticleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}
	a, err := h.svc.Create(c.Request.Context(), currentUser(c), req.Title, req.Body)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, a)
}

func (h *KBHandler) update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req ArticleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}
	a, err := h.svc.Update(c.Request.Context(), currentUser(c), id, req.Title, req.Body)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, a)
}

func (h *KBHandler) delete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), currentUser(c), id); err != nil {
		_ = c.Error(err)
		return
	}
	c.Status(http.StatusNoContent)
}
