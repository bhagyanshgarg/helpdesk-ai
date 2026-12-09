// Package response defines the one error format every endpoint uses.
package response

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
)

// Error codes sent in ErrorResponse.Code.
const (
	CodeValidationFailed = "VALIDATION_FAILED"
	CodeNotFound         = "NOT_FOUND"
	CodeUnauthorized     = "UNAUTHORIZED"
	CodeConflict         = "CONFLICT"
	CodeForbidden        = "FORBIDDEN"
	CodeRateLimited      = "RATE_LIMITED"
	CodeInternal         = "INTERNAL"
)

// ErrorResponse is the JSON body of every error.
//
//	{"code":"VALIDATION_FAILED","message":"Request body is invalid","details":{"title":"must be at least 2 characters"}}
type ErrorResponse struct {
	Code    string            `json:"code"`              // short machine-readable code
	Message string            `json:"message"`           // sentence for humans
	Details map[string]string `json:"details,omitempty"` // field -> message, for validation errors
}

// AppError is an error that already knows its HTTP status and public message.
type AppError struct {
	Status  int
	Code    string
	Message string
}

func (e *AppError) Error() string { return e.Message }

func Unauthorized(message string) *AppError {
	return &AppError{Status: http.StatusUnauthorized, Code: CodeUnauthorized, Message: message}
}

func Forbidden(message string) *AppError {
	return &AppError{Status: http.StatusForbidden, Code: CodeForbidden, Message: message}
}

func NotFound(message string) *AppError {
	return &AppError{Status: http.StatusNotFound, Code: CodeNotFound, Message: message}
}

// ValidationDetails turns validator errors into a field -> message map.
// ok is false when err is not a validation error.
func ValidationDetails(err error) (details map[string]string, ok bool) {
	var verrs validator.ValidationErrors
	if !errors.As(err, &verrs) {
		return nil, false
	}
	details = make(map[string]string, len(verrs))
	for _, fe := range verrs {
		details[fe.Field()] = message(fe)
	}
	return details, true
}

func message(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "email":
		return "must be a valid email address"
	case "min":
		return fmt.Sprintf("must be at least %s characters", fe.Param())
	case "max":
		return fmt.Sprintf("must be at most %s characters", fe.Param())
	case "oneof":
		return "must be one of: " + fe.Param()
	default:
		return "is invalid"
	}
}

var useJSONNames sync.Once

// UseJSONFieldNames makes validation errors name fields as in the JSON body
// ("title") instead of the Go struct ("Title"). Safe to call more than once.
func UseJSONFieldNames() {
	useJSONNames.Do(func() {
		if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
			v.RegisterTagNameFunc(func(f reflect.StructField) string {
				name := strings.Split(f.Tag.Get("json"), ",")[0]
				if name == "" || name == "-" {
					return f.Name
				}
				return name
			})
		}
	})
}
