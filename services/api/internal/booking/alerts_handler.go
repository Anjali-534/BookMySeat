package booking

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

// GET /api/v1/admin/alerts?all=true
func (h *BusHandler) AdminAlerts(c *gin.Context) {
	ctx := c.Request.Context()
	rows, err := h.svc.q.ListOpsAlerts(ctx, c.Query("all") == "true")
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	n, err := h.svc.q.CountOpenOpsAlerts(ctx)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"alerts": rows, "open": n})
}

// GET /api/v1/admin/alerts/count: the badge in the admin nav.
func (h *BusHandler) AdminAlertCount(c *gin.Context) {
	n, err := h.svc.q.CountOpenOpsAlerts(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"open": n})
}

// POST /api/v1/admin/alerts/:alertId/resolve
func (h *BusHandler) AdminResolveAlert(c *gin.Context) {
	id, ok := uuidParam(c, "alertId")
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note" binding:"required,min=3,max=500"`
	}
	if !httpx.BindJSON(c, &req) {
		return
	}
	a, err := h.svc.ResolveAlert(c.Request.Context(), httpx.UserID(c), id, req.Note)
	if err != nil {
		Fail(c, err)
		return
	}
	h.audit(c, "ops_alert.resolve", "ops_alert", id.String(), gin.H{"kind": a.Kind, "key": a.Key, "note": req.Note})
	c.JSON(http.StatusOK, gin.H{"id": a.ID, "resolved_at": a.ResolvedAt})
}
