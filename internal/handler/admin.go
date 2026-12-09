package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
)

type AdminHandler struct {
	users *service.UserService
	stats *service.StatsService
}

func NewAdminHandler(users *service.UserService, stats *service.StatsService) *AdminHandler {
	return &AdminHandler{users: users, stats: stats}
}

func (h *AdminHandler) register(admin *gin.RouterGroup) {
	admin.GET("/users", h.listUsers)
	admin.PATCH("/users/:id/role", h.setRole)
	admin.GET("/stats", h.getStats)
}

func (h *AdminHandler) listUsers(c *gin.Context) {
	users, err := h.users.List(c.Request.Context(), currentUser(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, users)
}

type RoleRequest struct {
	Role string `json:"role" binding:"required,oneof=customer staff admin"`
}

func (h *AdminHandler) setRole(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var req RoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(err)
		return
	}
	user, err := h.users.SetRole(c.Request.Context(), currentUser(c), id, req.Role)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, user)
}

func (h *AdminHandler) getStats(c *gin.Context) {
	st, err := h.stats.Get(c.Request.Context(), currentUser(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, st)
}
