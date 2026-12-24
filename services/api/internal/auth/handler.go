package auth

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler { return &Handler{svc: svc, log: log} }

type sendReq struct {
	Phone string `json:"phone" binding:"required,max=20"`
}

type verifyReq struct {
	Phone string `json:"phone" binding:"required,max=20"`
	Code  string `json:"code" binding:"required,len=6,numeric"`
}

type refreshReq struct {
	RefreshToken string `json:"refresh_token" binding:"required,max=200"`
}

type UserDTO struct {
	ID         string  `json:"id"`
	Phone      string  `json:"phone"`
	Name       *string `json:"name"`
	Email      *string `json:"email"`
	Role       string  `json:"role"`
	HomeCityID *string `json:"home_city_id"`
	CreatedAt  string  `json:"created_at"`
}

// POST /api/v1/auth/otp/send
func (h *Handler) SendOTP(c *gin.Context) {
	var req sendReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	phone, err := NormalizeIndianPhone(req.Phone)
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "phone_invalid", "Enter a valid 10-digit Indian mobile number")
		return
	}
	res, err := h.svc.SendOTP(c.Request.Context(), phone)
	if h.otpError(c, err) {
		return
	}
	h.log.Info("otp sent", "phone", MaskPhone(phone))
	c.JSON(http.StatusOK, gin.H{
		"phone":                phone,
		"expires_in_seconds":   int(res.ExpiresIn.Seconds()),
		"resend_after_seconds": int(res.ResendAfter.Seconds()),
	})
}

// POST /api/v1/auth/otp/verify
func (h *Handler) VerifyOTP(c *gin.Context) {
	var req verifyReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	phone, err := NormalizeIndianPhone(req.Phone)
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "phone_invalid", "Enter a valid 10-digit Indian mobile number")
		return
	}
	sess, u, err := h.svc.Login(c.Request.Context(), phone, req.Code, clientInfo(c))
	if errors.Is(err, ErrUserBlocked) {
		httpx.Fail(c, http.StatusForbidden, "user_blocked", "This account has been blocked. Contact support.")
		return
	}
	if h.otpError(c, err) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"session":     sess,
		"is_new_user": u.IsNew,
		"user": UserDTO{
			ID: u.ID.String(), Phone: u.Phone, Name: u.Name, Email: u.Email, Role: u.Role,
			HomeCityID: uuidStr(u.HomeCityID), CreatedAt: u.CreatedAt.UTC().Format(time.RFC3339),
		},
	})
}

// POST /api/v1/auth/refresh
func (h *Handler) Refresh(c *gin.Context) {
	var req refreshReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	sess, err := h.svc.Refresh(c.Request.Context(), req.RefreshToken, clientInfo(c))
	switch {
	case errors.Is(err, ErrRefreshInvalid):
		httpx.Fail(c, http.StatusUnauthorized, "refresh_invalid", "Session expired. Please log in again.")
	case errors.Is(err, ErrUserBlocked):
		httpx.Fail(c, http.StatusForbidden, "user_blocked", "This account has been blocked. Contact support.")
	case err != nil:
		httpx.Internal(c, err)
	default:
		c.JSON(http.StatusOK, gin.H{"session": sess})
	}
}

// POST /api/v1/auth/logout
func (h *Handler) Logout(c *gin.Context) {
	var req refreshReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.svc.Logout(c.Request.Context(), req.RefreshToken); err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// otpError writes the API error for OTP failures. Returns true if it handled one.
func (h *Handler) otpError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	var re *RetryError
	var ic *InvalidCodeError
	switch {
	case errors.As(err, &re):
		secs := int(math.Ceil(re.RetryAfter.Seconds()))
		c.Header("Retry-After", strconv.Itoa(secs))
		msg := map[string]string{
			"otp_cooldown":   "Please wait before requesting another OTP.",
			"otp_send_limit": "Too many OTP requests. Try again later.",
			"otp_locked":     "Too many wrong attempts. Try again later.",
		}[re.Kind]
		httpx.FailWith(c, http.StatusTooManyRequests, re.Kind, msg, map[string]int{"retry_after_seconds": secs})
	case errors.As(err, &ic):
		httpx.FailWith(c, http.StatusBadRequest, "otp_invalid", "Incorrect OTP", map[string]int{"attempts_left": ic.AttemptsLeft})
	case errors.Is(err, ErrOTPExpired):
		httpx.Fail(c, http.StatusBadRequest, "otp_expired", "OTP expired. Request a new one.")
	default:
		httpx.Internal(c, err)
	}
	return true
}

func clientInfo(c *gin.Context) ClientInfo {
	return ClientInfo{UserAgent: c.Request.UserAgent(), IP: c.ClientIP()}
}

func uuidStr[T interface{ String() string }](p *T) *string {
	if p == nil {
		return nil
	}
	s := (*p).String()
	return &s
}
