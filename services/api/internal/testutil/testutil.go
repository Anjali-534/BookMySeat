// Package testutil provides real Postgres + Redis for integration tests.
//
// Database lifecycle (fast, and still isolated):
//   - The migrations run into a template database, bookmyseat_test_template,
//     at most once: it is rebuilt only when the migration files change (their
//     SHA-256 is stored as the database comment). An advisory lock serialises
//     this across test packages running in parallel.
//   - Each test package (one test binary) gets its own database cloned from
//     the template (CREATE DATABASE ... TEMPLATE), so packages never see each
//     other's data and can run in parallel.
//   - Each test truncates every table (TRUNCATE ... RESTART IDENTITY CASCADE)
//     before it starts. Tests in a package take turns on the database: DB()
//     holds a package lock until the test ends, so a test marked t.Parallel
//     waits instead of seeing another test's rows.
//
// Per test this costs one TRUNCATE instead of CREATE SCHEMA + all migrations +
// DROP SCHEMA (about 1 s instead of 7-8 s on a busy laptop).
//
// Call Close from TestMain after m.Run (it drops the package database), and
// Leaks to fail the package on leaked connections, transactions or SSE slots.
// Tests are skipped (with a message) when TEST_DATABASE_URL / TEST_REDIS_URL
// aren't set.
package testutil

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/Anjali-534/bookmyseat/services/api/internal/platform/store"
	"github.com/Anjali-534/bookmyseat/services/api/migrations"
)

const (
	templateDB = "bookmyseat_test_template"
	pkgPrefix  = "bookmyseat_test_p_" // + unix time + random, one per test binary
	lockKey    = 7_261_534_001        // pg_advisory_lock key for template setup
)

var pkg struct {
	once  sync.Once
	err   error
	base  string // TEST_DATABASE_URL
	admin *pgxpool.Pool
	name  string // this package's database
	pool  *pgxpool.Pool
	trunc string // TRUNCATE statement for every table but schema_migrations

	mu      sync.Mutex // held by the test that owns the database
	ownerMu sync.Mutex
	owner   testing.TB
}

// DB returns the package database, emptied for this test. The returned pool
// is shared by the package's tests; don't close it.
func DB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set: start docker compose and see README 'Running tests'")
	}
	start := time.Now()
	pkg.once.Do(func() { pkg.err = setup(base) })
	if pkg.err != nil {
		t.Fatalf("testutil: %v", pkg.err)
	}
	pkg.ownerMu.Lock()
	mine := pkg.owner == t
	pkg.ownerMu.Unlock()
	if mine { // second call within the same test
		return pkg.pool
	}

	pkg.mu.Lock()
	pkg.ownerMu.Lock()
	pkg.owner = t
	pkg.ownerMu.Unlock()
	release := func() {
		pkg.ownerMu.Lock()
		pkg.owner = nil
		pkg.ownerMu.Unlock()
		pkg.mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// lock_timeout: a transaction leaked by an earlier test makes this fail
	// with a clear error instead of hanging the package.
	if _, err := pkg.pool.Exec(ctx, "BEGIN; SET LOCAL lock_timeout = '10s'; "+pkg.trunc+"; COMMIT"); err != nil {
		release()
		t.Fatalf("testutil: reset database: %v", err)
	}
	t.Logf("testutil: database ready in %s", time.Since(start).Round(time.Millisecond))

	t.Cleanup(func() {
		defer release()
		// Every connection must be back in the pool by now. Allow a moment for
		// a handler that is still finishing, then fail this test loudly and give
		// the next test a fresh pool (the leaked connection is abandoned).
		deadline := time.Now().Add(2 * time.Second)
		for pkg.pool.Stat().AcquiredConns() > 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if n := pkg.pool.Stat().AcquiredConns(); n > 0 {
			t.Errorf("testutil: %d database connection(s) still checked out at test end (unclosed rows or transaction)", n)
			old := pkg.pool
			go old.Close() // blocks until the leaked connection is released
			p, err := store.OpenPostgres(context.Background(), dsnFor(pkg.base, pkg.name))
			if err != nil {
				t.Errorf("testutil: reopen pool: %v", err)
				return
			}
			pkg.pool = p
		}
	})
	return pkg.pool
}

// setup builds or reuses the template and clones this package's database.
func setup(base string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	start := time.Now()
	pkg.base = base
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		return err
	}
	pkg.admin = admin
	conn, err := admin.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockKey); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", lockKey) }()

	dropStale(ctx, conn)

	built := false
	want, err := migrationsHash()
	if err != nil {
		return err
	}
	var got *string
	err = conn.QueryRow(ctx, "SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = $1", templateDB).Scan(&got)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	if got == nil || *got != want {
		if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+templateDB+" WITH (FORCE)"); err != nil {
			return err
		}
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+templateDB); err != nil {
			return err
		}
		if err := store.MigrateUp(dsnFor(base, templateDB)); err != nil {
			return fmt.Errorf("migrate template: %w", err)
		}
		if _, err := conn.Exec(ctx, "COMMENT ON DATABASE "+templateDB+" IS '"+want+"'"); err != nil {
			return err
		}
		built = true
	}

	pkg.name = fmt.Sprintf("%s%d_%s", pkgPrefix, time.Now().Unix(), randHex(4))
	// The migrator's connection may still be closing; Postgres refuses to
	// copy a template someone is connected to, so retry briefly.
	for attempt := 0; ; attempt++ {
		_, err = conn.Exec(ctx, "CREATE DATABASE "+pkg.name+" TEMPLATE "+templateDB)
		if err == nil || attempt == 10 || !strings.Contains(err.Error(), "being accessed by other users") {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("clone template: %w", err)
	}
	pool, err := store.OpenPostgres(ctx, dsnFor(base, pkg.name))
	if err != nil {
		return err
	}
	pkg.pool = pool
	var tables string
	if err := pool.QueryRow(ctx, `SELECT string_agg(quote_ident(tablename), ', ' ORDER BY tablename)
		FROM pg_tables WHERE schemaname = 'public' AND tablename <> ALL($1)`, append([]string{"schema_migrations"}, referenceTables...)).Scan(&tables); err != nil {
		return err
	}
	pkg.trunc = "TRUNCATE " + tables + " RESTART IDENTITY CASCADE; " + resetReference
	fmt.Fprintf(os.Stderr, "testutil: package database %s ready in %s (template %s)\n",
		pkg.name, time.Since(start).Round(time.Millisecond), map[bool]string{true: "rebuilt: migrations changed", false: "reused"}[built])
	return nil
}

// Reference tables seeded by migrations: kept out of the TRUNCATE (nothing
// references them from the per-test tables' side, so CASCADE leaves them)
// and reset to the migration's rows instead, so a test that edits them
// can't affect the next one.
var referenceTables = []string{"gst_rates", "event_categories", "cuisines"}

const resetReference = `DELETE FROM event_categories WHERE slug NOT IN ('concert', 'comedy', 'theatre', 'workshop', 'sports');
INSERT INTO gst_rates (rate_bps, label, active) VALUES (0, 'Exempt (0%)', true), (1800, '18%', true), (4000, '40%', true)
	ON CONFLICT (rate_bps) DO UPDATE SET label = EXCLUDED.label, active = true;
INSERT INTO event_categories (slug, name, default_gst_rate_bps, sort, active) VALUES
	('concert', 'Concerts', 1800, 0, true), ('comedy', 'Comedy', 1800, 1, true), ('theatre', 'Theatre', 1800, 2, true),
	('workshop', 'Workshops', 1800, 3, true), ('sports', 'Sports', 1800, 4, true)
	ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, default_gst_rate_bps = EXCLUDED.default_gst_rate_bps,
	sort = EXCLUDED.sort, active = true;
DELETE FROM gst_rates WHERE rate_bps NOT IN (0, 1800, 4000);
DELETE FROM cuisines WHERE slug NOT IN ('north-indian', 'south-indian', 'mughlai', 'chinese', 'pan-asian', 'italian', 'continental', 'cafe', 'street-food', 'biryani', 'desserts', 'bakery', 'healthy', 'mexican', 'japanese', 'thai');
INSERT INTO cuisines (slug, name, sort, active) VALUES
	('north-indian', 'North Indian', 0, true), ('south-indian', 'South Indian', 1, true), ('mughlai', 'Mughlai', 2, true),
	('chinese', 'Chinese', 3, true), ('pan-asian', 'Pan-Asian', 4, true), ('italian', 'Italian', 5, true),
	('continental', 'Continental', 6, true), ('cafe', 'Cafe', 7, true), ('street-food', 'Street Food', 8, true),
	('biryani', 'Biryani', 9, true), ('desserts', 'Desserts', 10, true), ('bakery', 'Bakery', 11, true),
	('healthy', 'Healthy', 12, true), ('mexican', 'Mexican', 13, true), ('japanese', 'Japanese', 14, true), ('thai', 'Thai', 15, true)
	ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, sort = EXCLUDED.sort, active = true;
-- travel_fee_settings references users, so the TRUNCATE empties it: seed it again.
INSERT INTO travel_fee_settings (vertical, fee_mode, amount_paise) VALUES ('bus', 'per_booking', 4900), ('flight', 'per_pax', 19900)
	ON CONFLICT (vertical) DO UPDATE SET fee_mode = EXCLUDED.fee_mode, amount_paise = EXCLUDED.amount_paise, updated_by = NULL`

// dropStale removes package databases left behind by crashed or killed test
// runs (older than 2 hours, so a run in progress is never touched).
func dropStale(ctx context.Context, conn *pgxpool.Conn) {
	rows, err := conn.Query(ctx, "SELECT datname FROM pg_database WHERE starts_with(datname, $1)", pkgPrefix)
	if err != nil {
		return
	}
	names, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, n := range names {
		ts, _, _ := strings.Cut(strings.TrimPrefix(n, pkgPrefix), "_")
		if sec, err := strconv.ParseInt(ts, 10, 64); err == nil && time.Since(time.Unix(sec, 0)) > 2*time.Hour {
			_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)")
		}
	}
}

// migrationsHash identifies the migration set the template was built from.
func migrationsHash() (string, error) {
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		b, err := fs.ReadFile(migrations.FS, n)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(b))
		h.Write(b)
	}
	return "migrations:" + hex.EncodeToString(h.Sum(nil)), nil
}

func dsnFor(base, dbName string) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	u.Path = "/" + dbName
	return u.String()
}

// Leaks reports resources still in use after all tests ran: checked-out
// database connections, open transactions on the package database, and
// seat-stream (SSE) per-IP slots never released in Redis. Call it from
// TestMain after m.Run and before Close.
func Leaks() []string {
	var out []string
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if pkg.pool != nil {
		if n := pkg.pool.Stat().AcquiredConns(); n > 0 {
			out = append(out, fmt.Sprintf("%d database connection(s) still checked out", n))
		}
		var open int
		if err := pkg.admin.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = $1 AND state LIKE 'idle in transaction%'`, pkg.name).Scan(&open); err == nil && open > 0 {
			out = append(out, fmt.Sprintf("%d transaction(s) left open on %s", open, pkg.name))
		}
	}
	if u := os.Getenv("TEST_REDIS_URL"); u != "" {
		if rdb, err := store.OpenRedis(ctx, u); err == nil {
			// Slots are released when a stream's handler returns; give the last
			// ones a moment.
			var keys []string
			for deadline := time.Now().Add(3 * time.Second); ; {
				keys, _ = rdb.Keys(ctx, "sse:ip:*").Result()
				if len(keys) == 0 || time.Now().After(deadline) {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if len(keys) > 0 {
				out = append(out, fmt.Sprintf("SSE per-IP slot(s) never released: %v", keys))
			}
			_ = rdb.Close()
		}
	}
	return out
}

// Close drops this package's database. Call it from TestMain after m.Run.
func Close() {
	if pkg.pool != nil {
		pkg.pool.Close()
	}
	if pkg.admin != nil && pkg.name != "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = pkg.admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pkg.name+" WITH (FORCE)")
	}
	if pkg.admin != nil {
		pkg.admin.Close()
	}
}

func Redis(t testing.TB) *redis.Client {
	t.Helper()
	u := os.Getenv("TEST_REDIS_URL")
	if u == "" {
		t.Skip("TEST_REDIS_URL not set: start docker compose and see README 'Running tests'")
	}
	rdb, err := store.OpenRedis(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

// RandomPhone returns a unique valid Indian mobile number in E.164.
func RandomPhone() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	n := uint64(b[0])<<32 | uint64(b[1])<<24 | uint64(b[2])<<16 | uint64(b[3])<<8 | uint64(b[4])
	return fmt.Sprintf("+919%09d", n%1_000_000_000)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
