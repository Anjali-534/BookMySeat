# BookMySeat

Booking platform monorepo: movies, events and restaurant tables, plus search (Phase 2); intercity buses through a
supplier API (Phase 3A, behind `FEATURE_BUS`) and domestic flights (Phase 3B, behind `FEATURE_FLIGHTS`).
Brand name is a working name, changed in one place: [`packages/brand/brand.json`](packages/brand/brand.json).

| Path | What | Port (dev) |
|---|---|---|
| `services/api` | Go 1.26 / Gin API + worker (Postgres via pgx + sqlc, Redis) | 8090 |
| `apps/web` | Customer website (Next.js 16, App Router, Tailwind 4) | 3000 |
| `apps/partner` | Partner panel (theatres, organisers, restaurants) | 3001 |
| `apps/admin` | Admin panel (internal team) | 3002 |
| `apps/user-app` | Customer app (Expo SDK 58, Expo Router) | Metro 8081 |
| `packages/types` | TS types generated from `services/api/api/openapi.yaml` + typed client | |
| `packages/web-core` | Shared auth (httpOnly-cookie proxy), Next `proxy.ts`, login UI | |
| `packages/brand` | Brand strings for every app and the API | |

Local Postgres is on **5434** and Redis on **6380**, so they don't clash with other projects.

---

## Prerequisites

- Docker Desktop (running)
- Go 1.26+
- Node 24 + npm 11
- For phone testing: the **Expo Go** app and **cloudflared** (`winget install --id Cloudflare.cloudflared`)

All commands below are PowerShell, run from `C:\dev\bookmyseat` unless noted.

## 1. First-time setup

```powershell
# JS dependencies for every app (npm workspaces)
npm install

# API env file: copy it, then replace the three change-me secrets
Copy-Item services\api\.env.example services\api\.env
# generate a secret (run once per secret):
[Convert]::ToBase64String((1..48 | ForEach-Object { Get-Random -Maximum 256 }))

# Web app env files: copy them, then paste the SAME BFF_SHARED_SECRET as the API into each
Copy-Item apps\web\.env.example apps\web\.env.local
Copy-Item apps\partner\.env.example apps\partner\.env.local
Copy-Item apps\admin\.env.example apps\admin\.env.local

# Mobile app env file (fill in the tunnel URL in step 5)
Copy-Item apps\user-app\.env.example apps\user-app\.env
```

> **Encoding gotcha:** if you write `.env` files from PowerShell 5.1, don't use
> `Set-Content -Encoding utf8`, which adds a BOM that makes the API ignore the file.
> Use VS Code, or `[IO.File]::WriteAllText(path, text, (New-Object System.Text.UTF8Encoding $false))`.

Set `SEED_ADMIN_PHONE` and `SEED_PARTNER_PHONE` in `services/api/.env` to two of
your own numbers. In dev no SMS is sent and the OTP is printed in the API console,
so any 10-digit number starting with 6-9 works.

## 2. Start Docker, migrate, seed, run the API

```powershell
docker compose up -d --wait            # Postgres + Redis
cd services\api
go run ./cmd/migrate up                # apply migrations (embedded, no CLI needed)
go run ./cmd/seed                      # cities, admin, demo partner (KYC approved), demo movies, shows, events and restaurants (safe to re-run)
go run ./cmd/api                       # API on http://localhost:8090
```

In a second terminal: `cd services\api; go run ./cmd/worker`. **Run it whenever you test bookings**: it expires seat
holds (every 30 s), sends refunds to Razorpay, fans out show cancellations, settles finished shows, handles Route payouts and
builds restaurant table slots 14 days ahead (every 15 min, and straight after a partner changes rules or overrides).

The demo seed uses **invented movie and event titles only** and no poster images; the apps draw a placeholder poster
(gradient + title). Re-run the seed on another day to top up the next 3 days of shows. It also creates a demo event venue in
Noida ("Demo Arena: Sector 38", capacity 800, with a seat layout that has its own Gold/Silver/Balcony categories) and three
published events: two general-admission (comedy, concert) and one seated (theatre), and two published restaurants in Noida
with invented names: **Banyan Courtyard Kitchen** (free reservations, lunch and dinner, a weekday-dinner offer) and
**Tidewater Grill** (₹300 deposit per guest, dinner only, a Friday/Saturday offer). Restaurants have no photos, so the apps
draw a placeholder. The demo partner's KYC uses an invented PAN and account number and is pre-approved.

**Binaries in `services/api/bin/`.** `scripts\build-api.ps1` builds `api`, `worker`, `migrate` and `seed` into
`services\api\bin\` (git-ignored; `.exe` on Windows). Pass names to build only some: `scripts\build-api.ps1 worker`
(a running `.exe` can't be overwritten, so stop it first). Set `$env:GOOS = "linux"` to cross-compile.

Shortcut: `powershell -ExecutionPolicy Bypass -File scripts\dev-api.ps1` does docker + build + migrate + seed + api, and
`scripts\dev-worker.ps1` builds and runs the worker. Both run the binaries from `bin\`.

Other migrate commands: `go run ./cmd/migrate down 1`, `version`, `force <n>`.

Check it: open http://localhost:8090/readyz, which should return `{"status":"ready"}`.

## 3. Run the web apps

One terminal each:

```powershell
npm run dev:web        # http://localhost:3000
npm run dev:partner    # http://localhost:3001
npm run dev:admin      # http://localhost:3002
```

Production build check: `npm run build:web` (and `build:partner`, `build:admin`).

## 4. Run the tests

```powershell
powershell -ExecutionPolicy Bypass -File scripts\test-api.ps1
```

Or by hand:

```powershell
cd services\api
$env:TEST_DATABASE_URL = "postgres://bookmyseat:bookmyseat_dev_only@localhost:5434/bookmyseat_test?sslmode=disable"
$env:TEST_REDIS_URL = "redis://localhost:6380/15"
go test ./... -count=1
```

The migrations run once into a template database, `bookmyseat_test_template`, which is rebuilt only when a
migration file changes. Each test package gets its own copy of it, and each test starts by truncating every table,
so tests stay isolated (≈1 s per test instead of re-migrating). The copies are dropped when the package finishes.
`TestMain` fails the package if a test leaked a goroutine, a DB connection, an open transaction or a seat-stream
slot. Without those two variables the DB tests are **skipped**, not passed, and `go test` prints why.

`scripts\test-api.ps1` runs `go vet` and then `go test -p 2 -timeout 30m`, so at most two packages run at once (the
full run takes several minutes; see TESTING.md). To see the API's logs while debugging a test, set `$env:TEST_LOG = "1"`
(they go to stderr; by default they are discarded).

Type checks: `npm run typecheck` (all JS workspaces).

## 5. Run the mobile app on your phone (Expo Go)

Your phone can't reach `localhost`, so expose the API with a free cloudflared quick tunnel (no account needed):

```powershell
cloudflared tunnel --url http://localhost:8090
# prints https://<random-words>.trycloudflare.com
```

Put that URL in `apps/user-app/.env` as `EXPO_PUBLIC_API_URL`, then:

```powershell
npm run dev:app          # or: cd apps\user-app; npx expo start
```

Scan the QR code with Expo Go (Android) or the Camera app (iOS).
The quick-tunnel URL changes every time you restart cloudflared; update `.env` and restart Expo when it does.

> **Windows path casing:** start Expo from `C:\dev\bookmyseat` (capital C, as a normal terminal does). From a
> lowercase `c:\dev\...` path (e.g. some VS Code terminals), Metro can't resolve the `@bookmyseat/*` workspace
> packages ("Unable to resolve @bookmyseat/types"). Fix with `cd C:\dev\bookmyseat\apps\user-app`.

In Expo Go everything works with `PAYMENT_PROVIDER=fake`: the Pay button goes through the dev webhook simulator.
The phone polls the seat map every 5 s (Expo Go has no EventSource; the website uses the live SSE stream).

## 6. Development build (EAS): Razorpay Checkout and push on the phone

Expo Go can't load `react-native-razorpay` (a native module) and, since SDK 53, doesn't receive remote push on
Android. The app detects both and keeps working (fake payments, no push). For the real thing, build a
development client once:

```powershell
npm i -g eas-cli
eas login
cd C:\dev\bookmyseat\apps\user-app
eas init                                    # creates the EAS project, prints its id
```

Then put the project id and your API URL in `apps/user-app/eas.json` → `build.development.env`:

```json
"env": {
  "EXPO_PUBLIC_API_URL": "https://<random>.trycloudflare.com",
  "EAS_PROJECT_ID": "<id printed by eas init>"
}
```

Also set `EAS_PROJECT_ID=<same id>` in `apps/user-app/.env` (local `expo start` reads it there).
EAS uploads your git working tree, so commit first, or set `$env:EAS_NO_VCS=1` for an uncommitted tree. Then:

```powershell
cd C:\dev\bookmyseat\apps\user-app
eas build --profile development --platform android
```

Install the APK from the link EAS prints, start Metro with `npx expo start --dev-client`, and open the app.
The tunnel URL is baked into the build: if it changes, update `.env` and restart Metro (no rebuild needed for JS
changes; `EXPO_PUBLIC_API_URL` is read by Metro at bundle time).

**Push on Android** additionally needs Firebase Cloud Messaging:
1. Firebase console → new project → add an Android app with package `com.bookmyseat.app` → download
   `google-services.json` into `apps/user-app/` (the config picks it up automatically; it's not a secret).
2. Firebase → Project settings → Service accounts → **Generate new private key** (JSON).
3. `eas credentials` → Android → development → Google Service Account → **FCM V1** → upload that JSON.
4. Rebuild (`eas build --profile development --platform android`).

On iOS, `eas build --profile development --platform ios` sets up push credentials for you (needs an Apple
Developer account). Push tokens register automatically after login (`POST /api/v1/me/devices`) and are removed on
logout (`DELETE /api/v1/me/devices`).

---

## Payments: Razorpay test mode

By default the API runs with `PAYMENT_PROVIDER=fake`: no keys needed and no money moves. Orders, payments and
refunds are simulated, and `DEV_WEBHOOK_SIM=true` makes the Pay button deliver a properly **signed** webhook
through the real handler.

To use Razorpay test mode (real Checkout, test cards/UPI, real refunds API), step by step:

1. **Keys.** Razorpay Dashboard → toggle **Test Mode** (top bar) → Account & Settings → API Keys → Generate
   Test Key. Copy the Key Id (`rzp_test_…`) and Key Secret (shown once).
   In the same section open **Payment Capture** and check it's on **automatic** capture (Razorpay's default). Our
   orders don't override it; with manual capture a payment stays "authorized" and the booking never confirms.
2. **Tunnel.** In a separate terminal: `cloudflared tunnel --url http://localhost:8090`. It prints
   `https://<random-words>.trycloudflare.com`. Keep it running; the URL changes every restart.
3. **Webhook** (still in Test Mode). Dashboard → Account & Settings → Webhooks → **Add New Webhook**:
   - Webhook URL: `https://<random-words>.trycloudflare.com/api/v1/webhooks/razorpay`
   - Secret: any long random string (you'll paste it in `.env`)
   - Active events: `payment.captured`, `payment.failed`, `order.paid`, `refund.processed`, `refund.failed`
     (nothing else is needed; other events are acknowledged and ignored)
   - Save. In test mode Razorpay may ask for an OTP: its docs give the fixed test OTP `754081`.
   - When the tunnel URL changes, edit this webhook's URL.
4. **`services/api/.env`:**
   ```
   APP_ENV=dev
   PAYMENT_PROVIDER=razorpay
   RAZORPAY_KEY_ID=rzp_test_xxxxxxxxxxxxxx
   RAZORPAY_KEY_SECRET=<key secret>
   RAZORPAY_WEBHOOK_SECRET=<the webhook secret from step 3>
   DEV_WEBHOOK_SIM=false          # the simulator only works with PAYMENT_PROVIDER=fake
   RAZORPAY_ROUTE_ENABLED=false   # leave off unless Route is enabled on the account
   ```
   If the phone should reach the API through the same tunnel, also set `EXPO_PUBLIC_API_URL` in
   `apps/user-app/.env` to the tunnel URL.
5. **Restart** the API (`go run ./cmd/api`) and the worker (`go run ./cmd/worker`): the worker sends refunds.
6. **Check:** book on the website. Razorpay Checkout opens in test mode; pay with UPI id `success@razorpay`
   (or a test card from Razorpay's docs). The booking confirms from the Checkout response even if the webhook is
   slow. Dashboard → Webhooks → your webhook → the deliveries show `200`. Cancel the booking: Dashboard →
   Transactions → Refunds shows it, and the ticket page flips to "Refunded" when `refund.processed` arrives.

Bookings still confirm without webhooks (the Checkout success handler is verified server-side too), but late
payments, refunds' final status and payment failures rely on them.

Live keys (`rzp_live_`) are refused unless `APP_ENV=prod`; `fake` and the simulator are refused outside dev.

### How a booking works

1. `POST /shows/{id}/holds` takes the seats with one conditional UPDATE (two people can never hold the same seat),
   creates the booking (`pending_payment`, held `HOLD_TTL`) and a Razorpay order whose receipt is the booking code.
2. The customer pays in Checkout. The booking is confirmed by **whichever arrives first**: the Checkout handler
   (`POST /bookings/{id}/verify`, HMAC of `order_id|payment_id` with the key secret, checked against *our* order id)
   or the `payment.captured` / `order.paid` webhook (HMAC of the raw body, deduplicated by `X-Razorpay-Event-Id`).
3. If the payment lands after the hold expired, the same seats are re-booked if still free; otherwise the booking
   is cancelled and the payment refunded in full automatically. A second payment on the same order is refunded.
4. Customers can cancel until `CANCEL_CUTOFF` before the show: tickets are refunded, the convenience fee isn't.
   If the **partner cancels the show**, everyone gets a full refund including the fee.
5. Booking codes are the brand prefix from `packages/brand/brand.json` (`bookingCodePrefix`, default `BKS`)
   plus 8 characters without look-alikes (no 0/O/1/I/L).

### Tickets and gate check-in

**One ticket, and one QR, per seat.** Each seat of a confirmed booking (`booking_seats.id`) has its own ticket
status: `none` (unpaid) → `valid` (confirmed) → `used` (scanned) or `void` (cancelled). Confirming and cancelling
change the booking and its seats in the same SQL statement. The booking API returns `tickets[]`, one per seat with
its own `qr_token`. The web ticket page and the app show one QR per seat, labelled with the seat. The app also offers
**Add to calendar**.

**Token format (v1).** `qr_token` is base64url (no padding) of 85 bytes, 114 characters:

| Bytes | Field |
|---|---|
| 0 | version, `1` |
| 1–16 | ticket id (`booking_seats.id`), raw UUID bytes |
| 17–20 | expiry, unix seconds, big-endian uint32 (show end + 6 h) |
| 21–84 | Ed25519 signature over bytes 0–20, key `QR_SIGNING_KEY` |

The token carries nothing else. The server looks up the seat and joins booking, show and venue. The QR is 45×45
modules; the old JSON token's QR was 77×77. Old `T1.…` tokens are refused as **invalid**. To change the format,
bump the version byte.

**At the gate** (partner panel → Gate check-in):
- **QR, one tap, one seat.** The camera (`@zxing/browser`) reads the QR. The API verifies the signature first, so a
  forged or edited QR never reaches the database. It then looks up the ticket and admits that one seat with one
  atomic `UPDATE booking_seats SET ticket_status='used' … WHERE ticket_status='valid'`. A seat gets in exactly once
  even if several gates scan it at the same moment. Shows "Admit 1 · Seat A1".
- **Typed booking code (fallback), with confirm.** Typing the code shows the seats still valid, e.g.
  **"Admit 3 · A1, A2, A3"**, and admits nothing until the gate staff tap **Confirm**. Confirm sends those ticket
  ids back and admits exactly those seats that are still valid. A seat scanned by QR in between is skipped
  ("Admit 2 · A1, A3 (A2 already scanned)"), never admitted twice.

Results: **valid**, **already used at <time>**, **invalid** (forged, old format, expired, cancelled, unpaid,
unknown), **wrong venue** (another partner's ticket, with nothing about it revealed, or not this gate's venue),
**wrong show date**. The first scan of any seat also stamps the booking, which ends customer cancellation.
Cancelling voids every seat not yet scanned.

### Notifications

Booking confirmed, booking cancelled, refund processed, and a reminder 2 hours before the show are written to the
`notifications` outbox in the same transaction as the event; the worker sends them every 5 s:
push via the Expo Push API to the user's registered devices (dead tokens are removed), SMS through MSG91
(`SMS_PROVIDER=msg91`: one DLT-registered template per notification kind, `MSG91_SMS_TEMPLATES`) and email through
Resend (`EMAIL_PROVIDER=resend`, with the notification's id as Resend's idempotency key so a retry never sends twice).
In dev the `log` providers print `DEV SMS/WhatsApp` / `DEV email` lines to the worker console instead; the API and
the worker refuse to start with them outside dev/test. OTP codes go through the MSG91 OTP API with
`MSG91_OTP_TEMPLATE_ID` (we generate, hash and verify the code; MSG91 only delivers it). A kind with no MSG91 template
is marked failed in the outbox (the worker lists missing kinds at start). Reminders for cancelled bookings are skipped.

### Settlements, TCS and TDS

At confirmation each booking's partner lines are fixed (`internal/pricing`, unit-tested):

| Line | Base | Default rate |
|---|---|---|
| Commission | ticket value **excluding** GST | `commission_bps`: **5%** for new partners; admin → Partners can change it per partner |
| GST on commission | commission | 18% |
| **TCS** (GST, s.52) | partner's ticket value **excluding GST** | `tcs_bps` 0.5% |
| **TDS** (s.194-O) | `TDS_BASE=excl_gst` (default): ticket value **excluding** GST; `incl_gst`: **including** GST | `tds_bps` 0.1% |
| Net payable | ticket value incl. GST − commission − GST on commission − TCS − TDS | |

The convenience fee (₹30/ticket + 18% GST, paid by the customer) is platform revenue and is in neither base.
Each line is rounded half-up to the paisa per booking; a show's settlement is the sum. Changing commission or
`TDS_BASE` affects bookings confirmed afterwards; confirmed bookings keep the lines fixed at confirmation.

**Ticket prices are GST-inclusive:** partners enter what the customer pays per seat. The GST inside it is split out
for display and invoices (per seat on the ticket, grouped by rate): 5% when the value before GST is ≤ ₹100
(i.e. price ≤ ₹105), otherwise 18%. Rates are constants in `internal/pricing`; confirm them with your CA.
After a show ends the worker writes one settlement per show (partner panel → Settlements).

### Partner KYC and the payout hold (Phase 2.0)

- **KYC (owner only):** legal name, PAN, optional GSTIN (format, state code, checksum and PAN match are checked), address.
  Bank accounts: holder name, account number, IFSC (up to 5, one primary).
- **Encryption:** PAN and account numbers are encrypted with AES-256-GCM (`KYC_ENC_KEY`, 32 bytes base64); the partner id
  and field name are bound as additional data, so a ciphertext can't be moved to another partner or column. Only the last 4
  characters are stored in the clear. **No API returns a full PAN or account number, admin included**, and audit log
  entries carry the last 4 only. The read queries never select the encrypted columns.
- **Publishing needs approved KYC:** shows, event submission, and new sessions or ticket types on a live event all return
  `403 kyc_required` until an admin approves the partner's KYC.
- **Payout hold:** any bank change (new account, edit, a different primary) sets the partner's payouts to `on_hold` and
  sends the owner an SMS and an email through the notifications outbox (dev: logged by the worker). While on hold the
  worker records no settlement and makes no Route release for that partner. An admin checks the account and clicks
  **Bank details verified** (Partners & KYC → partner); payouts resume and the skipped settlements and releases are queued again.

### Events (Phase 2A)

- **Partner flow:** create a draft event → add sessions (general admission at a venue, or seated on a seat layout) →
  add ticket types → submit → an admin approves it and it goes live.
- **Edits to a live event** (title, description, lineup, terms, poster) are stored as a pending revision. Customers keep
  seeing the approved version until an admin approves it; a rejection keeps the old version and shows the reason to the
  partner. New sessions and ticket types on a live event go live without review.
- **Seat layouts define their own categories** (id, name, colour, sort; up to 8). Movie screens have classic, premium and
  recliner, as before. Where the "seat category must exist" rule lives:
  - seats: **in the database**, a composite foreign key `(screen_id, category) → layout_categories`;
  - ticket types for seated sessions: **in the database**, a foreign key to the layout's category;
  - show prices: **in the service layer** (`CreateShow`), because `show_prices` has no screen id to key on.
- **General admission** uses atomic counters on the ticket type (`quota`, `reserved`, `sold`): a hold reserves with a
  single guarded `UPDATE`, so a type is never oversold. Each ticket is checked against its sale window and per-order
  maximum. A failed payment keeps the reservation until the hold expires (10 min) or the customer closes the payment
  window. A payment that arrives after expiry takes the tickets again if any are left, and otherwise is refunded in full.
- **Seated sessions** reuse the movie hold engine and the live seat stream (`/sessions/{id}/seats/stream`).
- **Tickets:** one QR per person (per seat or per GA ticket). The gate check-in works for event tickets and shows an
  admitted/total counter for today's shows and sessions at the gate's venue.
- **GST:** each ticket type picks a rate from an admin-managed list (0%, 18%, 40% to start); each event category has a
  default. The rate and GST amount are copied onto every ticket at hold time, so later price or rate edits apply to new
  holds only. **TODO(CA):** confirm the GST rate per event category with the CA before launch.
- **Cancellation:** each session has its own refund tiers (e.g. 100% up to 24 h before). Cancelling a session refunds every
  customer in full, convenience fee included.
- **Partner reports:** sales per session and ticket type, and an attendee CSV with names and phone numbers masked except
  the last 4 characters.
- **Admin:** review queue (new events and edits, side-by-side diff), event categories with a default GST, GST rates,
  featured events, and banners per vertical.

### Restaurants (Phase 2B)

- **Going live:** a partner with an approved KYC adds a venue of type *Restaurant*, creates a restaurant on it (name,
  description, cuisines, photos as https URLs (max 8), cost for two, veg only, amenities, opening hours, reservation
  mode and policies), adds slot rules and submits it. An admin approves it from the same review queue as events.
  Until both happen it is not visible to customers.
- **Edits to a live restaurant** (name, description, cuisines, photos) become a pending revision, exactly like events:
  customers and search keep seeing the approved version until an admin approves it. Settings (hours, rules, deposit,
  policies) apply straight away.
- **Slot rules** say, per weekday, a from/until window, the interval (15, 30, 45, 60, 90 or 120 min) and covers per slot,
  with an optional offer text. A rule must sit inside one of that weekday's opening periods, and rules on one day must not
  overlap; otherwise saving fails with **422** and a message such as "Wednesday 22:00-23:30 is outside the opening hours
  for Wednesday (12:00-15:30, 19:00-23:00). Slot rules must sit inside one opening period." **Overrides** per date can
  close the day, change covers or change the offer, but never add slots outside the hours.
- **Slot materialisation** runs in the worker (`materialise_slots`, every 15 min, plus a job right after a rule or
  override change). It is idempotent (upsert by restaurant + start time, under a per-restaurant advisory lock), builds
  14 IST days ahead, and **never removes a slot that has reservations**: a slot that no longer matches the rules but has
  bookings is kept but retired (closed to new bookings; existing reservations stay and the partner still sees them), and
  a slot is never shrunk below its reserved + booked covers.
- **Two modes.** *Free*: confirmed at once, no payment, no convenience fee. A customer can hold at most 3 upcoming free
  reservations, can cancel until 30 min before, and **3 no-shows in 90 days blocks free reservations** (deposit
  restaurants still work). *Deposit*: a per-guest deposit (GST-inclusive; GST rate from the admin GST list, default 0%,
  **TODO(CA)**) plus one convenience fee per reservation; pay within the usual 10-minute hold; refunds follow the
  restaurant's tiers (e.g. 100% up to 24 h, 50% up to 4 h). The commission (5%) applies to the deposit.
- **Counters:** each slot has `covers_total`, `covers_reserved` (unpaid holds) and `covers_booked`; every change is a
  single guarded `UPDATE`, so a slot is never overbooked (tested with concurrent customers).
- **Partner panel → Restaurants:** create/edit, hours editor, slot rules ("Fill from opening hours"), date overrides,
  and the **Today** view: reservations per slot with Arrived / Seated / No-show (and Undo), block or cancel a slot
  (cancelling refunds deposits in full, fee included), and for each deposit the line
  "Guest paid ₹X deposit; deduct ₹X from the bill; you receive ₹Y after commission".
  The Today view **polls every 10 seconds** while the tab is visible (no SSE) and shows an "N new" badge for
  reservations made since that user last pressed *Mark as seen*. Gate staff can open the Today view and mark guests but
  can't change settings.
- **Restaurant alerts:** every new, cancelled or refunded reservation notifies the restaurant's owners and managers
  through the notifications outbox: push (to their devices, if any), SMS and email. All three channels use the dev
  logger for now.
- **Gate check-in:** scanning a reservation QR (or typing the code) shows the party size and special request, with
  Seated / No-show buttons.
- **Customers:** Restaurants tab (web `/{city}/restaurants`, app Home) with cuisine, pure veg, cost for two and
  "available tonight" filters → restaurant page → date + party → slot chips → reserve (free) or pay the deposit →
  booking page with QR. A push reminder goes out 2 h before, as for movies. Reservations appear in My Bookings with
  the other verticals.

### Search (Phase 2B)

- `GET /api/v1/search?city=&q=` searches movies, events and restaurants in one city and returns them grouped, exact title
  matches first. It uses Postgres full-text search (`tsvector` columns, prefix matching on titles, cuisines, genres,
  lineups and descriptions). Only when that finds nothing in any group does it fall back to `pg_trgm` word similarity on
  titles (threshold **0.4**), so typos like "tidwater", "panir" or "papr lanturn" still match, while "chai" doesn't also
  return "chaat" and "hotel" doesn't return "… House". The threshold was measured with 36 queries on the demo data (see
  TESTING.md). Known limits: spelling variants of words that appear only in descriptions ("dosai", "golgappa") don't match,
  It is rate limited per IP (60/min).
- **Coming-soon movies** (release date ahead and no bookable show in the city yet) are searchable too. They rank after
  bookable movies and are labelled **Coming soon** with the release date; their page has no booking button.
- **Approved content only:** the search columns are generated from the approved name/description, never from a pending
  revision, so a pending edit isn't searchable until an admin approves it (approval updates the row, which re-indexes it).
- Web: `/search?city=noida` (linked from every city page); app: the **Search** tab. Recent searches are kept on the
  device only (localStorage on the web, SecureStore in the app; max 8, with *Clear*).
- Home shows **Movies | Events | Restaurants**, plus **Bus** and **Flights** when `FEATURE_BUS` / `FEATURE_FLIGHTS` are on
  (`GET /api/v1/features`); a vertical that is off shows "Coming soon".

### Bus (Phase 3A), behind `FEATURE_BUS`

Seats come from a bus inventory supplier (an aggregator such as SeatSeller or TBO) through the `bus.Provider` interface in
`internal/travel/bus`. Only the **mock** supplier is built (`BUS_PROVIDER=mock`, dev/test only): invented operators
(Saffron Line Travels, Neelgiri Express, …) on routes between 14 cities, 2+2 seaters and 2+1 sleepers with two decks,
ladies-only seats, three cancellation policies, and switchable faults for tests. Real suppliers are Phase 3A.2: the
contract suite (`internal/travel/bus/bustest`) runs against any provider and is ready for their sandbox credentials
(`BUS_CONTRACT_PROVIDER`).

- **Flag:** `FEATURE_BUS` empty means on in dev/test and off elsewhere; `true`/`false` forces it. When off, every
  `/bus/*` call returns 404 `feature_disabled` and the Bus tab shows "Coming soon". `/admin/travel/*` works while the bus or
  flights are on.
- **Customers:** web `/bus` (also linked from the city tabs and the home page), app Home → **Bus**. Search (today to
  60 days ahead) → results with AC / sleeper / departure-time filters and sorting → seat map (decks, women-only seats),
  boarding and dropping point → travellers (names **exactly as on the ID**; ID number optional unless the supplier needs
  it) → review (fare, the convenience fee + 18% GST, the fee note and the operator's cancellation policy) → hold → pay.
  If the supplier quotes a different fare, the hold returns 409 `fare_changed` with the new fare; the customer sees the
  new total and confirms it before anything is charged.
- **How a booking works:** a bus booking is an ordinary `bookings` row (vertical `bus`) linked to a `travel_orders`
  row, so payments, webhooks, refunds and My Bookings are shared with the other verticals.
  1. **Hold:** fresh layout check → the seats are **blocked at the supplier** → the supplier wallet must keep
     `WALLET_MIN_BALANCE_PAISE` after the ticket (otherwise 503 and **no payment is taken**) → booking + Razorpay order.
  2. **Paid:** the booking becomes `processing` ("Issuing ticket") and the worker's `bus_confirm` job asks the supplier
     to ticket. The attempt is committed **before** the call; a retry after a crash asks the supplier's status first, so a
     ticket is never bought twice.
  3. **Ticketed:** booking confirmed with the operator's PNR (no gate QR), push + SMS, and a reminder 2 h before boarding.
     **Refused:** full refund including the fee (`ticket_failed`). **Unknown** (timeout): status checks at 30 s, 1, 2, 5,
     10 and 20 min, then the order goes to the admin **needs attention** queue.
- **Fees:** a separate, visible convenience fee per vertical (`travel_fee_settings`: bus ₹49 per booking, flights ₹199
  per traveller by default; admin → Travel → Fees), plus 18% GST. Never a markup on the fare. Not refunded when the
  customer cancels (stated on the review screen and the ticket); refunded in full when the operator cancels or the
  ticket can't be issued.
- **Customer cancellation:** the operator's policy (share of the fare by hours before departure) is checked locally,
  then the supplier's own quote and cancel. Refund = fare − the operator's charge; the fee is kept.
- **Fare GST (TODO(CA)):** fares are GST-inclusive as the operator charges them. Each order stores the operator's legal
  entity type (company / non-company / unknown, from supplier data), the GST inside the fare (`BUS_GST_RATE_BPS`, 5%)
  and who is liable, from `BUS_GST_LIABILITY` (e.g. `company=operator,non_company=platform,unknown=platform`). Until
  that switch is set, liability is `undetermined` and nothing is shown to customers; admins always see it.
- **Reconciliation:** the worker compares open orders with the supplier every hour (`travel_reconcile`, buses and flights): operator
  cancellations are refunded in full (`operator_cancelled`), stuck orders settled, mismatches flagged. Admin →
  Travel → Reconciliation shows the runs and the recent supplier calls, and can run it now.
- **Admin → Travel:** orders (buses and flights) with status counts and the needs-attention queue; an order's supplier calls, money and
  travellers; **Recheck with supplier** and **Resolve** (confirm with the supplier's ticket number, or refund in full;
  a note is required and audited); the supplier wallet (balance, minimum, ledger, record a top-up); fees.
- **Traveller data:** ID numbers are sealed with AES-256-GCM (`TRAVEL_PII_KEY`, bound to the passenger row); every API
  response, admin included, shows only `••••` + the last 4 characters. Supplier call logs never contain passenger data.
  Names, ages and ID numbers are purged 90 days after arrival (`purge_travel_pii`, daily).

### Flights (Phase 3B), behind `FEATURE_FLIGHTS`

One-way domestic flights through the `flight.Provider` interface in `internal/travel/flight`. Only the **mock** supplier is
built (`FLIGHT_PROVIDER=mock`, dev/test only): invented airlines on real airport pairs, non-stop and one-stop, three
fares each (Lite, Saver, Flex) and switchable faults. The contract suite (`internal/travel/flight/flighttest`) runs against
any provider. Bookings, payments, refunds, reconciliation, ops alerts and the needs-attention queue are the same code as
the bus.

- **Customers:** web `/flights`, app Home → **Flights**. Airports by city, name or code → date (today to 330 days ahead),
  adults / children (2-11) / infants (under 2, one per adult), up to 9 seats, cabin → results with filters → travellers
  (names **exactly as on the ID**; date of birth for children and infants only) → review with the airline's fare
  breakdown (base, fuel surcharge, airport fees, other taxes, GST), the visible convenience fee + GST and the rules → pay.
- **Two kinds of fare:** *holdable* fares are held at the airline while the customer pays. The others are booked right after
  payment, so the fare can still move. **Lower:** the customer pays the lower fare and the difference is refunded
  (`fare_drop`). **Higher:** the order becomes `fare_changed`; the customer has 10 minutes to pay the difference or
  decline, and otherwise everything is refunded, fee included. We ask once: if the fare rises again after that, the
  booking is refunded in full.
- **Cancellation:** the airline's charge can only come out of base fare + fuel surcharge (capped, whatever the supplier
  says) and can never be more than the customer was shown. Airport fees and other statutory charges always go back, also for
  non-refundable fares. The convenience fee is kept. The customer sees the refund line by line before confirming. When the
  airline doesn't say how much GST comes back, it is split in proportion to the fare refunded (**TODO(CA)**).
- **Schedule changes:** the customer is told about **every** change. When a flight moves by 2 hours or more, or by less
  if the airline's own policy allows it, they can cancel for a full refund, convenience fee included. The 2 hours are our
  own threshold.
- **Airline cancellation:** full refund, fee included. **No-show** (reported by the supplier): airport fees and other
  statutory charges are refunded automatically.
- **Refund deadline:** each flight refund must reach the customer within 14 working days; the date is shown on the ticket.
  Admins get a `refund_overdue` alert when a refund has failed or is still open on working day 10. Working days are
  Monday to Friday and **public holidays are not excluded**, so our deadline is never later than the real one.
- **Changes after booking** are picked up by the hourly `travel_reconcile` run, until 3 days after departure.
- **Traveller data:** dates of birth are sealed with `TRAVEL_PII_KEY` and never returned by any API, admin included. Names and
  dates of birth are purged 90 days after arrival.
- **Not built:** return and multi-city trips, seat and meal selection, name corrections, rescheduling, partial cancellation.

### Razorpay Route (delayed partner payouts), behind `RAZORPAY_ROUTE_ENABLED`

Off by default: settlements are recorded with payout mode "manual" for a bank transfer.
When `RAZORPAY_ROUTE_ENABLED=true` **and** the partner has a linked account (admin → Partners → `acc_...`):

| When | Razorpay call |
|---|---|
| Booking confirmed | `POST /v1/payments/{payment_id}/transfers` with `{"transfers":[{"account":"acc_…","amount":<net>,"currency":"INR","on_hold":true}]}` (no `on_hold_until`: held until we release it) |
| Show ended and settled | `PATCH /v1/transfers/{transfer_id}` with `{"on_hold": false}`: **this is the delayed payout** |
| Customer cancels / show cancelled before release | `POST /v1/transfers/{transfer_id}/reversals` (full amount), then the refund |

Before turning it on: Route must be enabled on your Razorpay account (Dashboard → Route; Razorpay now requires
eligibility checks under the RBI payment-aggregator rules) and each partner needs an activated linked account.
The linked account's own settlement schedule can still delay the money after release.

---

---

## Environment variables

### `services/api/.env`

| Variable | Required | Notes |
|---|---|---|
| `APP_ENV` | yes | `dev`, `staging` or `prod`. **Startup guard** (API and worker): dev/test fallbacks (`SMS_PROVIDER=log`, `EMAIL_PROVIDER=log`, fake payments, the dev webhook simulator, `BUS_PROVIDER=mock`, `FLIGHT_PROVIDER=mock`, keys derived from `JWT_SECRET`) are refused outside dev/test, and allowed only when the database host is `localhost`, `127.0.0.1` or `::1` and neither `RAILWAY_ENVIRONMENT` nor `RAILWAY_PROJECT_ID` is set; otherwise the API refuses to start and lists them |
| `PORT` | | default 8090 locally; Railway injects its own |
| `DATABASE_URL` | yes | Railway: use the Postgres plugin's variable reference |
| `REDIS_URL` | yes | Railway: use the Redis plugin's variable reference |
| `JWT_SECRET` | yes | ≥32 chars, random |
| `OTP_PEPPER` | yes | ≥16 chars, random (HMAC key for stored OTPs) |
| `BFF_SHARED_SECRET` | prod | ≥32 chars; same value in web/partner/admin, so the API trusts the end user's IP for rate limiting |
| `CORS_ALLOWED_ORIGINS` | | exact origins, comma-separated |
| `TRUSTED_PROXIES` | | proxy CIDRs whose `X-Forwarded-For` is trusted; empty means none |
| `ACCESS_TOKEN_TTL` / `REFRESH_TOKEN_TTL` | | 15m / 720h (30 days) |
| `REFRESH_REUSE_GRACE` | | 20s: a just-rotated refresh token may be reused within this window (parallel requests); after that, reuse revokes the session |
| `OTP_TTL`, `OTP_MAX_ATTEMPTS`, `OTP_LOCKOUT`, `OTP_RESEND_COOLDOWN`, `OTP_MAX_SENDS_PER_HOUR` | | 5m, 5, 15m, 30s, 5 |
| `SMS_PROVIDER` | | `log` (dev/test only, default) or `msg91` (OTP codes and notification SMS) |
| `MSG91_AUTH_KEY`, `MSG91_SENDER_ID`, `MSG91_OTP_TEMPLATE_ID` | with `msg91` | auth key; the 6-letter DLT header; the MSG91 OTP template (contains `##OTP##`) |
| `MSG91_SMS_TEMPLATES` | with `msg91` | `kind=templateId,…`: one MSG91 template (linked to its DLT template) per notification kind, e.g. `booking_confirmed=…,refund_processed=…` (kinds listed in `.env.example`) |
| `EMAIL_PROVIDER` | | `log` (dev/test only, default) or `resend` |
| `RESEND_API_KEY`, `EMAIL_FROM` | with `resend` | the from-address's domain must be verified in Resend (SPF/DKIM) |
| `PAYMENT_PROVIDER` | | `fake` (dev/test only, default) or `razorpay` |
| `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET`, `RAZORPAY_WEBHOOK_SECRET` | with `razorpay` | test keys outside prod |
| `RAZORPAY_ROUTE_ENABLED` | | `false`. See "Razorpay Route" above |
| `DEV_WEBHOOK_SIM` | | dev only: enables `POST /api/v1/dev/razorpay/simulate` |
| `DEV_FAULT_INJECTION` | | `false`. Dev on a local machine only: enables `POST /api/v1/dev/bus/faults` and `/dev/flights/faults` (mock supplier faults) |
| `HOLD_TTL`, `CANCEL_CUTOFF`, `MAX_SEATS_PER_BOOKING`, `SHOW_CLEANUP_GAP` | | 10m, 2h, 10, 15m |
| `SSE_MAX_PER_IP`, `SSE_MAX_DURATION` | | 6 concurrent seat streams per IP (→ 429), 30m |
| `TDS_BASE` | | `excl_gst` (default) or `incl_gst` |
| `QR_SIGNING_KEY` | prod/staging | Ed25519 seed (32 bytes, base64) for ticket QRs; dev derives one from `JWT_SECRET` |
| `KYC_ENC_KEY` | prod/staging | AES-256 key (32 bytes, base64) for PAN and account numbers. The API refuses to start without it outside dev/test. Changing it makes stored values unreadable |
| `TRAVEL_PII_KEY` | prod/staging | AES-256 key (32 bytes, base64) for travellers' ID numbers and dates of birth. Same rules as `KYC_ENC_KEY`: required outside dev/test, must decode to exactly 32 bytes |
| `FEATURE_BUS`, `FEATURE_FLIGHTS` | | empty = on in dev/test, off elsewhere; `true`/`false` to force |
| `BUS_PROVIDER` | with the bus on | `mock` (dev/test only). `seatseller` / `tbo` are Phase 3A.2 |
| `FLIGHT_PROVIDER` | with flights on | `mock` (dev/test only). No real flight supplier is built yet |
| `WALLET_MIN_BALANCE_PAISE` | | 500000 (₹5,000): no bus or flight payment is taken unless that supplier's wallet keeps this much after the ticket |
| `BUS_GST_RATE_BPS`, `BUS_GST_LIABILITY` | | 500 (5%) and empty (undetermined, not shown to customers). TODO(CA), see "Bus" above |
| `PUSH_PROVIDER`, `EXPO_ACCESS_TOKEN` | | `expo` (default) or `log`; token only if Expo "enhanced push security" is on |
| `SEED_ADMIN_PHONE`, `SEED_PARTNER_PHONE` | seed only | your own test numbers. The seed refuses to run unless `APP_ENV=dev` and the database is local (same host check as the startup guard) |
| `TEST_DATABASE_URL`, `TEST_REDIS_URL` | tests only | |

### `apps/web`, `apps/partner`, `apps/admin` (`.env.local`; on Vercel, Project Settings)

| Variable | Notes |
|---|---|
| `API_URL` | server-only, e.g. `http://localhost:8090` |
| `BFF_SHARED_SECRET` | server-only, same as the API |
| `NEXT_PUBLIC_SITE_URL` | this app's public URL |

### `apps/user-app/.env`

| Variable | Notes |
|---|---|
| `EXPO_PUBLIC_API_URL` | must be reachable from the phone (cloudflared URL locally). Bundled into the app, so never put secrets here |
| `EAS_PROJECT_ID` | after `eas init` (not a secret) |

---

## How auth works

- **Phone OTP:** `POST /api/v1/auth/otp/send` then `/otp/verify`. The OTP is 6 digits and stored in Redis only as an HMAC.
  - Wrong attempts are counted atomically (Lua). On the 5th wrong attempt the code is destroyed and the phone is locked for 15 min.
  - Resend cooldown is 30 s, with at most 5 sends per hour per phone.
  - There's also a per-IP rate limit on all auth routes.
- **Tokens:** JWT access tokens (HS256, 15 min). Refresh tokens are random, stored as SHA-256 hashes, last 30 days, and are rotated on every use. Reuse of an old token outside the grace window revokes that login's whole token family.
- **Web apps** never expose tokens to JavaScript:
  - `/api/auth/*` route handlers keep them in httpOnly cookies, prefixed per app (`web_`, `partner_`, `admin_`), because browsers share cookies across localhost ports.
  - Browser calls go through `/api/bff/api/v1/...`.
  - `src/proxy.ts`, the Next.js 16 replacement for `middleware.ts`, guards protected pages and refreshes tokens.
- **Mobile** keeps tokens in SecureStore and makes one refresh call at a time.
- **Roles:**
  - Platform roles `user` and `admin` are carried in the token.
  - Partner roles (`partner_owner`, `partner_manager`, `gate_staff`) are looked up per request in `partner_users` for the `:partnerId` in the URL.
  - Non-members get **404**, so other partners' ids can't be probed.
- **Live seat map:** `GET /api/v1/shows/{id}/seats/stream` (SSE, through each web app's BFF, which streams it
  unbuffered). Every message is exactly `{"seat_id","status"}`: no hold, booking or user ids. Concurrent streams
  are capped per client IP across instances (Redis counter, `SSE_MAX_PER_IP`) and connects are rate-limited.
- **Idempotency:** POSTs that create or pay require `Idempotency-Key`. A retry replays the stored response with `Idempotent-Replayed: true`. The same key with a different body returns 422; a key still in flight returns 409.

## Production readiness

Everything below is a dev stub, a placeholder or an open decision. Each must be resolved (or consciously accepted) before
launch. "Guarded" means the API or worker refuses to start with it outside dev.

**Messages**

- **SMS (OTP and notifications):** MSG91 is built (`SMS_PROVIDER=msg91`); `log` prints instead and is guarded (API and
  worker refuse it outside dev/test). Before launch: DLT registration (entity, the 6-letter header, one template per
  notification kind plus the OTP template), the same templates on MSG91, and `MSG91_SMS_TEMPLATES` filled in. The MSG91
  integration is tested against a stub server only, not yet against a live account.
- **Email:** Resend is built (`EMAIL_PROVIDER=resend`); `log` is guarded. Before launch: verify the sending domain in
  Resend (SPF/DKIM) and set `EMAIL_FROM`. Tested against a stub server only.
- **WhatsApp:** not built. The dev logger's `DEV SMS/WhatsApp` label is historical; nothing is sent on WhatsApp.
- **Push:** real (Expo Push API, `PUSH_PROVIDER=expo`); `PUSH_PROVIDER=log` prints instead (not guarded). Production needs
  the EAS project id, an FCM V1 key and APNs credentials, a production EAS build and `EXPO_ACCESS_TOKEN` if Expo's enhanced
  push security is on.

**Payments and payouts**

- `PAYMENT_PROVIDER=fake` (default) and the dev webhook simulator `DEV_WEBHOOK_SIM`: guarded (dev/test only).
- Supplier fault injection `DEV_FAULT_INJECTION` (default off): refused unless `APP_ENV=dev`, the database is on localhost
  and no Railway variables are set.
- Razorpay keys: guarded against test keys in prod and live keys outside prod. Before launch: live keys, the live webhook
  URL and secret, and **automatic payment capture** in the Razorpay Dashboard.
- **Razorpay Route** (delayed partner payouts) is off (`RAZORPAY_ROUTE_ENABLED=false`): Route must be activated on the live
  account and each partner needs a linked account. Until then settlements are computed but paid out manually.
- Commission (5% default) and convenience fees are business settings: confirm before launch.

**Tax (TODO(CA): confirm with a chartered accountant)**

- GST rate per event category (admin list starts at 0%, 18%, 40%).
- GST treatment of restaurant deposits (default 0%).
- Movie ticket GST split (5% up to ₹100 before GST, else 18%), TCS 0.5%, TDS 0.1% and its base (`TDS_BASE`, default
  `excl_gst`).
- GST invoices: the API returns the GST breakdown per booking, but no numbered tax invoice is generated or stored yet.
- **Bus fare GST:** rate (`BUS_GST_RATE_BPS`, 5%) and who is liable per operator entity type (`BUS_GST_LIABILITY`, empty
  = undetermined and hidden from customers). GST on the convenience fee is 18%.

**Keys and secrets**

- `JWT_SECRET`, `OTP_PEPPER`, `BFF_SHARED_SECRET`: placeholders are guarded outside dev.
- `KYC_ENC_KEY`, `TRAVEL_PII_KEY` and `QR_SIGNING_KEY`: guarded (required outside dev; in dev they are derived from
  `JWT_SECRET`, and those fallbacks only run on a local machine). There is no key rotation: changing `KYC_ENC_KEY` or
  `TRAVEL_PII_KEY` makes stored PAN/account/traveller ID numbers unreadable and changing `QR_SIGNING_KEY` invalidates
  issued QR codes, so back them up somewhere safe.

**Data and operations**

- **Demo seed:** `cmd/seed` creates a demo admin, a demo partner with invented, pre-approved KYC and demo content. Guarded:
  it refuses to run unless `APP_ENV=dev` and the database host is local (and no Railway variables are set).
- **KYC review is manual** (an admin compares the documents); there is no automated PAN or bank-account (penny-drop) check.
- No error tracking, uptime monitoring or alerting is set up, and no database backup schedule is configured in this repo.
- `CORS_ALLOWED_ORIGINS` and `TRUSTED_PROXIES` (or `BFF_SHARED_SECRET`) must be set for the real domains.
- The cloudflared quick tunnel and the EAS development build are for local testing only. `apps/user-app/eas.json`'s
  production profile still has `https://REPLACE-with-your-production-api-url`.
- The brand name is a working name (`packages/brand/brand.json`).
- Customer-facing legal pages (terms, privacy policy, cancellation and refund policy) don't exist yet.

**Travel (bus and flights)**

- Only the mock supplier exists (`BUS_PROVIDER=mock`, guarded). A real aggregator (SeatSeller or TBO) needs a commercial
  agreement, sandbox credentials, the contract suite passing against the sandbox, then live credentials and a funded,
  monitored wallet (`WALLET_MIN_BALANCE_PAISE`).
- The same goes for flights (`FLIGHT_PROVIDER=mock`): a real flight API, its own funded wallet, and the contract suite in
  `internal/travel/flight/flighttest` passing against its sandbox.
- `FEATURE_BUS` and `FEATURE_FLIGHTS` are off by default outside dev/test; turn each on only once the above is done.
- Someone must watch the admin **needs attention** queue (paid orders whose ticket status is unknown) and the hourly
  reconciliation. Admins are alerted by push, SMS and email (see "Ops alerts" below).
- **Ops alerts** go to every user with the admin role: a booking that needs attention, a low supplier wallet, a
  reconciliation mismatch, a flight refund that failed or is close to its deadline. One message when an alert opens and one reminder if it is still open after 30 minutes. SMS needs
  the `ops_alert` DLT template: `BookMySeat ops alert ({#var#}): {#var#}, ref {#var#}. Open Alerts in the admin panel to
  review it.` On MSG91 the variables are, in order, `##alert_state##`, `##alert_issue##` and `##alert_ref##`.
- **Flight SMS** needs two more DLT templates. `flight_fare_changed`: `BookMySeat: the airline raised your fare by {#var#} for
  booking {#var#}. Pay the difference by {#var#} on your booking page, or you will be refunded in full.` Variables, in order:
  `##fare_extra##`, `##fare_code##`, `##fare_by##`. `flight_schedule_changed`: `BookMySeat: the airline changed the times of
  your flight, booking {#var#}. It now departs {#var#}. Open your booking for details and options.` Variables:
  `##flight_code##`, `##flight_departs##`.
- **CA / legal, flights:** how GST is refunded when the airline doesn't say, and whether the refund rules above meet the current
  DGCA requirements.
- The customer-facing bus and flight terms (operator's policy, fee non-refundable on cancellation) need legal review.

**Product decisions still open**

- The partner Today view polls every 10 s (fine at launch scale; SSE later if needed).
- Search: dish-name spelling variants only match in titles.

## Deploying (later)

- **Railway (API):** two services from `services/api/Dockerfile`.
  - API: start `/app/api`, pre-deploy `/app/migrate up`.
  - Worker: start `/app/worker`.
  - Set `TRUSTED_PROXIES` or rely on `BFF_SHARED_SECRET`.
- **Vercel:** three projects, with Root Directory `apps/web`, `apps/partner` and `apps/admin`. `next start` self-hosted outside Vercel trusts `X-Forwarded-For` from the client, so put it behind a proxy that overwrites that header.

## Regenerating code

`powershell -ExecutionPolicy Bypass -File scripts\gen.ps1` runs:
- sqlc, via Docker, because sqlc can't be `go install`ed on Windows without gcc
- the brand.json copy into the API
- OpenAPI → `packages/types/src/api.d.ts`
