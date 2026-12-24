// Package seatevents fans seat status changes out to browsers and apps.
//
// Writers (holds, payments, expiry, cancellations) publish to a Redis channel
// per show after their transaction commits; every API instance relays the
// channel to its connected SSE clients.
//
// The stream is public, so each message carries ONLY seat_id and status.
// Hold, booking and user ids never leave the server.
package seatevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

// Event is the full public payload. Do not add fields.
type Event struct {
	SeatID uuid.UUID `json:"seat_id"`
	Status string    `json:"status"` // available | held | booked
}

func channel(showID uuid.UUID) string { return "seats:" + showID.String() }

// Change is one seat of one show or seated session (as returned by the
// seat-release queries).
type Change struct {
	ShowID uuid.UUID // the show or session id (show_seats.resource_id)
	SeatID uuid.UUID
	Status string
}

type Publisher struct {
	rdb *redis.Client
	log *slog.Logger
}

func NewPublisher(rdb *redis.Client, log *slog.Logger) *Publisher {
	return &Publisher{rdb: rdb, log: log}
}

// Publish sends changes; best effort (clients also refetch the map on
// reconnect). Call only after the transaction that made the change commits.
func (p *Publisher) Publish(ctx context.Context, changes []Change) {
	if p == nil || len(changes) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	pipe := p.rdb.Pipeline()
	for _, ch := range changes {
		b, _ := json.Marshal(Event{SeatID: ch.SeatID, Status: ch.Status})
		pipe.Publish(ctx, channel(ch.ShowID), b)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		p.log.Warn("seat events publish failed", "err", err, "count", len(changes))
	}
}

// Same is a helper for "all these seats of one show now have this status".
func Same(showID uuid.UUID, status string, seatIDs []uuid.UUID) []Change {
	out := make([]Change, len(seatIDs))
	for i, s := range seatIDs {
		out[i] = Change{ShowID: showID, SeatID: s, Status: status}
	}
	return out
}

// ---------- SSE ----------

type StreamConfig struct {
	MaxPerIP    int           // concurrent streams per client IP, across all instances
	MaxDuration time.Duration // a stream is closed after this; EventSource reconnects
	MaxTotal    int64         // per instance
	Heartbeat   time.Duration
	// Stop closes every open stream when it's closed (API shutdown), so
	// http.Server.Shutdown doesn't wait for them. nil = never.
	Stop <-chan struct{}
}

type Stream struct {
	rdb    *redis.Client
	log    *slog.Logger
	cfg    StreamConfig
	active atomic.Int64
	// ShowOpen reports whether the show exists and is bookable.
	ShowOpen func(ctx context.Context, showID uuid.UUID) (bool, error)
}

func NewStream(rdb *redis.Client, log *slog.Logger, cfg StreamConfig) *Stream {
	if cfg.Heartbeat == 0 {
		cfg.Heartbeat = 20 * time.Second
	}
	if cfg.MaxTotal == 0 {
		cfg.MaxTotal = 5000
	}
	return &Stream{rdb: rdb, log: log, cfg: cfg}
}

// The per-IP counter expires if no stream on that IP heartbeats for this long,
// so a crashed instance can't lock an IP out permanently.
const ipKeyTTL = 90 * time.Second

func ipKey(ip string) string { return "sse:ip:" + ip }

// acquire reserves one stream slot for ip. Returns false when the IP is at its limit.
func (s *Stream) acquire(ctx context.Context, ip string) (bool, error) {
	key := ipKey(ip)
	pipe := s.rdb.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, ipKeyTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	if incr.Val() > int64(s.cfg.MaxPerIP) {
		s.release(ip)
		return false, nil
	}
	return true, nil
}

func (s *Stream) release(ip string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Never go below zero (the key may have expired meanwhile).
	const lua = `local v = redis.call('DECR', KEYS[1]) if v <= 0 then redis.call('DEL', KEYS[1]) end return v`
	if err := s.rdb.Eval(ctx, lua, []string{ipKey(ip)}).Err(); err != nil {
		s.log.Warn("sse release failed", "err", err)
	}
}

// Serve handles GET /api/v1/shows/:showId/seats/stream and
// /api/v1/sessions/:sessionId/seats/stream (a seated event session's seats
// use the same channel scheme: seats:<session id>).
func (s *Stream) Serve(c *gin.Context) {
	showID, err := uuid.Parse(c.Param("showId") + c.Param("sessionId"))
	if err != nil {
		httpx.NotFound(c)
		return
	}
	ctx := c.Request.Context()
	if s.ShowOpen != nil {
		open, err := s.ShowOpen(ctx, showID)
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if !open {
			httpx.NotFound(c)
			return
		}
	}
	if s.active.Load() >= s.cfg.MaxTotal {
		c.Header("Retry-After", "10")
		httpx.Fail(c, http.StatusServiceUnavailable, "stream_busy", "Live seat updates are busy. Retrying shortly.")
		return
	}
	ip := c.ClientIP()
	ok, err := s.acquire(ctx, ip)
	if err != nil {
		httpx.Fail(c, http.StatusServiceUnavailable, "unavailable", "Live seat updates unavailable")
		return
	}
	if !ok {
		c.Header("Retry-After", "30")
		httpx.Fail(c, http.StatusTooManyRequests, "too_many_streams", "Too many live seat views open from your network. Close a tab and retry.")
		return
	}
	s.active.Add(1)
	defer func() {
		s.active.Add(-1)
		s.release(ip)
	}()

	sub := s.rdb.Subscribe(ctx, channel(showID))
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil { // wait for the subscription to be live
		httpx.Fail(c, http.StatusServiceUnavailable, "unavailable", "Live seat updates unavailable")
		return
	}
	msgs := sub.Channel(redis.WithChannelSize(256))

	w := c.Writer
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, "retry: 3000\n: connected\n\n"); err != nil {
		return
	}
	w.Flush()

	hb := time.NewTicker(s.cfg.Heartbeat)
	defer hb.Stop()
	deadline := time.NewTimer(s.cfg.MaxDuration)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.cfg.Stop:
			return // EventSource reconnects by itself (retry: 3000)
		case <-deadline.C:
			_, _ = fmt.Fprint(w, "event: reconnect\ndata: {}\n\n")
			w.Flush()
			return
		case <-hb.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			w.Flush()
			_ = s.rdb.Expire(ctx, ipKey(ip), ipKeyTTL).Err()
		case m, ok := <-msgs:
			if !ok {
				return
			}
			// Re-encode through Event so only the two public fields can ever be sent.
			var ev Event
			if err := json.Unmarshal([]byte(m.Payload), &ev); err != nil || ev.SeatID == uuid.Nil {
				continue
			}
			b, _ := json.Marshal(ev)
			if _, err := fmt.Fprintf(w, "event: seat\ndata: %s\n\n", b); err != nil {
				return
			}
			w.Flush()
		}
	}
}

// ErrNotOpen can be returned by ShowOpen implementations.
var ErrNotOpen = errors.New("show not open")
