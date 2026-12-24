package kyc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
)

// Handler serves partner KYC and bank details (owner only) and the admin
// review. Responses carry last-4 values only: the read queries never select
// the encrypted columns, so a full PAN or account number can't leak.
type Handler struct {
	pool *pgxpool.Pool
	q    *db.Queries
	box  *Box
}

func NewHandler(pool *pgxpool.Pool, box *Box) *Handler {
	return &Handler{pool: pool, q: db.New(pool), box: box}
}

// ErrKYCRequired is returned when a partner tries to publish before an admin
// approved their KYC.
var ErrKYCRequired = booking.Errf(http.StatusForbidden, "kyc_required",
	"Your KYC must be approved before you can publish. Complete it under KYC & bank details.")

// RequireVerified returns ErrKYCRequired unless the partner's KYC is verified.
func RequireVerified(ctx context.Context, q *db.Queries, partnerID uuid.UUID) error {
	ok, err := q.KYCVerified(ctx, partnerID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrKYCRequired
	}
	return nil
}

// ---------- views ----------

type kycView struct {
	LegalName    *string    `json:"legal_name"`
	PANLast4     *string    `json:"pan_last4"`
	GSTIN        *string    `json:"gstin"`
	LegalAddress *string    `json:"legal_address"`
	Status       string     `json:"status"` // draft | submitted | verified | rejected
	RejectReason *string    `json:"reject_reason"`
	SubmittedAt  *time.Time `json:"submitted_at"`
	ReviewedAt   *time.Time `json:"reviewed_at"`
}

type payoutView struct {
	Status         string     `json:"status"` // active | on_hold
	HoldReason     *string    `json:"hold_reason"`
	BankVerifiedAt *time.Time `json:"bank_verified_at"`
}

func (h *Handler) load(ctx context.Context, partnerID uuid.UUID) (gin.H, error) {
	var kv *kycView
	k, err := h.q.GetKYC(ctx, partnerID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, err
	default:
		kv = &kycView{LegalName: k.LegalName, PANLast4: k.PanLast4, GSTIN: k.Gstin, LegalAddress: k.LegalAddress,
			Status: k.Status, RejectReason: k.RejectReason, SubmittedAt: k.SubmittedAt, ReviewedAt: k.ReviewedAt}
	}
	accts, err := h.q.ListBankAccounts(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	p, err := h.q.GetPartnerPayout(ctx, partnerID)
	if err != nil {
		return nil, err
	}
	return gin.H{"kyc": kv, "bank_accounts": accts,
		"payout": payoutView{Status: p.PayoutStatus, HoldReason: p.PayoutHoldReason, BankVerifiedAt: p.BankVerifiedAt}}, nil
}

// GET /api/v1/partner/:partnerId/kyc  (owner)
func (h *Handler) Get(c *gin.Context) {
	out, err := h.load(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func audit(c *gin.Context, q *db.Queries, action, partnerID string, data any) error {
	b, _ := json.Marshal(data)
	uid := httpx.UserID(c)
	return q.InsertAudit(c.Request.Context(), db.InsertAuditParams{
		ActorUserID: &uid, Action: action, Entity: "partner", EntityID: &partnerID, Data: b,
		RequestID: httpx.Ptr(c.GetString(httpx.CtxRequestID)),
	})
}

// ---------- KYC (owner) ----------

type kycReq struct {
	LegalName    string `json:"legal_name" binding:"required,min=2,max=200"`
	PAN          string `json:"pan" binding:"max=20"` // empty = keep the PAN on file
	GSTIN        string `json:"gstin" binding:"max=20"`
	LegalAddress string `json:"legal_address" binding:"required,min=10,max=500"`
}

// PUT /api/v1/partner/:partnerId/kyc  (owner): saves and submits for review.
// Editing approved KYC sends it back to review: what is already live stays
// live, but nothing new can be published until it is approved again.
func (h *Handler) Put(c *gin.Context) {
	var req kycReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	pan, gstin := Normalise(req.PAN), Normalise(req.GSTIN)
	if pan != "" && !ValidPAN(pan) {
		httpx.Fail(c, http.StatusBadRequest, "pan_invalid", "PAN must look like ABCDE1234F")
		return
	}
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		var sealed []byte
		var last4 string
		if pan == "" {
			cur, err := q.GetKYCPanEnc(ctx, pid)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && cur.PanEnc == nil) {
				return booking.Errf(http.StatusBadRequest, "pan_required", "Enter your PAN")
			}
			if err != nil {
				return err
			}
			sealed, last4 = cur.PanEnc, *cur.PanLast4
			if gstin != "" { // the GSTIN must contain the PAN on file
				if pan, err = h.box.Open(pid, FieldPAN, sealed); err != nil {
					return err
				}
			}
		} else {
			var err error
			if sealed, err = h.box.Seal(pid, FieldPAN, pan); err != nil {
				return err
			}
			last4 = Last4(pan)
		}
		var gst *string
		if gstin != "" {
			if msg := GSTINError(gstin, pan); msg != "" {
				return booking.Errf(http.StatusBadRequest, "gstin_invalid", msg)
			}
			gst = &gstin
		}
		if _, err := q.UpsertKYC(ctx, db.UpsertKYCParams{
			PartnerID: pid, LegalName: httpx.Ptr(strings.TrimSpace(req.LegalName)), PanEnc: sealed, PanLast4: &last4,
			Gstin: gst, LegalAddress: httpx.Ptr(strings.TrimSpace(req.LegalAddress)),
		}); err != nil {
			return err
		}
		return audit(c, q, "kyc.submit", pid.String(), map[string]any{"pan_last4": last4, "gstin_set": gst != nil})
	})
	if err != nil {
		booking.Fail(c, err)
		return
	}
	h.Get(c)
}

// ---------- bank accounts (owner) ----------

type bankReq struct {
	HolderName    string `json:"holder_name" binding:"required,min=2,max=120"`
	AccountNumber string `json:"account_number" binding:"max=30"` // required when adding; empty on edit = keep
	IFSC          string `json:"ifsc" binding:"required,max=20"`
	MakePrimary   *bool  `json:"make_primary"` // adding only; default true
}

func (h *Handler) validateBank(req bankReq, adding bool) (acct, ifsc string, err error) {
	acct, ifsc = Normalise(req.AccountNumber), Normalise(req.IFSC)
	if !ValidIFSC(ifsc) {
		return "", "", booking.Errf(http.StatusBadRequest, "ifsc_invalid", "IFSC must look like HDFC0001234 (4 letters, 0, 6 letters or digits)")
	}
	if (adding || acct != "") && !ValidAccountNumber(acct) {
		return "", "", booking.Errf(http.StatusBadRequest, "account_invalid", "Account number must be 9-18 digits")
	}
	return acct, ifsc, nil
}

// bankChanged puts the partner's payouts on hold (no settlements, no Route
// releases until an admin re-verifies), writes an audit entry with the
// last 4 digits only, and notifies every owner by SMS and email.
func (h *Handler) bankChanged(c *gin.Context, q *db.Queries, action string, acct db.ListBankAccountsRow) error {
	ctx := c.Request.Context()
	pid := httpx.PartnerID(c)
	p, err := q.LockPartner(ctx, pid)
	if err != nil {
		return err
	}
	reason := fmt.Sprintf("Bank details changed on %s; waiting for re-verification", time.Now().In(ist).Format("2 Jan 2006, 3:04 PM"))
	if err := q.HoldPartnerPayouts(ctx, db.HoldPartnerPayoutsParams{ID: pid, Reason: &reason}); err != nil {
		return err
	}
	if err := audit(c, q, action, pid.String(), map[string]any{
		"bank_account_id": acct.ID, "account_last4": acct.AccountLast4, "ifsc": acct.Ifsc, "is_primary": acct.IsPrimary,
		"payout_status": "on_hold",
	}); err != nil {
		return err
	}
	owners, err := q.ListPartnerOwners(ctx, pid)
	if err != nil {
		return err
	}
	key := "bank:" + pid.String() + ":" + uuid.NewString()
	for _, o := range owners {
		if err := notify.Enqueue(ctx, q, notify.Message{
			UserID: o.ID, Kind: notify.KindBankChanged, Key: key + ":" + o.ID.String(),
			Data:  map[string]string{"phone": o.Phone, "email": o.Email, "partner_id": pid.String()},
			Title: "Bank details changed for " + p.DisplayName,
			Body: fmt.Sprintf("Payout account ending %s (IFSC %s) was added or changed. Payouts are on hold until our team re-verifies it. "+
				"If you didn't make this change, contact support immediately.", acct.AccountLast4, acct.Ifsc),
		}, notify.ChannelSMS, notify.ChannelEmail); err != nil {
			return err
		}
	}
	return nil
}

var ist = time.FixedZone("IST", 5*3600+1800)

// POST /api/v1/partner/:partnerId/bank-accounts  (owner)
func (h *Handler) AddBankAccount(c *gin.Context) {
	var req bankReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	acct, ifsc, err := h.validateBank(req, true)
	if err != nil {
		booking.Fail(c, err)
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		n, err := q.CountBankAccounts(ctx, pid)
		if err != nil {
			return err
		}
		if n >= 5 {
			return booking.Errf(http.StatusConflict, "bank_limit", "You can keep up to 5 bank accounts")
		}
		primary := n == 0 || req.MakePrimary == nil || *req.MakePrimary
		if primary {
			if err := q.ClearPrimaryBankAccount(ctx, pid); err != nil {
				return err
			}
		}
		sealed, err := h.box.Seal(pid, FieldAccount, acct)
		if err != nil {
			return err
		}
		row, err := q.InsertBankAccount(ctx, db.InsertBankAccountParams{
			PartnerID: pid, HolderName: strings.TrimSpace(req.HolderName), AccountNoEnc: sealed, AccountLast4: Last4(acct),
			Ifsc: ifsc, IsPrimary: primary, CreatedBy: &uid,
		})
		if err != nil {
			return err
		}
		return h.bankChanged(c, q, "bank.add", db.ListBankAccountsRow(row))
	})
	h.reply(c, err, http.StatusCreated)
}

// PUT /api/v1/partner/:partnerId/bank-accounts/:accountId  (owner)
func (h *Handler) UpdateBankAccount(c *gin.Context) {
	id, err := uuid.Parse(c.Param("accountId"))
	if err != nil {
		httpx.NotFound(c)
		return
	}
	var req bankReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	acct, ifsc, err := h.validateBank(req, false)
	if err != nil {
		booking.Fail(c, err)
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if _, err := q.GetBankAccount(ctx, db.GetBankAccountParams{ID: id, PartnerID: pid}); err != nil {
			return err
		}
		p := db.UpdateBankAccountParams{ID: id, PartnerID: pid, HolderName: strings.TrimSpace(req.HolderName), Ifsc: ifsc}
		if acct != "" {
			sealed, err := h.box.Seal(pid, FieldAccount, acct)
			if err != nil {
				return err
			}
			p.AccountNoEnc, p.AccountLast4 = sealed, httpx.Ptr(Last4(acct))
		}
		row, err := q.UpdateBankAccount(ctx, p)
		if err != nil {
			return err
		}
		return h.bankChanged(c, q, "bank.edit", db.ListBankAccountsRow(row))
	})
	h.reply(c, err, http.StatusOK)
}

// POST /api/v1/partner/:partnerId/bank-accounts/:accountId/primary  (owner)
func (h *Handler) SetPrimary(c *gin.Context) {
	id, err := uuid.Parse(c.Param("accountId"))
	if err != nil {
		httpx.NotFound(c)
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		a, err := q.GetBankAccount(ctx, db.GetBankAccountParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		if a.IsPrimary {
			return nil // no change, no hold
		}
		if err := q.ClearPrimaryBankAccount(ctx, pid); err != nil {
			return err
		}
		if err := q.SetPrimaryBankAccount(ctx, db.SetPrimaryBankAccountParams{ID: id, PartnerID: pid}); err != nil {
			return err
		}
		return h.bankChanged(c, q, "bank.primary", db.ListBankAccountsRow{ID: a.ID, HolderName: a.HolderName,
			AccountLast4: a.AccountLast4, Ifsc: a.Ifsc, IsPrimary: true})
	})
	h.reply(c, err, http.StatusOK)
}

func (h *Handler) reply(c *gin.Context, err error, status int) {
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		booking.Fail(c, err)
		return
	}
	out, err := h.load(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(status, out)
}

// ---------- admin ----------

func adminPartnerID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.NotFound(c)
		return uuid.Nil, false
	}
	return id, true
}

// GET /api/v1/admin/partners/:id/kyc
func (h *Handler) AdminGet(c *gin.Context) {
	id, ok := adminPartnerID(c)
	if !ok {
		return
	}
	out, err := h.load(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

type reviewReq struct {
	Action string  `json:"action" binding:"required,oneof=approve reject"`
	Reason *string `json:"reason" binding:"omitempty,max=300"`
}

// POST /api/v1/admin/partners/:id/kyc  {action: approve | reject, reason}
func (h *Handler) AdminReview(c *gin.Context) {
	id, ok := adminPartnerID(c)
	if !ok {
		return
	}
	var req reviewReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	status := "verified"
	if req.Action == "reject" {
		status = "rejected"
		if req.Reason == nil || strings.TrimSpace(*req.Reason) == "" {
			httpx.Fail(c, http.StatusBadRequest, "reason_required", "Give a reason the partner will see")
			return
		}
	} else {
		req.Reason = nil
	}
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		row, err := q.ReviewKYC(ctx, db.ReviewKYCParams{PartnerID: id, Status: status, Reason: req.Reason, ReviewedBy: &uid})
		if err != nil {
			return err
		}
		return audit(c, q, "kyc."+req.Action, id.String(), map[string]any{"pan_last4": row.PanLast4, "reason": req.Reason})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(c, http.StatusConflict, "kyc_not_submitted", "This partner hasn't submitted KYC yet")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	h.AdminGet(c)
}

// POST /api/v1/admin/partners/:id/bank/verify: the admin checked the
// primary bank account; payouts resume and skipped settlements are queued.
func (h *Handler) AdminVerifyBank(c *gin.Context) {
	id, ok := adminPartnerID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if _, err := q.LockPartner(ctx, id); err != nil {
			return err
		}
		accts, err := q.ListBankAccounts(ctx, id)
		if err != nil {
			return err
		}
		if len(accts) == 0 || !accts[0].IsPrimary {
			return booking.Errf(http.StatusConflict, "no_bank_account", "This partner has no primary bank account to verify")
		}
		if _, err := q.VerifyPartnerBank(ctx, db.VerifyPartnerBankParams{ID: id, VerifiedBy: &uid}); err != nil {
			return err
		}
		queued, err := booking.OnBankVerified(ctx, q, id)
		if err != nil {
			return err
		}
		return audit(c, q, "bank.verify", id.String(), map[string]any{
			"bank_account_id": accts[0].ID, "account_last4": accts[0].AccountLast4, "ifsc": accts[0].Ifsc, "jobs_queued": queued,
		})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		booking.Fail(c, err)
		return
	}
	h.AdminGet(c)
}
