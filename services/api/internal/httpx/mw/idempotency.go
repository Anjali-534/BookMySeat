package mw

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

const (
	HeaderIdempotencyKey = "Idempotency-Key"
	HeaderReplayed       = "Idempotent-Replayed"

	idemLock = 60 * time.Second // how long an in-flight request owns the key
	idemTTL  = 24 * time.Hour   // how long a completed response is replayed
	idemMax  = int64(1 << 20)   // bodies above 1 MiB are rejected earlier by MaxBody
)

var validIdemKey = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)

// Idempotency makes a POST safe to retry. Must run after RequireAuth; keys
// are scoped per user.
//
//   - first request: key is reserved (in_progress), handler runs, response stored
//   - retry with same key + same body: stored response replayed, with Idempotent-Replayed: true
//   - retry while the first is still running: 409 idempotency_in_progress
//   - same key, different body or route: 422 idempotency_key_reused
//   - handler returned 5xx: key released so the client can retry
func Idempotency(q *db.Queries, log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader(HeaderIdempotencyKey)
		if key == "" {
			httpx.Fail(c, http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key header is required")
			return
		}
		if !validIdemKey.MatchString(key) {
			httpx.Fail(c, http.StatusBadRequest, "idempotency_key_invalid", "Idempotency-Key must be 8-128 characters [A-Za-z0-9._:-]")
			return
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, idemMax+1))
		if err != nil {
			httpx.Fail(c, http.StatusBadRequest, "invalid_body", "Could not read request body")
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))

		uid := httpx.UserID(c)
		ctx := c.Request.Context()
		hash := requestHash(c.Request.Method, c.Request.URL.Path, body)
		now := time.Now()

		n, err := q.InsertIdempotencyKey(ctx, db.InsertIdempotencyKeyParams{
			UserID: uid, IdemKey: key, Method: c.Request.Method, Path: c.Request.URL.Path,
			RequestHash: hash, LockedUntil: now.Add(idemLock), ExpiresAt: now.Add(idemTTL),
		})
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if n == 0 {
			// Key already exists: replay, reject, or reclaim a stale one.
			row, err := q.GetIdempotencyKey(ctx, db.GetIdempotencyKeyParams{UserID: uid, IdemKey: key})
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.Fail(c, http.StatusConflict, "idempotency_in_progress", "Request is being processed. Retry shortly.")
				return
			}
			if err != nil {
				httpx.Internal(c, err)
				return
			}
			stale := now.After(row.ExpiresAt) || (row.Status == "in_progress" && now.After(row.LockedUntil))
			switch {
			case stale:
				took, err := q.TakeOverIdempotencyKey(ctx, db.TakeOverIdempotencyKeyParams{
					UserID: uid, IdemKey: key, Method: c.Request.Method, Path: c.Request.URL.Path,
					RequestHash: hash, LockedUntil: now.Add(idemLock), ExpiresAt: now.Add(idemTTL),
				})
				if err != nil {
					httpx.Internal(c, err)
					return
				}
				if took == 0 {
					c.Header("Retry-After", "1")
					httpx.Fail(c, http.StatusConflict, "idempotency_in_progress", "Request is being processed. Retry shortly.")
					return
				}
			case row.RequestHash != hash:
				httpx.Fail(c, http.StatusUnprocessableEntity, "idempotency_key_reused",
					"This Idempotency-Key was already used for a different request")
				return
			case row.Status == "in_progress":
				c.Header("Retry-After", "1")
				httpx.Fail(c, http.StatusConflict, "idempotency_in_progress", "Request is being processed. Retry shortly.")
				return
			default: // done → replay
				ct := "application/json; charset=utf-8"
				if row.ContentType != nil {
					ct = *row.ContentType
				}
				code := http.StatusOK
				if row.ResponseCode != nil {
					code = int(*row.ResponseCode)
				}
				c.Header(HeaderReplayed, "true")
				c.Data(code, ct, row.ResponseBody)
				c.Abort()
				return
			}
		}

		// We own the key: run the handler and capture its response.
		rec := &recorder{ResponseWriter: c.Writer}
		c.Writer = rec
		c.Next()

		// Persist even if the client disconnected.
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		status := rec.Status()
		if status >= 500 {
			if err := q.DeleteIdempotencyKey(bg, db.DeleteIdempotencyKeyParams{UserID: uid, IdemKey: key}); err != nil {
				log.Error("idempotency release failed", "err", err)
			}
			return
		}
		ct := rec.Header().Get("Content-Type")
		if err := q.CompleteIdempotencyKey(bg, db.CompleteIdempotencyKeyParams{
			UserID: uid, IdemKey: key, ResponseCode: httpx.Ptr(int32(status)),
			ResponseBody: rec.buf.Bytes(), ContentType: &ct,
		}); err != nil {
			log.Error("idempotency store failed", "err", err, "key", key)
		}
	}
}

func requestHash(method, path string, body []byte) string {
	h := sha256.New()
	h.Write([]byte(method + "\n" + path + "\n" + strconv.Itoa(len(body)) + "\n"))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

type recorder struct {
	gin.ResponseWriter
	buf bytes.Buffer
}

func (r *recorder) Write(b []byte) (int, error) {
	r.buf.Write(b)
	return r.ResponseWriter.Write(b)
}

func (r *recorder) WriteString(s string) (int, error) {
	r.buf.WriteString(s)
	return r.ResponseWriter.WriteString(s)
}
