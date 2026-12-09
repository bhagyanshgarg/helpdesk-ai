// Package middleware holds the gin middleware: request ID, logging, panic
// recovery, error mapping, security headers, CORS, rate limits, login and roles.
package middleware

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/pkg/response"
)

const (
	ctxUserID = "user_id"
	ctxRole   = "role"
)

// TokenParser verifies an access token (implemented by service.AuthService).
type TokenParser interface {
	ParseToken(token string) (service.Claims, error)
}

// AuthRequired verifies the "Authorization: Bearer <token>" header and puts
// the user ID and role in the context. Anything else is a 401.
func AuthRequired(tokens TokenParser) gin.HandlerFunc {
	return func(c *gin.Context) {
		scheme, token, found := strings.Cut(c.GetHeader("Authorization"), " ")
		if !found || scheme != "Bearer" || token == "" || strings.ContainsAny(token, " \t") {
			abort(c, response.Unauthorized("Missing or malformed Authorization header (expected: Bearer followed by one space and the token)"))
			return
		}
		claims, err := tokens.ParseToken(token)
		switch {
		case errors.Is(err, service.ErrTokenExpired):
			abort(c, response.Unauthorized("Token expired"))
			return
		case err != nil:
			abort(c, response.Unauthorized("Invalid token"))
			return
		}
		c.Set(ctxUserID, claims.UserID)
		c.Set(ctxRole, claims.Role)
		c.Next()
	}
}

// RequireRole allows only callers whose token carries one of the roles.
// Use it after AuthRequired.
func RequireRole(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		got, _ := c.Get(ctxRole)
		for _, r := range roles {
			if got == r {
				c.Next()
				return
			}
		}
		abort(c, response.Forbidden("You do not have access to this resource"))
	}
}

// CurrentUser returns the caller set by AuthRequired.
func CurrentUser(c *gin.Context) service.CurrentUser {
	id, _ := c.Get(ctxUserID)
	role, _ := c.Get(ctxRole)
	uid, _ := id.(uint)
	r, _ := role.(string)
	return service.CurrentUser{ID: uid, Role: r}
}

func abort(c *gin.Context, err error) {
	_ = c.Error(err)
	c.Abort()
}
