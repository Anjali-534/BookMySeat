// Package server wires dependencies and routes into a Gin engine.
package server

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis_rate/v10"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/google/uuid"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/catalog"
	"github.com/Anjali-534/bookmyseat/services/api/internal/cities"
	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/events"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx/mw"
	"github.com/Anjali-534/bookmyseat/services/api/internal/inventory"
	"github.com/Anjali-534/bookmyseat/services/api/internal/kyc"
	"github.com/Anjali-534/bookmyseat/services/api/internal/partners"
	"github.com/Anjali-534/bookmyseat/services/api/internal/payments/razorpay"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/restaurants"
	"github.com/Anjali-534/bookmyseat/services/api/internal/search"
	"github.com/Anjali-534/bookmyseat/services/api/internal/seatevents"
	"github.com/Anjali-534/bookmyseat/services/api/internal/tickets"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
	"github.com/Anjali-534/bookmyseat/services/api/internal/users"
)

type Deps struct {
	Cfg   config.Config
	Log   *slog.Logger
	Pool  *pgxpool.Pool
	Redis *redis.Client
	SMS   auth.SmsSender
	// Gateway overrides the payment gateway built from config (tests pass a Fake).
	Gateway razorpay.Gateway
	// Bus overrides the bus supplier built from config (tests pass a Mock).
	Bus bus.Provider
	// Flight overrides the flight supplier built from Cfg (tests).
	Flight flight.Provider
	// Stop ends open SSE streams when closed (pass the shutdown signal). Optional.
	Stop <-chan struct{}
}

// AuthRateLimits per client IP (exported so tests can tighten or relax them).
type AuthRateLimits struct {
	Send, Verify, Refresh redis_rate.Limit
	Hold                  redis_rate.Limit // seat holds per user
	StreamConnect         redis_rate.Limit // SSE connects per IP
	Search                redis_rate.Limit // search queries per IP
}

var DefaultAuthRateLimits = AuthRateLimits{
	Send:          redis_rate.PerMinute(10),
	Verify:        redis_rate.PerMinute(20),
	Refresh:       redis_rate.PerMinute(60),
	Hold:          redis_rate.PerMinute(20),
	StreamConnect: redis_rate.PerMinute(30),
	Search:        redis_rate.PerMinute(60),
}

func New(d Deps, limits AuthRateLimits) (*gin.Engine, error) {
	if d.Cfg.IsDev() || d.Cfg.AppEnv == "test" {
		gin.SetMode(gin.DebugMode)
		if d.Cfg.AppEnv == "test" {
			gin.SetMode(gin.TestMode)
		}
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.HandleMethodNotAllowed = false
	if err := r.SetTrustedProxies(nilIfEmpty(d.Cfg.TrustedProxies)); err != nil {
		return nil, err
	}

	q := db.New(d.Pool)
	tokens := auth.NewTokens(d.Cfg.JWTSecret, d.Cfg.JWTIssuer, d.Cfg.AccessTokenTTL)
	otp := auth.NewOTP(d.Redis, auth.OTPConfig{
		Pepper: d.Cfg.OTPPepper, TTL: d.Cfg.OTPTTL, MaxAttempts: d.Cfg.OTPMaxAttempts, Lockout: d.Cfg.OTPLockout,
		ResendCooldown: d.Cfg.OTPResendCooldown, MaxSendsPerHour: d.Cfg.OTPMaxSendsPerHour,
	}, d.SMS)
	authSvc := auth.NewService(d.Pool, tokens, otp, d.Cfg.RefreshTokenTTL, d.Cfg.RefreshReuseGrace)
	limiter := redis_rate.NewLimiter(d.Redis)
	if limits.Hold.Rate == 0 {
		limits.Hold = DefaultAuthRateLimits.Hold
	}
	if limits.StreamConnect.Rate == 0 {
		limits.StreamConnect = DefaultAuthRateLimits.StreamConnect
	}
	if limits.Search.Rate == 0 {
		limits.Search = DefaultAuthRateLimits.Search
	}

	authH := auth.NewHandler(authSvc, d.Log)
	usersH := users.NewHandler(q)
	citiesH := cities.NewHandler(q)
	partnersH := partners.NewHandler(d.Pool)

	gw := d.Gateway
	if gw == nil {
		gw = razorpay.FromConfig(d.Cfg.PaymentProvider, d.Cfg.RazorpayKeyID, d.Cfg.RazorpayKeySecret, config.FakeKeySecret)
	}
	pub := seatevents.NewPublisher(d.Redis, d.Log)
	bcfg := BookingConfig(d.Cfg)
	busCfg, err := BusConfig(d.Cfg, d.Redis, d.Bus)
	if err != nil {
		return nil, err
	}
	bcfg.Bus = busCfg
	if bcfg.Flight, err = FlightConfig(d.Cfg, d.Redis, d.Flight); err != nil {
		return nil, err
	}
	bookSvc := booking.NewService(d.Pool, gw, pub, bcfg, d.Log)
	busH := booking.NewBusHandler(bookSvc, d.Redis, d.Cfg.BusEnabled())
	flightH := booking.NewFlightHandler(bookSvc, d.Redis)
	bookingH := booking.NewHandler(bookSvc)
	webhook := booking.NewWebhook(bookSvc, d.Cfg.WebhookSecret(), d.Log)
	catalogH := catalog.NewHandler(q)
	invH := inventory.NewHandler(d.Pool, bookSvc, d.Cfg.ShowCleanupGap, QRSigner(d.Cfg))
	stream := seatevents.NewStream(d.Redis, d.Log, seatevents.StreamConfig{
		MaxPerIP: max(d.Cfg.SSEMaxPerIP, 1), MaxDuration: cmp.Or(d.Cfg.SSEMaxDuration, 30*time.Minute),
		Stop: d.Stop,
	})
	stream.ShowOpen = func(ctx context.Context, id uuid.UUID) (bool, error) { return q.SeatsOpen(ctx, id) }
	eventsH := events.NewHandler(d.Pool, bookSvc, d.Cfg.ShowCleanupGap)
	box, err := kyc.NewBox(d.Cfg.KYCKey())
	if err != nil {
		return nil, err
	}
	kycH := kyc.NewHandler(d.Pool, box)
	restH := restaurants.NewHandler(d.Pool, bookSvc, d.Log)
	searchH := search.NewHandler(d.Pool)

	r.Use(mw.BFFClientIP(d.Cfg.BFFSharedSecret), mw.RequestID(), mw.Recover(d.Log), mw.Logger(d.Log),
		mw.CORS(d.Cfg.CORSAllowedOrigins), mw.MaxBody(1<<20))

	r.NoRoute(func(c *gin.Context) { httpx.NotFound(c) })
	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := d.Pool.Ping(ctx); err != nil {
			httpx.Fail(c, http.StatusServiceUnavailable, "db_unavailable", "Database unavailable")
			return
		}
		if err := d.Redis.Ping(ctx).Err(); err != nil {
			httpx.Fail(c, http.StatusServiceUnavailable, "redis_unavailable", "Redis unavailable")
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	v1 := r.Group("/api/v1")

	// ---- auth (rate-limited per IP; OTP also limited per phone inside the service)
	a := v1.Group("/auth")
	a.POST("/otp/send", mw.RateLimitIP(limiter, d.Log, "otp_send", limits.Send), authH.SendOTP)
	a.POST("/otp/verify", mw.RateLimitIP(limiter, d.Log, "otp_verify", limits.Verify), authH.VerifyOTP)
	a.POST("/refresh", mw.RateLimitIP(limiter, d.Log, "refresh", limits.Refresh), authH.Refresh)
	a.POST("/logout", mw.RateLimitIP(limiter, d.Log, "refresh", limits.Refresh), authH.Logout)

	// ---- public catalogue
	v1.GET("/cities", citiesH.List)
	v1.GET("/cities/:slug/movies", catalogH.CityMovies)
	v1.GET("/movies", catalogH.ListMovies)
	v1.GET("/movies/:slug", catalogH.GetMovie)
	v1.GET("/movies/:slug/shows", catalogH.MovieShows)
	v1.GET("/shows/:showId", catalogH.GetShow)
	v1.GET("/shows/:showId/seats", catalogH.SeatMap)
	// Live seat updates (SSE). Per-IP concurrent cap inside the handler, plus
	// a connect-rate limit so reconnect storms can't hammer Redis.
	v1.GET("/shows/:showId/seats/stream", mw.RateLimitIP(limiter, d.Log, "sse_connect", limits.StreamConnect), stream.Serve)
	// Events (only approved content is ever served here).
	v1.GET("/event-categories", eventsH.Categories)
	v1.GET("/gst-rates", eventsH.GSTRates)
	v1.GET("/cities/:slug/events", eventsH.CityEvents)
	v1.GET("/cities/:slug/home", eventsH.CityHome)
	v1.GET("/events/:slug", eventsH.GetPublicEvent)
	v1.GET("/sessions/:sessionId", eventsH.GetPublicSession)
	v1.GET("/sessions/:sessionId/seats", catalogH.SeatMap)
	v1.GET("/sessions/:sessionId/seats/stream", mw.RateLimitIP(limiter, d.Log, "sse_connect", limits.StreamConnect), stream.Serve)
	// Restaurants (approved content only) and search.
	v1.GET("/cuisines", restH.Cuisines)
	v1.GET("/cities/:slug/restaurants", restH.CityRestaurants)
	v1.GET("/restaurants/:slug", restH.GetPublic)
	v1.GET("/restaurants/:slug/slots", restH.PublicSlots)
	v1.GET("/search", mw.RateLimitIP(limiter, d.Log, "search", limits.Search), searchH.Search)
	// Travel (behind FEATURE_BUS and FEATURE_FLIGHTS).
	v1.GET("/features", busH.Features)
	v1.GET("/bus/cities", busH.Cities)
	v1.GET("/bus/search", mw.RateLimitIP(limiter, d.Log, "search", limits.Search), busH.Search)
	v1.GET("/bus/trips/:tripId", busH.Trip)
	v1.GET("/flights/airports", mw.RateLimitIP(limiter, d.Log, "search", limits.Search), flightH.Airports)
	v1.GET("/flights/search", mw.RateLimitIP(limiter, d.Log, "search", limits.Search), flightH.Search)
	v1.GET("/flights/offers/:offerId", mw.RateLimitIP(limiter, d.Log, "search", limits.Search), flightH.Offer)

	// ---- Razorpay webhooks (signature-verified, no auth)
	v1.POST("/webhooks/razorpay", webhook.Handle)

	// ---- authenticated user
	authed := v1.Group("", mw.RequireAuth(tokens))
	idem := mw.Idempotency(q, d.Log)

	authed.GET("/me", usersH.Me)
	authed.PATCH("/me", usersH.UpdateMe)
	authed.POST("/me/devices", usersH.RegisterDevice)
	authed.DELETE("/me/devices", usersH.UnregisterDevice)

	// ---- booking
	authed.POST("/shows/:showId/holds", mw.RateLimitUser(limiter, d.Log, "hold", limits.Hold), idem, bookingH.Hold)
	authed.POST("/sessions/:sessionId/holds", mw.RateLimitUser(limiter, d.Log, "hold", limits.Hold), idem, bookingH.HoldSession)
	authed.POST("/restaurant-slots/:slotId/reservations", mw.RateLimitUser(limiter, d.Log, "hold", limits.Hold), idem, restH.Reserve)
	authed.POST("/bus/holds", mw.RateLimitUser(limiter, d.Log, "hold", limits.Hold), idem, busH.Hold)
	authed.POST("/flights/holds", mw.RateLimitUser(limiter, d.Log, "hold", limits.Hold), idem, flightH.Hold)
	authed.GET("/bookings", bookingH.List)
	authed.GET("/bookings/:bookingId", bookingH.Get)
	authed.POST("/bookings/:bookingId/release", bookingH.Release)
	authed.POST("/bookings/:bookingId/verify", bookingH.Verify)
	authed.POST("/bookings/:bookingId/cancel", idem, bookingH.Cancel)
	authed.POST("/bookings/:bookingId/fare-change/decline", flightH.DeclineFare)

	// ---- partner
	authed.POST("/partners", idem, partnersH.Create)
	authed.GET("/partner/memberships", partnersH.Memberships)
	p := authed.Group("/partner/:partnerId")
	anyRole := mw.RequirePartner(q, mw.AllPartnerRoles...)
	mgr := mw.RequirePartner(q, mw.RolePartnerOwner, mw.RolePartnerManager)
	owner := mw.RequirePartner(q, mw.RolePartnerOwner)
	p.GET("", anyRole, partnersH.Get)
	p.GET("/venues", anyRole, invH.ListVenues) // gate staff pick their gate venue
	p.POST("/venues", mgr, invH.CreateVenue)
	p.POST("/venues/:venueId/screens", mgr, invH.CreateScreen)
	p.GET("/screens", mgr, invH.ListScreens)
	p.GET("/screens/:screenId", mgr, invH.GetScreen)
	p.PUT("/screens/:screenId/categories", mgr, invH.PutCategories)
	p.GET("/shows", mgr, invH.ListShows)
	p.POST("/shows", mgr, invH.CreateShow)
	p.POST("/shows/:showId/cancel", mgr, idem, invH.CancelShow)
	p.GET("/shows/:showId/bookings", mgr, invH.ShowBookings)
	p.POST("/checkin", anyRole, invH.CheckIn)
	p.GET("/checkin/stats", anyRole, invH.CheckinStats)
	p.GET("/settlements", mgr, invH.Settlements)
	// KYC and bank details: owners only. A bank change puts payouts on hold.
	p.GET("/kyc", owner, kycH.Get)
	p.PUT("/kyc", owner, kycH.Put)
	p.POST("/bank-accounts", owner, kycH.AddBankAccount)
	p.PUT("/bank-accounts/:accountId", owner, kycH.UpdateBankAccount)
	p.POST("/bank-accounts/:accountId/primary", owner, kycH.SetPrimary)
	// Events
	p.GET("/events", mgr, eventsH.ListEvents)
	p.POST("/events", mgr, eventsH.CreateEvent)
	p.GET("/events/:eventId", mgr, eventsH.GetEvent)
	p.PUT("/events/:eventId", mgr, eventsH.UpdateEvent)
	p.POST("/events/:eventId/submit", mgr, eventsH.SubmitEvent)
	p.POST("/events/:eventId/sessions", mgr, eventsH.CreateSession)
	p.GET("/sessions/:sessionId", mgr, eventsH.GetSession)
	p.POST("/sessions/:sessionId/cancel", mgr, idem, eventsH.CancelSession)
	p.POST("/sessions/:sessionId/ticket-types", mgr, eventsH.CreateTicketType)
	p.GET("/sessions/:sessionId/attendees.csv", mgr, eventsH.AttendeesCSV)
	p.PUT("/ticket-types/:ticketTypeId", mgr, eventsH.UpdateTicketType)
	// Restaurants. The day's reservations and Arrived / Seated / No-show are
	// open to every partner role (gate staff work the door).
	p.GET("/restaurants", anyRole, restH.List) // gate staff open the day's reservations from here
	p.POST("/restaurants", mgr, restH.Create)
	p.GET("/restaurants/:restaurantId", mgr, restH.Get)
	p.PUT("/restaurants/:restaurantId", mgr, restH.Update)
	p.POST("/restaurants/:restaurantId/submit", mgr, restH.Submit)
	p.PUT("/restaurants/:restaurantId/slot-rules", mgr, restH.PutRules)
	p.PUT("/restaurants/:restaurantId/overrides/:date", mgr, restH.PutOverride)
	p.DELETE("/restaurants/:restaurantId/overrides/:date", mgr, restH.DeleteOverride)
	p.GET("/restaurants/:restaurantId/slots", mgr, restH.Slots)
	p.PUT("/restaurant-slots/:slotId", mgr, restH.UpdateSlot)
	p.POST("/restaurant-slots/:slotId/cancel", mgr, idem, restH.CancelSlot)
	p.GET("/restaurants/:restaurantId/reservations", anyRole, restH.Reservations)
	p.POST("/restaurants/:restaurantId/reservations/seen", anyRole, restH.MarkSeen)
	p.POST("/reservations/:bookingId/status", anyRole, restH.SetStatus)

	// ---- admin
	adm := authed.Group("/admin", mw.RequireRole(auth.RoleAdmin))
	adm.GET("/partners", partnersH.AdminList)
	adm.POST("/partners/:id/status", invH.AdminSetPartnerStatus)
	adm.PUT("/partners/:id/payout", invH.AdminSetPayoutAccount)
	adm.PUT("/partners/:id/terms", invH.AdminSetPartnerTerms)
	adm.GET("/movies", catalogH.AdminListMovies)
	adm.POST("/movies", catalogH.AdminCreateMovie)
	adm.POST("/movies/:movieId/status", catalogH.AdminSetMovieStatus)
	adm.GET("/bookings", invH.AdminFindBooking)
	adm.GET("/settlements", invH.AdminSettlements)
	adm.GET("/partners/:id/kyc", kycH.AdminGet)
	adm.POST("/partners/:id/kyc", kycH.AdminReview)
	adm.POST("/partners/:id/bank/verify", kycH.AdminVerifyBank)
	adm.GET("/events/review-queue", eventsH.AdminReviewQueue)
	adm.GET("/events", eventsH.AdminListEvents)
	adm.GET("/events/:eventId", eventsH.AdminGetEvent)
	adm.POST("/events/:eventId/review", eventsH.AdminReviewEvent)
	adm.PUT("/events/:eventId/featured", eventsH.AdminSetFeatured)
	adm.POST("/revisions/:revisionId/review", eventsH.AdminReviewRevision)
	adm.GET("/event-categories", eventsH.AdminCategories)
	adm.PUT("/event-categories/:slug", eventsH.AdminPutCategory)
	adm.POST("/gst-rates", eventsH.AdminAddGSTRate)
	adm.PUT("/gst-rates/:rateBps", eventsH.AdminSetGSTRateActive)
	adm.GET("/banners", eventsH.AdminBanners)
	adm.POST("/banners", eventsH.AdminCreateBanner)
	adm.PUT("/banners/:bannerId", eventsH.AdminUpdateBanner)
	adm.DELETE("/banners/:bannerId", eventsH.AdminDeleteBanner)
	adm.GET("/restaurants/review-queue", restH.AdminReviewQueue)
	adm.GET("/restaurants", restH.AdminList)
	adm.GET("/restaurants/:restaurantId", restH.AdminGet)
	adm.POST("/restaurants/:restaurantId/review", restH.AdminReview)
	adm.POST("/restaurants/:restaurantId/suspend", restH.AdminSuspend)
	adm.POST("/restaurant-revisions/:revisionId/review", restH.AdminReviewRevision)
	adm.GET("/cuisines", restH.AdminCuisines)
	adm.PUT("/cuisines/:slug", restH.AdminPutCuisine)
	adm.GET("/alerts", busH.AdminAlerts)
	adm.GET("/alerts/count", busH.AdminAlertCount)
	adm.POST("/alerts/:alertId/resolve", busH.AdminResolveAlert)
	adm.GET("/travel/orders", busH.AdminOrders)
	adm.GET("/travel/orders/:orderId", busH.AdminOrder)
	adm.POST("/travel/orders/:orderId/resolve", busH.AdminResolve)
	adm.POST("/travel/orders/:orderId/recheck", busH.AdminRecheck)
	adm.GET("/travel/wallet", busH.AdminWallet)
	adm.POST("/travel/wallet/topups", busH.AdminTopUp)
	adm.GET("/travel/fees", busH.AdminFees)
	adm.PUT("/travel/fees/:vertical", busH.AdminPutFee)
	adm.POST("/travel/reconcile", busH.AdminReconcile)
	adm.GET("/travel/reconciliation", busH.AdminReconRuns)
	adm.GET("/travel/calls", busH.AdminCalls)

	// ---- dev-only webhook simulator (config refuses DEV_WEBHOOK_SIM outside dev)
	if fake, ok := gw.(*razorpay.Fake); ok && d.Cfg.DevWebhookSim && (d.Cfg.IsDev() || d.Cfg.AppEnv == "test") {
		sim := booking.NewSimulator(bookSvc, fake, d.Cfg.WebhookSecret())
		sim.Engine = r
		authed.POST("/dev/razorpay/simulate", sim.Handle)
		d.Log.Warn("DEV webhook simulator enabled: POST /api/v1/dev/razorpay/simulate")
	}
	// ---- dev-only supplier faults (config refuses DEV_FAULT_INJECTION outside dev)
	if d.Cfg.DevFaultInjection && (d.Cfg.IsDev() || d.Cfg.AppEnv == "test") {
		authed.POST("/dev/bus/faults", busH.DevFaults) // mock suppliers only
		authed.POST("/dev/flights/faults", flightH.DevFaults)
		d.Log.Warn("DEV fault injection enabled: POST /api/v1/dev/bus/faults and /api/v1/dev/flights/faults")
	}

	return r, nil
}

// BookingConfig maps app config to the booking service's settings (shared with the worker).
func BookingConfig(c config.Config) booking.Config {
	return booking.Config{
		HoldTTL: cmp.Or(c.HoldTTL, 10*time.Minute), CancelCutoff: cmp.Or(c.CancelCutoff, 2*time.Hour),
		MaxSeatsPerBooking: cmp.Or(c.MaxSeatsPerBooking, 10), RouteEnabled: c.RazorpayRouteEnabled,
		KeySecret: c.KeySecret(), TDSBase: pricing.TDSBase(c.TDSBase), Signer: QRSigner(c),
	}
}

// BusConfig builds the bus vertical (shared with the worker): nil when
// FEATURE_BUS is off. p overrides the supplier built from config.
func BusConfig(c config.Config, rdb *redis.Client, p bus.Provider) (*booking.BusConfig, error) {
	if !c.BusEnabled() {
		return nil, nil
	}
	if p == nil {
		var err error
		if p, err = travel.BusFromConfig(c, rdb); err != nil {
			return nil, err
		}
	}
	box, err := travel.NewBox(c.TravelKey())
	if err != nil {
		return nil, err
	}
	lia, err := config.ParseGSTLiability(c.BusGSTLiability)
	if err != nil {
		return nil, err
	}
	return &booking.BusConfig{Provider: p, Box: box, GSTRateBps: c.BusGSTRateBps, GSTLiability: lia, WalletMin: c.WalletMinBalancePaise}, nil
}

// FlightConfig builds the flight vertical (shared with the worker): nil when
// FEATURE_FLIGHTS is off. p overrides the supplier built from config.
func FlightConfig(c config.Config, rdb *redis.Client, p flight.Provider) (*booking.FlightConfig, error) {
	if !c.FlightsEnabled() {
		return nil, nil
	}
	if p == nil {
		var err error
		if p, err = travel.FlightFromConfig(c, rdb); err != nil {
			return nil, err
		}
	}
	box, err := travel.NewBox(c.TravelKey())
	if err != nil {
		return nil, err
	}
	return &booking.FlightConfig{Provider: p, Box: box, WalletMin: c.WalletMinBalancePaise}, nil
}

// QRSigner builds the ticket QR signer from config (the seed is always 32 bytes).
func QRSigner(c config.Config) *tickets.Signer {
	s, err := tickets.NewSigner(c.QRSeed())
	if err != nil {
		panic(err)
	}
	return s
}

func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}
