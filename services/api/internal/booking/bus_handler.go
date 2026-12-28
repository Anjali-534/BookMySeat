package booking

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

// BusHandler serves the bus API (public search and booking, admin
// operations) and the travel feature flags.
type BusHandler struct {
	svc     *Service
	rdb     *redis.Client
	enabled bool
}

func NewBusHandler(svc *Service, rdb *redis.Client, enabled bool) *BusHandler {
	return &BusHandler{svc: svc, rdb: rdb, enabled: enabled && svc.cfg.Bus != nil}
}

// GET /api/v1/features
func (h *BusHandler) Features(c *gin.Context) {
	c.Header("Cache-Control", "public, max-age=60")
	// Flights arrive in Phase 3B: off until then, whatever the flag says.
	c.JSON(http.StatusOK, gin.H{"bus": h.enabled, "flights": false})
}

func (h *BusHandler) on(c *gin.Context) bool {
	if !h.enabled {
		httpx.Fail(c, http.StatusNotFound, "feature_disabled", "Bus booking isn't available yet")
		return false
	}
	return true
}

// cached serves a JSON value from Redis or computes and stores it.
func (h *BusHandler) cached(c *gin.Context, key string, ttl time.Duration, fn func() (any, error)) {
	ctx := c.Request.Context()
	if raw, err := h.rdb.Get(ctx, key).Bytes(); err == nil {
		c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
		return
	}
	v, err := fn()
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			Fail(c, e)
			return
		}
		h.svc.log.Error("bus supplier call failed", "err", err)
		Fail(c, errBusUnavailable)
		return
	}
	raw, err := json.Marshal(v)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	h.rdb.Set(ctx, key, raw, ttl)
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

// GET /api/v1/bus/cities
func (h *BusHandler) Cities(c *gin.Context) {
	if !h.on(c) {
		return
	}
	p := h.svc.cfg.Bus.Provider
	h.cached(c, "bus:cities:"+p.Name(), 6*time.Hour, func() (any, error) {
		cs, err := call(c.Request.Context(), h.svc, nil, "cities", "", func() ([]bus.City, error) { return p.Cities(c.Request.Context()) })
		return gin.H{"cities": cs}, err
	})
}

// GET /api/v1/bus/search?from=&to=&date=YYYY-MM-DD
func (h *BusHandler) Search(c *gin.Context) {
	if !h.on(c) {
		return
	}
	from, to := strings.TrimSpace(c.Query("from")), strings.TrimSpace(c.Query("to"))
	if from == "" || to == "" || len(from) > 60 || len(to) > 60 {
		httpx.Fail(c, http.StatusBadRequest, "invalid_route", "Pick where you're leaving from and going to")
		return
	}
	if from == to {
		httpx.Fail(c, http.StatusBadRequest, "invalid_route", "Pick two different cities")
		return
	}
	day, err := time.ParseInLocation(time.DateOnly, c.Query("date"), ist)
	today := time.Now().In(ist)
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, ist)
	if err != nil || day.Before(today) || day.After(today.AddDate(0, 0, 60)) {
		httpx.Fail(c, http.StatusBadRequest, "invalid_date", "Pick a travel date from today to 60 days ahead")
		return
	}
	p := h.svc.cfg.Bus.Provider
	key := "bus:search:" + p.Name() + ":" + from + ":" + to + ":" + day.Format(time.DateOnly)
	c.Header("Cache-Control", "private, max-age=30")
	h.cached(c, key, time.Minute, func() (any, error) {
		trips, err := call(c.Request.Context(), h.svc, nil, "search", from+">"+to, func() ([]bus.Trip, error) {
			return p.Search(c.Request.Context(), from, to, day)
		})
		if errors.Is(err, bus.ErrNotFound) {
			return nil, errf(http.StatusBadRequest, "invalid_route", "We don't have buses for that route")
		}
		return gin.H{"from": from, "to": to, "date": day.Format(time.DateOnly), "trips": trips}, err
	})
}

// TripResponse: the seat map, points and policy, plus what the review screen
// needs to show the fee before the customer pays.
type TripResponse struct {
	Layout          *bus.Layout `json:"layout"`
	Fee             travel.Fee  `json:"fee_per_booking_example"` // the fee for one traveller (per_pax multiplies)
	FeeSetting      any         `json:"fee_setting"`
	MaxSeats        int         `json:"max_seats"`
	IDProofRequired bool        `json:"id_proof_required"`
	HoldMinutes     int         `json:"hold_minutes"`
}

// GET /api/v1/bus/trips/:tripId
func (h *BusHandler) Trip(c *gin.Context) {
	if !h.on(c) {
		return
	}
	id := c.Param("tripId")
	if id == "" || len(id) > 120 {
		httpx.NotFound(c)
		return
	}
	ctx := c.Request.Context()
	p := h.svc.cfg.Bus.Provider
	l, err := call(ctx, h.svc, nil, "layout", id, func() (*bus.Layout, error) { return p.Layout(ctx, id) })
	if errors.Is(err, bus.ErrNotFound) {
		httpx.Fail(c, http.StatusNotFound, "trip_not_found", "This bus is no longer listed")
		return
	}
	if err != nil {
		Fail(c, errBusUnavailable)
		return
	}
	fs, err := h.svc.q.GetTravelFee(ctx, VerticalBus)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	setting := travel.FeeSetting{Mode: fs.FeeMode, AmountPaise: fs.AmountPaise}
	caps := p.Capabilities()
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, TripResponse{Layout: l, Fee: travel.ComputeFee(setting, 1),
		FeeSetting: gin.H{"fee_mode": setting.Mode, "amount_paise": setting.AmountPaise, "gst_rate_bps": pricing.FeeGSTBps, "note": travel.FeeNote},
		MaxSeats:   caps.MaxSeats, IDProofRequired: caps.IDProofRequired, HoldMinutes: int(h.svc.cfg.HoldTTL / time.Minute)})
}

// POST /api/v1/bus/holds  [Idempotency-Key]
func (h *BusHandler) Hold(c *gin.Context) {
	if !h.on(c) {
		return
	}
	var req BusHoldReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	res, err := h.svc.HoldBus(c.Request.Context(), uid, req)
	if err != nil {
		Fail(c, err)
		return
	}
	v, err := h.svc.View(c.Request.Context(), uid, res.Booking.ID)
	if err != nil {
		Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"booking": v, "checkout": res.Checkout})
}

// ---------- admin ----------

func (h *BusHandler) audit(c *gin.Context, action, entity, id string, data any) {
	raw, _ := json.Marshal(data)
	uid := httpx.UserID(c)
	rid := c.GetString(httpx.CtxRequestID)
	if err := h.svc.q.InsertAudit(c.Request.Context(), db.InsertAuditParams{ActorUserID: &uid, Action: action, Entity: entity,
		EntityID: &id, Data: raw, RequestID: strPtr(rid)}); err != nil {
		h.svc.log.Error("audit failed", "err", err, "action", action)
	}
}

// GET /api/v1/admin/travel/orders?status=&code=
func (h *BusHandler) AdminOrders(c *gin.Context) {
	ctx := c.Request.Context()
	rows, err := h.svc.q.ListTravelOrdersAdmin(ctx, db.ListTravelOrdersAdminParams{
		Status: strPtr(c.Query("status")), Code: strPtr(strings.ToUpper(strings.TrimSpace(c.Query("code")))),
	})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	counts, err := h.svc.q.CountTravelOrdersByStatus(ctx)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	byStatus := map[string]int32{}
	for _, r := range counts {
		byStatus[r.Status] = r.N
	}
	c.JSON(http.StatusOK, gin.H{"orders": rows, "counts": byStatus})
}

func (h *BusHandler) orderID(c *gin.Context) (uuid.UUID, bool) {
	return uuidParam(c, "orderId")
}

// GET /api/v1/admin/travel/orders/:orderId
func (h *BusHandler) AdminOrder(c *gin.Context) {
	id, ok := h.orderID(c)
	if !ok {
		return
	}
	v, err := h.svc.BusOrderAdmin(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"order": v})
}

type resolveReq struct {
	Action    string `json:"action" binding:"required,oneof=confirm refund"`
	TicketRef string `json:"ticket_ref" binding:"max=60"`
	PNR       string `json:"pnr" binding:"max=60"`
	Note      string `json:"note" binding:"required,min=3,max=500"`
}

// POST /api/v1/admin/travel/orders/:orderId/resolve
func (h *BusHandler) AdminResolve(c *gin.Context) {
	id, ok := h.orderID(c)
	if !ok {
		return
	}
	var req resolveReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.svc.ResolveBus(c.Request.Context(), httpx.UserID(c), id, req.Action, req.TicketRef, req.PNR, req.Note); err != nil {
		Fail(c, err)
		return
	}
	h.audit(c, "travel_order.resolve", "travel_order", id.String(), gin.H{"action": req.Action, "ticket_ref": req.TicketRef, "pnr": req.PNR, "note": req.Note})
	h.AdminOrder(c)
}

// POST /api/v1/admin/travel/orders/:orderId/recheck: ask the supplier now.
func (h *BusHandler) AdminRecheck(c *gin.Context) {
	id, ok := h.orderID(c)
	if !ok {
		return
	}
	b, err := h.svc.q.GetBookingForTravelOrder(c.Request.Context(), &id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if err := h.svc.recheckBus(c.Request.Context(), b.ID); err != nil {
		Fail(c, err)
		return
	}
	h.AdminOrder(c)
}

// GET /api/v1/admin/travel/wallet
func (h *BusHandler) AdminWallet(c *gin.Context) {
	bc, err := h.svc.busCfg()
	if err != nil {
		Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	p := bc.Provider
	out := gin.H{"supplier": p.Name(), "min_balance_paise": bc.WalletMin, "balance_paise": nil, "low": false}
	if bal, err := call(ctx, h.svc, nil, "balance", "", func() (int64, error) { return p.Balance(ctx) }); err != nil {
		out["balance_error"] = "The supplier didn't return a balance"
	} else {
		out["balance_paise"], out["low"] = bal, bal < bc.WalletMin
	}
	ledger, err := h.svc.q.ListWalletLedger(ctx, db.ListWalletLedgerParams{Supplier: p.Name(), Lim: 100})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	out["ledger"] = ledger
	c.JSON(http.StatusOK, out)
}

type topUpReq struct {
	AmountPaise int64  `json:"amount_paise" binding:"required,min=100,max=1000000000"`
	Note        string `json:"note" binding:"required,min=3,max=200"`
}

// POST /api/v1/admin/travel/wallet/topups: records a top-up made at the
// supplier (the mock supplier's wallet is credited too).
func (h *BusHandler) AdminTopUp(c *gin.Context) {
	bc, err := h.svc.busCfg()
	if err != nil {
		Fail(c, err)
		return
	}
	var req topUpReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	if m, ok := bc.Provider.(*bus.Mock); ok {
		if err := m.TopUp(ctx, req.AmountPaise); err != nil {
			httpx.Internal(c, err)
			return
		}
	}
	uid := httpx.UserID(c)
	var bal *int64
	if b, err := bc.Provider.Balance(ctx); err == nil {
		bal = &b
	}
	if _, err := h.svc.q.InsertWalletEntry(ctx, db.InsertWalletEntryParams{Supplier: bc.Provider.Name(), Kind: "topup",
		AmountPaise: req.AmountPaise, SupplierBalancePaise: bal, Note: req.Note, CreatedBy: &uid}); err != nil {
		httpx.Internal(c, err)
		return
	}
	h.audit(c, "travel_wallet.topup", "wallet", bc.Provider.Name(), req)
	h.AdminWallet(c)
}

// GET /api/v1/admin/travel/fees
func (h *BusHandler) AdminFees(c *gin.Context) {
	rows, err := h.svc.q.ListTravelFees(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"fees": rows, "fee_gst_rate_bps": pricing.FeeGSTBps, "note": travel.FeeNote})
}

type feeReq struct {
	FeeMode     string `json:"fee_mode" binding:"required,oneof=per_booking per_pax"`
	AmountPaise int64  `json:"amount_paise" binding:"min=0,max=100000"`
}

// PUT /api/v1/admin/travel/fees/:vertical
func (h *BusHandler) AdminPutFee(c *gin.Context) {
	v := c.Param("vertical")
	if v != "bus" && v != "flight" {
		httpx.NotFound(c)
		return
	}
	var req feeReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	row, err := h.svc.q.UpdateTravelFee(c.Request.Context(), db.UpdateTravelFeeParams{Vertical: v, FeeMode: req.FeeMode,
		AmountPaise: req.AmountPaise, UpdatedBy: &uid})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	h.audit(c, "travel_fee.update", "travel_fee", v, req)
	c.JSON(http.StatusOK, gin.H{"fee": row})
}

// POST /api/v1/admin/travel/reconcile: run reconciliation now.
func (h *BusHandler) AdminReconcile(c *gin.Context) {
	sum, err := h.svc.ReconcileBus(c.Request.Context())
	if err != nil {
		Fail(c, err)
		return
	}
	h.audit(c, "travel.reconcile", "travel_recon_run", strconv.FormatInt(sum.RunID, 10), gin.H{"changed": sum.Changed})
	c.JSON(http.StatusOK, gin.H{"run": sum})
}

// GET /api/v1/admin/travel/reconciliation
func (h *BusHandler) AdminReconRuns(c *gin.Context) {
	rows, err := h.svc.q.ListReconRuns(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": rows})
}

// GET /api/v1/admin/travel/calls
func (h *BusHandler) AdminCalls(c *gin.Context) {
	rows, err := h.svc.q.ListRecentTravelCalls(c.Request.Context(), 100)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"calls": rows})
}
