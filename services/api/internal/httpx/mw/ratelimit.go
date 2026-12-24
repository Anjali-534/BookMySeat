package mw

import (
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis_rate/v10"

	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

// RateLimitIP limits requests per client IP for a named bucket using Redis
// (shared across API instances). Fails closed if Redis is unavailable,
// because these buckets protect auth endpoints.
func RateLimitIP(limiter *redis_rate.Limiter, log *slog.Logger, bucket string, limit redis_rate.Limit) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := "rl:" + bucket + ":" + c.ClientIP()
		res, err := limiter.Allow(c.Request.Context(), key, limit)
		if err != nil {
			log.Error("rate limiter unavailable", "err", err, "bucket", bucket)
			httpx.Fail(c, http.StatusServiceUnavailable, "unavailable", "Service temporarily unavailable")
			return
		}
		c.Header("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
		if res.Allowed == 0 {
			secs := int(res.RetryAfter.Seconds()) + 1
			c.Header("Retry-After", strconv.Itoa(secs))
			httpx.FailWith(c, http.StatusTooManyRequests, "rate_limited", "Too many requests. Please slow down.",
				map[string]int{"retry_after_seconds": secs})
			return
		}
		c.Next()
	}
}

// RateLimitUser limits requests per authenticated user (must run after
// RequireAuth). Used for actions like seat holds that are cheap to spam.
func RateLimitUser(limiter *redis_rate.Limiter, log *slog.Logger, bucket string, limit redis_rate.Limit) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := "rl:" + bucket + ":u:" + httpx.UserID(c).String()
		res, err := limiter.Allow(c.Request.Context(), key, limit)
		if err != nil {
			log.Error("rate limiter unavailable", "err", err, "bucket", bucket)
			httpx.Fail(c, http.StatusServiceUnavailable, "unavailable", "Service temporarily unavailable")
			return
		}
		if res.Allowed == 0 {
			secs := int(res.RetryAfter.Seconds()) + 1
			c.Header("Retry-After", strconv.Itoa(secs))
			httpx.FailWith(c, http.StatusTooManyRequests, "rate_limited", "Too many requests. Please slow down.",
				map[string]int{"retry_after_seconds": secs})
			return
		}
		c.Next()
	}
}
