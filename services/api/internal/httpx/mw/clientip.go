package mw

import (
	"crypto/subtle"
	"net"
	"net/netip"

	"github.com/gin-gonic/gin"
)

const (
	HeaderBFFSecret = "X-BFF-Secret"
	HeaderClientIP  = "X-Client-IP"
)

// BFFClientIP lets the Next.js server-side proxies (web/partner/admin) pass
// the end user's IP. Without it, every browser request would appear to come
// from the Vercel server and share one rate-limit bucket.
//
// The header is trusted only when X-BFF-Secret matches BFF_SHARED_SECRET
// (constant-time compare). Otherwise both headers are ignored, so a client
// can't spoof its IP. Must run before anything reads c.ClientIP().
func BFFClientIP(secret string) gin.HandlerFunc {
	if secret == "" {
		return func(c *gin.Context) { c.Next() }
	}
	want := []byte(secret)
	return func(c *gin.Context) {
		got := c.GetHeader(HeaderBFFSecret)
		if got != "" && subtle.ConstantTimeCompare([]byte(got), want) == 1 {
			if ip, err := netip.ParseAddr(c.GetHeader(HeaderClientIP)); err == nil {
				c.Request.RemoteAddr = net.JoinHostPort(ip.Unmap().String(), "0")
			}
		}
		c.Request.Header.Del(HeaderBFFSecret)
		c.Next()
	}
}
