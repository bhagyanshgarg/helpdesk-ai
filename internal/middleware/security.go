package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"github.com/bhagyanshgarg/helpdesk-ai/pkg/ratelimit"
	"github.com/bhagyanshgarg/helpdesk-ai/pkg/response"
)

// SecurityHeaders adds cheap, safe defaults to every response. It must run
// first so the headers are also on errors, 404s, 429s and recovered panics.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'") // a JSON API loads nothing
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")      // browsers honour it over HTTPS only
		h.Set("Cache-Control", "no-store")                                             // responses can hold tokens and private notes
		c.Next()
	}
}

// CORS allows browsers to call the API only from the listed origins, with credentials.
// Other origins get no CORS headers (a preflight from them is answered 403).
func CORS(origins []string) gin.HandlerFunc {
	return cors.New(cors.Config{
		AllowOrigins:     origins,
		AllowMethods:     []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions},
		AllowHeaders:     []string{"Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           10 * time.Minute,
	})
}

// RateLimit answers 429 once a client IP has used its allowance. The key is
// c.ClientIP(), which only believes X-Forwarded-For from trusted proxies.
func RateLimit(l *ratelimit.Limiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, retry := l.Allow(c.ClientIP())
		if ok {
			c.Next()
			return
		}
		c.Header("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		abort(c, &response.AppError{Status: http.StatusTooManyRequests, Code: response.CodeRateLimited, Message: "Too many requests, try again later"})
	}
}
