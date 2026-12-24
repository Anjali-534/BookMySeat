// Package httpx holds shared HTTP helpers: the JSON error envelope, context
// accessors and request binding.
package httpx

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Context keys set by middleware.
const (
	CtxRequestID   = "request_id"
	CtxUserID      = "user_id"
	CtxUserRole    = "user_role"
	CtxPartnerID   = "partner_id"
	CtxPartnerRole = "partner_role"
)

// ErrorBody is the single error envelope used by every endpoint:
//
//	{"error": {"code": "otp_invalid", "message": "...", "request_id": "...", "details": {...}}}
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
	Details   any    `json:"details,omitempty"`
}

// Fail aborts the request with a JSON error.
func Fail(c *gin.Context, status int, code, message string) {
	FailWith(c, status, code, message, nil)
}

func FailWith(c *gin.Context, status int, code, message string, details any) {
	c.AbortWithStatusJSON(status, ErrorBody{Error: ErrorDetail{
		Code: code, Message: message, RequestID: c.GetString(CtxRequestID), Details: details,
	}})
}

func Internal(c *gin.Context, err error) {
	_ = c.Error(err) // picked up by the request logger
	Fail(c, http.StatusInternalServerError, "internal", "Something went wrong. Please try again.")
}

func NotFound(c *gin.Context) {
	Fail(c, http.StatusNotFound, "not_found", "Not found")
}

// BindJSON decodes and validates the body. On failure it writes a 400 and returns false.
func BindJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		if errors.Is(err, io.EOF) {
			Fail(c, http.StatusBadRequest, "invalid_body", "Request body is required")
			return false
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			Fail(c, http.StatusRequestEntityTooLarge, "body_too_large", "Request body is too large")
			return false
		}
		FailWith(c, http.StatusBadRequest, "invalid_body", "Invalid request body", map[string]string{"reason": err.Error()})
		return false
	}
	return true
}

// UserID returns the authenticated user's id. Only valid behind RequireAuth.
func UserID(c *gin.Context) uuid.UUID {
	v, _ := c.Get(CtxUserID)
	id, _ := v.(uuid.UUID)
	return id
}

// PartnerID returns the partner resolved by the partner-access middleware.
func PartnerID(c *gin.Context) uuid.UUID {
	v, _ := c.Get(CtxPartnerID)
	id, _ := v.(uuid.UUID)
	return id
}

func Ptr[T any](v T) *T { return &v }
