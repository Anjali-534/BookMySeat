// Package partners handles partner onboarding, membership lookups and the
// admin partner list. Every partner-scoped query filters by the partner id
// resolved by mw.RequirePartner, never by an id taken from the request body.
package partners

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx/mw"
)

const maxPartnersPerUser = 3

type Handler struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewHandler(pool *pgxpool.Pool) *Handler { return &Handler{pool: pool, q: db.New(pool)} }

// GET /api/v1/partner/memberships
func (h *Handler) Memberships(c *gin.Context) {
	rows, err := h.q.ListMembershipsForUser(c.Request.Context(), httpx.UserID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"memberships": rows})
}

// GET /api/v1/partner/:partnerId  (any member role)
func (h *Handler) Get(c *gin.Context) {
	p, err := h.q.GetPartner(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"partner": p, "my_role": c.GetString(httpx.CtxPartnerRole)})
}

type createReq struct {
	LegalName    string  `json:"legal_name" binding:"required,min=2,max=200"`
	DisplayName  string  `json:"display_name" binding:"required,min=2,max=120"`
	BusinessType string  `json:"business_type" binding:"required,oneof=cinema event_organiser restaurant other"`
	ContactEmail *string `json:"contact_email" binding:"omitempty,email,max=254"`
	ContactPhone *string `json:"contact_phone" binding:"omitempty,max=20"`
}

// POST /api/v1/partners  [Idempotency-Key]: creates a pending partner and
// makes the caller its owner, in one transaction.
func (h *Handler) Create(c *gin.Context) {
	var req createReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	ctx := c.Request.Context()
	n, err := h.q.CountPartnersCreatedBy(ctx, &uid)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if n >= maxPartnersPerUser {
		httpx.Fail(c, http.StatusConflict, "partner_limit", "You've reached the limit of partner accounts. Contact support.")
		return
	}
	var out db.CreatePartnerRow
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		var err error
		out, err = q.CreatePartner(ctx, db.CreatePartnerParams{
			LegalName: strings.TrimSpace(req.LegalName), DisplayName: strings.TrimSpace(req.DisplayName),
			BusinessType: req.BusinessType, ContactEmail: req.ContactEmail, ContactPhone: req.ContactPhone,
			CreatedBy: &uid,
		})
		if err != nil {
			return err
		}
		if err := q.AddPartnerUser(ctx, db.AddPartnerUserParams{PartnerID: out.ID, UserID: uid, Role: mw.RolePartnerOwner}); err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]string{"legal_name": out.LegalName})
		return q.InsertAudit(ctx, db.InsertAuditParams{
			ActorUserID: &uid, Action: "partner.create", Entity: "partner",
			EntityID: httpx.Ptr(out.ID.String()), Data: data, RequestID: httpx.Ptr(c.GetString(httpx.CtxRequestID)),
		})
	})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"partner": out})
}

// GET /api/v1/admin/partners?status=pending&limit=50&offset=0
func (h *Handler) AdminList(c *gin.Context) {
	var status *string
	if s := c.Query("status"); s != "" {
		switch s {
		case "pending", "approved", "rejected", "suspended":
			status = &s
		default:
			httpx.Fail(c, http.StatusBadRequest, "status_invalid", "Unknown status filter")
			return
		}
	}
	limit := clampInt(c.Query("limit"), 50, 1, 200)
	offset := clampInt(c.Query("offset"), 0, 0, 1_000_000)
	rows, err := h.q.ListPartners(c.Request.Context(), db.ListPartnersParams{Status: status, Lim: int32(limit), Off: int32(offset)})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"partners": rows, "limit": limit, "offset": offset})
}

func clampInt(s string, def, lo, hi int) int {
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return min(max(v, lo), hi)
}
