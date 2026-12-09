package middleware

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/service"
	"github.com/bhagyanshgarg/helpdesk-ai/pkg/response"
)

// ErrorHandler is the only place that turns an error into an HTTP response.
// Handlers just call c.Error(err) and return.
func ErrorHandler(log *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if len(c.Errors) == 0 || c.Writer.Written() {
			return
		}
		status, body := toResponse(c, log, c.Errors.Last().Err)
		c.JSON(status, body)
	}
}

// BadIDError is returned by handlers when a path :id is not a positive number.
type BadIDError struct{}

func (*BadIDError) Error() string { return "id must be a positive number" }

func toResponse(c *gin.Context, log *zap.Logger, err error) (int, response.ErrorResponse) {
	var (
		appErr    *response.AppError
		invalid   *service.InvalidError
		conflict  *service.ConflictError
		syntaxErr *json.SyntaxError
		typeErr   *json.UnmarshalTypeError
		badID     *BadIDError
	)
	invalidBody := func(details map[string]string) (int, response.ErrorResponse) {
		return http.StatusBadRequest, response.ErrorResponse{Code: response.CodeValidationFailed, Message: "Request body is invalid", Details: details}
	}

	if details, ok := response.ValidationDetails(err); ok {
		return invalidBody(details)
	}
	switch {
	case errors.As(err, &badID):
		return http.StatusBadRequest, response.ErrorResponse{Code: response.CodeValidationFailed, Message: "Request is invalid",
			Details: map[string]string{"id": "must be a positive number"}}
	case errors.As(err, &appErr):
		return appErr.Status, response.ErrorResponse{Code: appErr.Code, Message: appErr.Message}
	case errors.Is(err, service.ErrEmailTaken):
		return http.StatusConflict, response.ErrorResponse{Code: response.CodeConflict, Message: "Email is already registered"}
	case errors.As(err, &conflict):
		return http.StatusConflict, response.ErrorResponse{Code: response.CodeConflict, Message: conflict.Message}
	case errors.Is(err, service.ErrInvalidCredentials):
		return http.StatusUnauthorized, response.ErrorResponse{Code: response.CodeUnauthorized, Message: "Invalid email or password"}
	case errors.Is(err, service.ErrForbidden):
		return http.StatusForbidden, response.ErrorResponse{Code: response.CodeForbidden, Message: "You do not have access to this resource"}
	case errors.Is(err, service.ErrInvalidRefreshToken):
		return http.StatusUnauthorized, response.ErrorResponse{Code: response.CodeUnauthorized, Message: "Invalid or expired refresh token"}
	case errors.Is(err, service.ErrInvalidToken):
		return http.StatusUnauthorized, response.ErrorResponse{Code: response.CodeUnauthorized, Message: "Invalid token"}
	case errors.Is(err, service.ErrNotFound):
		return http.StatusNotFound, response.ErrorResponse{Code: response.CodeNotFound, Message: "Resource not found"}
	case errors.As(err, &invalid):
		return invalidBody(map[string]string{invalid.Field: invalid.Message})
	case errors.As(err, &syntaxErr), errors.As(err, &typeErr), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return invalidBody(nil)
	default:
		// Unexpected: log the details, send a short message. Raw errors leak internals.
		Log(c, log).Error("request failed", zap.String("method", c.Request.Method), zap.String("path", c.Request.URL.Path), zap.Error(err))
		return http.StatusInternalServerError, response.ErrorResponse{Code: response.CodeInternal, Message: "Something went wrong"}
	}
}

// Recovery turns a panic into the standard 500 body: no dropped connection, no stack trace for the client.
func Recovery(log *zap.Logger) gin.HandlerFunc {
	return gin.CustomRecovery(func(c *gin.Context, recovered any) {
		Log(c, log).Error("panic recovered", zap.String("method", c.Request.Method), zap.String("path", c.Request.URL.Path), zap.Any("panic", recovered), zap.Stack("stack"))
		c.AbortWithStatusJSON(http.StatusInternalServerError, response.ErrorResponse{Code: response.CodeInternal, Message: "Something went wrong"})
	})
}
