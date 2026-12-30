// Command worker runs background jobs and periodic maintenance.
// On Railway it is a second service built from the same image.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/jobs"
	"github.com/Anjali-534/bookmyseat/services/api/internal/messaging"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
	"github.com/Anjali-534/bookmyseat/services/api/internal/payments/razorpay"
	"github.com/Anjali-534/bookmyseat/services/api/internal/platform/logx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/platform/store"
	"github.com/Anjali-534/bookmyseat/services/api/internal/restaurants"
	"github.com/Anjali-534/bookmyseat/services/api/internal/seatevents"
	"github.com/Anjali-534/bookmyseat/services/api/internal/server"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
	log := logx.New(cfg.AppEnv, cfg.LogLevel).With("component", "worker")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := store.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("postgres", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	rdb, err := store.OpenRedis(ctx, cfg.RedisURL)
	if err != nil {
		log.Error("redis", "err", err)
		os.Exit(1)
	}
	defer rdb.Close()
	q := db.New(pool)

	gw := razorpay.FromConfig(cfg.PaymentProvider, cfg.RazorpayKeyID, cfg.RazorpayKeySecret, config.FakeKeySecret)
	bcfg := server.BookingConfig(cfg)
	if bcfg.Bus, err = server.BusConfig(cfg, rdb, nil); err != nil {
		log.Error("bus", "err", err)
		os.Exit(1)
	}
	if bcfg.Flight, err = server.FlightConfig(cfg, rdb, nil); err != nil {
		log.Error("flights", "err", err)
		os.Exit(1)
	}
	svc := booking.NewService(pool, gw, seatevents.NewPublisher(rdb, log), bcfg, log)
	if bcfg.Bus != nil {
		log.Info("bus", "provider", bcfg.Bus.Provider.Name(), "gst_liability_set", bcfg.Bus.GSTLiability != nil)
	}
	if bcfg.Flight != nil {
		log.Info("flights", "provider", bcfg.Flight.Provider.Name())
	}
	log.Info("payments", "provider", gw.Name(), "route_enabled", cfg.RazorpayRouteEnabled)

	var push notify.PushSender = notify.NewExpo(cfg.ExpoAccessToken)
	if cfg.PushProvider == "log" {
		push = notify.LogPush{Log: log}
	}
	senders, err := messaging.FromConfig(cfg, log)
	if err != nil {
		log.Error("messaging", "err", err)
		os.Exit(1)
	}
	dispatcher := notify.NewDispatcher(pool, push, senders.SMS, senders.Email, log)
	dispatcher.StillRelevant = svc.ReminderStillRelevant
	log.Info("notifications", "push", cfg.PushProvider, "sms", cfg.SMSProvider, "email", cfg.EmailProvider)

	r := jobs.NewRunner(pool, log)
	r.Every("send_notifications", 5*time.Second, dispatcher.Run)
	r.Every("expire_holds", 30*time.Second, func(ctx context.Context) error {
		n, err := svc.ExpireHolds(ctx)
		if n > 0 {
			log.Info("holds expired", "count", n)
		}
		return err
	})
	r.Every("complete_shows", time.Minute, svc.CompleteShows)
	// Restaurant slots 14 days ahead; idempotent, safe to overlap with the
	// per-restaurant jobs queued on every rule/override/hours change.
	mat := restaurants.NewMaterialiser(pool, log)
	r.Every("materialise_slots", 15*time.Minute, mat.All)
	r.Every("cleanup_idempotency_keys", time.Hour, func(ctx context.Context) error {
		n, err := q.DeleteExpiredIdempotencyKeys(ctx)
		if n > 0 {
			log.Info("idempotency keys purged", "count", n)
		}
		return err
	})
	r.Every("cleanup_refresh_tokens", time.Hour, func(ctx context.Context) error {
		n, err := q.DeleteExpiredRefreshTokens(ctx)
		if n > 0 {
			log.Info("refresh tokens purged", "count", n)
		}
		return err
	})
	r.Handle(booking.JobRefund, svc.RefundJob)
	r.Handle(booking.JobShowCancelled, svc.ShowCancelledJob)
	r.Handle(booking.JobRouteTransfer, svc.RouteTransferJob)
	r.Handle(booking.JobSettleShow, svc.SettleShowJob)
	r.Handle(booking.JobRouteRelease, svc.RouteReleaseJob)
	r.Handle(restaurants.JobMaterialise, mat.Job)
	r.Every("alert_reminders", time.Minute, svc.RemindOpenAlerts)
	if bcfg.Bus != nil || bcfg.Flight != nil {
		r.Every("wallet_check", 5*time.Minute, svc.CheckWallet)
		r.Every("travel_reconcile", time.Hour, func(ctx context.Context) error {
			_, err := svc.ReconcileTravel(ctx)
			return err
		})
	}
	if bcfg.Flight != nil {
		r.Handle(booking.JobFlightTicket, svc.FlightTicketJob)
		r.Handle(booking.JobFlightStatus, svc.FlightStatusJob)
	}
	// Money owed to customers is followed up even with flights switched off.
	r.Handle(booking.JobFlightFareLapse, svc.FlightFareLapseJob)
	r.Every("flight_refund_deadlines", time.Hour, svc.CheckFlightRefunds)
	if bcfg.Bus != nil {
		r.Handle(booking.JobBusConfirm, svc.BusConfirmJob)
		r.Handle(booking.JobBusStatus, svc.BusStatusJob)
	}
	// Runs even with travel off: orders made while it was on still get purged.
	r.Every("purge_travel_pii", 24*time.Hour, func(ctx context.Context) error {
		n, err := svc.PurgeTravelPII(ctx)
		if n > 0 {
			log.Info("travel passenger data purged", "orders", n)
		}
		return err
	})

	log.Info("worker started")
	r.Run(ctx)
	log.Info("worker stopped")
}
