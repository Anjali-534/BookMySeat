// Package cities serves the public city list.
package cities

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

type Handler struct{ q *db.Queries }

func NewHandler(q *db.Queries) *Handler { return &Handler{q: q} }

// GET /api/v1/cities
func (h *Handler) List(c *gin.Context) {
	rows, err := h.q.ListActiveCities(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=300")
	c.JSON(http.StatusOK, gin.H{"cities": rows})
}
