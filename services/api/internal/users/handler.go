// Package users serves the authenticated user's own profile and devices.
package users

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

type Handler struct{ q *db.Queries }

func NewHandler(q *db.Queries) *Handler { return &Handler{q: q} }

func toDTO(id uuid.UUID, phone string, name, email *string, role string, city *uuid.UUID, created time.Time) auth.UserDTO {
	var cs *string
	if city != nil {
		s := city.String()
		cs = &s
	}
	return auth.UserDTO{ID: id.String(), Phone: phone, Name: name, Email: email, Role: role, HomeCityID: cs,
		CreatedAt: created.UTC().Format(time.RFC3339)}
}

// GET /api/v1/me
func (h *Handler) Me(c *gin.Context) {
	u, err := h.q.GetUser(c.Request.Context(), httpx.UserID(c))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(c, http.StatusUnauthorized, "unauthenticated", "Login required")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": toDTO(u.ID, u.Phone, u.Name, u.Email, u.Role, u.HomeCityID, u.CreatedAt)})
}

type patchMeReq struct {
	Name       *string `json:"name" binding:"omitempty,min=1,max=80"`
	Email      *string `json:"email" binding:"omitempty,max=254"`
	HomeCityID *string `json:"home_city_id" binding:"omitempty,uuid"`
}

// PATCH /api/v1/me
func (h *Handler) UpdateMe(c *gin.Context) {
	var req patchMeReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	p := db.UpdateUserProfileParams{ID: httpx.UserID(c)}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" {
			httpx.Fail(c, http.StatusBadRequest, "name_invalid", "Name can't be empty")
			return
		}
		p.Name = &n
	}
	if req.Email != nil {
		e := strings.ToLower(strings.TrimSpace(*req.Email))
		if a, err := mail.ParseAddress(e); err != nil || a.Address != e {
			httpx.Fail(c, http.StatusBadRequest, "email_invalid", "Enter a valid email address")
			return
		}
		p.Email = &e
	}
	if req.HomeCityID != nil {
		id := uuid.MustParse(*req.HomeCityID)
		ok, err := h.q.CityExists(c.Request.Context(), id)
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if !ok {
			httpx.Fail(c, http.StatusBadRequest, "city_invalid", "Unknown city")
			return
		}
		p.HomeCityID = &id
	}
	u, err := h.q.UpdateUserProfile(c.Request.Context(), p)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": toDTO(u.ID, u.Phone, u.Name, u.Email, u.Role, u.HomeCityID, u.CreatedAt)})
}

type deviceReq struct {
	Platform      string  `json:"platform" binding:"required,oneof=android ios web"`
	ExpoPushToken string  `json:"expo_push_token" binding:"required,max=200"`
	AppVersion    *string `json:"app_version" binding:"omitempty,max=40"`
}

// POST /api/v1/me/devices: registers or re-assigns an Expo push token. It's
// naturally idempotent (upsert on token), so no Idempotency-Key is needed.
func (h *Handler) RegisterDevice(c *gin.Context) {
	var req deviceReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if !strings.HasPrefix(req.ExpoPushToken, "ExponentPushToken[") && !strings.HasPrefix(req.ExpoPushToken, "ExpoPushToken[") {
		httpx.Fail(c, http.StatusBadRequest, "push_token_invalid", "Not an Expo push token")
		return
	}
	d, err := h.q.UpsertUserDevice(c.Request.Context(), db.UpsertUserDeviceParams{
		UserID: httpx.UserID(c), Platform: req.Platform, ExpoPushToken: req.ExpoPushToken, AppVersion: req.AppVersion,
	})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"device": d})
}

type unregisterReq struct {
	ExpoPushToken string `json:"expo_push_token" binding:"required,max=200"`
}

// DELETE /api/v1/me/devices: stop pushes to this device (called on logout).
// Only removes the caller's own token; unknown tokens are a no-op.
func (h *Handler) UnregisterDevice(c *gin.Context) {
	var req unregisterReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if _, err := h.q.DeleteUserDevice(c.Request.Context(), db.DeleteUserDeviceParams{
		UserID: httpx.UserID(c), ExpoPushToken: req.ExpoPushToken,
	}); err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
