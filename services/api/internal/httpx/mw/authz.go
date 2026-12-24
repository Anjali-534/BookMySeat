package mw

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

// Partner roles (stored in partner_users.role).
const (
	RolePartnerOwner   = "partner_owner"
	RolePartnerManager = "partner_manager"
	RoleGateStaff      = "gate_staff"
)

// AllPartnerRoles is a convenience for routes any partner member may call.
var AllPartnerRoles = []string{RolePartnerOwner, RolePartnerManager, RoleGateStaff}

// RequireAuth validates the Bearer access token and stores user id + role.
func RequireAuth(tokens *auth.Tokens) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		raw, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || raw == "" {
			httpx.Fail(c, http.StatusUnauthorized, "unauthenticated", "Login required")
			return
		}
		claims, err := tokens.ParseAccess(raw)
		if err != nil {
			httpx.Fail(c, http.StatusUnauthorized, "token_invalid", "Session expired. Please log in again.")
			return
		}
		c.Set(httpx.CtxUserID, claims.UserID)
		c.Set(httpx.CtxUserRole, claims.Role)
		c.Next()
	}
}

// RequireRole checks the platform-level role carried in the access token
// (user | admin).
func RequireRole(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !slices.Contains(roles, c.GetString(httpx.CtxUserRole)) {
			httpx.Fail(c, http.StatusForbidden, "forbidden", "You don't have access to this resource")
			return
		}
		c.Next()
	}
}

// RequirePartner resolves :partnerId from the path and checks that the caller
// is an active member with one of the allowed roles.
//
// Ownership rule (no IDOR): a partner the caller doesn't belong to returns 404,
// not 403, so ids of other partners can't be probed. Every downstream query
// must also filter by httpx.PartnerID(c); this middleware is the first line,
// not the only one.
func RequirePartner(q *db.Queries, allowed ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		pid, err := uuid.Parse(c.Param("partnerId"))
		if err != nil {
			httpx.NotFound(c)
			return
		}
		m, err := q.GetMembership(c.Request.Context(), db.GetMembershipParams{PartnerID: pid, UserID: httpx.UserID(c)})
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.NotFound(c)
			return
		}
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if !slices.Contains(allowed, m.Role) {
			httpx.Fail(c, http.StatusForbidden, "forbidden", "Your partner role can't do this")
			return
		}
		if m.PartnerStatus == "suspended" {
			httpx.Fail(c, http.StatusForbidden, "partner_suspended", "This partner account is suspended")
			return
		}
		c.Set(httpx.CtxPartnerID, pid)
		c.Set(httpx.CtxPartnerRole, m.Role)
		c.Next()
	}
}
