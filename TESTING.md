# Manual test checklist

Phase 0 (auth, cities, partners), Phase 1 (movie booking, payments, cancellation, refunds, partner and admin tools) and
Phase 2.0 + 2A + 2B (partner KYC and payout hold, events, restaurants and search), Phase 3.0 (production guards, real
SMS/email providers) Phase 3A (bus) and Phase 3B (flights), both against mock suppliers.

Setup: README steps 1–3 done, and the API console is visible (OTPs appear there as `DEV OTP … otp=123456`).
The admin and demo partner numbers are `SEED_ADMIN_PHONE` and `SEED_PARTNER_PHONE`.

## Website: http://localhost:3000

- [ ] Home lists **Delhi, Noida, Gurugram**. Clicking Noida opens "Movies in Noida"; `/atlantis` shows 404.
- [ ] **Sign in** with a new number, enter the OTP from the API console. You land on **My account** showing your number.
- [ ] Enter a wrong OTP 4 times: it shows "4… 3… 2… 1 attempts left". The 5th wrong attempt shows "Too many wrong attempts" and even the right code is refused (15-minute lock; use another number to continue).
- [ ] Tap "Get OTP" twice quickly: the second request waits for the 30 s resend timer.
- [ ] DevTools → Application → Cookies: `web_at` and `web_rt` are **HttpOnly**. DevTools → Network: the verify response contains no tokens.
- [ ] Delete only the `web_at` cookie and reload My account: it still works (silent refresh), and a new `web_at` appears.
- [ ] **Log out**, then open http://localhost:3000/account: you're redirected to sign in.

## Partner panel: http://localhost:3001

- [ ] Sign in with `SEED_PARTNER_PHONE`: the dashboard shows **Demo Cinemas** (Approved, Owner). Opening it shows today's sales, the ₹30/ticket fee and the Shows / Venues / Gate check-in / Settlements tabs.
- [ ] Copy the Demo Cinemas URL (`/p/<id>`).
- [ ] In a private window, sign in with a **new** number: you see **Register your business**. Submit it; you land on your new partner, status **Pending**.
- [ ] In that private window, paste the Demo Cinemas URL: **404**, so one partner can't see another's data.

## Admin panel: http://localhost:3002

- [ ] Sign in with a non-admin number: **Not authorised**.
- [ ] Log out, sign in with `SEED_ADMIN_PHONE`: the dashboard lists the business you registered under **Partners awaiting review**.
- [ ] Being signed in on the website does **not** sign you in here (separate cookies).

## Phone: Expo Go

Needs the cloudflared tunnel and `apps/user-app/.env` (README step 5).

- [ ] Onboarding: 3 slides, with Next / Skip / Get started.
- [ ] City picker loads the 3 cities from the API. (If it shows "Can't reach the server", check the tunnel URL in `.env` and restart Expo.)
- [ ] Phone login: enter a number, then "Get OTP". Type the OTP from the API console; it submits automatically at 6 digits.
- [ ] Wrong OTP shows the attempts left.
- [ ] Home tab shows your city pill. Tabs: **Home, Search, My Bookings, Profile**.
- [ ] Kill the app and reopen: you go straight to Home (session and city remembered).
- [ ] Profile → **Change city** returns to the city picker; pick another and Home shows it.
- [ ] Profile → **Log out** returns to the phone login.
- [ ] Optional: in `services/api/.env` set `ACCESS_TOKEN_TTL=1m`, restart the API, wait 2 minutes, change city: no logout (token refresh works).

## Phase 1: movie booking (website)

Setup: README steps 1–3, **plus the worker running** (`go run ./cmd/worker`), with `DEV_WEBHOOK_SIM=true` and
`PAYMENT_PROVIDER=fake` in `services/api/.env` (the defaults in `.env.example`). Run the seed so there are shows.

- [ ] http://localhost:3000/noida lists **Now showing** with 4 invented titles (Monsoon Express, The Last Chai Stall, Orbit of Ashes, Saffron Skies) on placeholder posters (gradient + "PLACEHOLDER"), and **Coming soon** with 2 more.
- [ ] Open a movie: synopsis, a date strip and showtimes per venue. Green = seats free, amber = filling fast.
- [ ] Open a showtime: seat map with Classic / Premium / Recliner and a green **Live** dot.
- [ ] Pick 2 seats while signed out → Pay: you're sent to sign in, then back to the show.
- [ ] Pick 2 seats → Pay: **Review & pay** shows tickets + ₹30/ticket fee + 18% GST and a 10:00 countdown.
- [ ] **Live seats:** open the same show in a private window (another number). The seats you hold turn grey there within a second. DevTools → Network → `stream` → EventStream: each message is only `{"seat_id": …, "status": …}`.
- [ ] In the private window try to take one of your held seats: it's disabled.
- [ ] **Simulate a failed payment**: error message, seats still held.
- [ ] **Pay (test)**: you land on the ticket page, status **Confirmed**, a code starting **BKS** (never BMS). The API log shows `POST /api/v1/webhooks/razorpay` 200: the signed webhook from the simulator.
- [ ] The ticket shows **one QR per seat**, each labelled "Seat A1", "Seat A2" …, above the booking code. The payment box splits out the GST inside the ticket price ("of which GST 18% on …").
- [ ] **My account** lists it under Upcoming.
- [ ] **Cancel booking** → confirm: status Cancelled, refund = tickets only (no fee), "Refunded" within a few seconds (worker). The seats are free again on the show page.
- [ ] **Hold expiry:** hold seats and don't pay (or set `HOLD_TTL=1m` and restart the API): within ~30 s of expiry the seats turn green again for other users.
- [ ] Open 7 tabs of one show: the 7th shows "Updating every 10s" (the per-IP stream cap is 6; it falls back to polling).

## Phase 1: partner panel (http://localhost:3001)

- [ ] As `SEED_PARTNER_PHONE` → Demo Cinemas → **Venues & screens**: 3 venues (Delhi, Noida, Gurugram), 2 screens each. Add a screen with 3 rows: it shows the seat count.
- [ ] **Shows** → schedule a show overlapping an existing one on that screen: "Another show on this screen overlaps". Pick a free slot: it appears in the list and on the website.
- [ ] Open a show with your test booking: booking code, seats, ticket value.
- [ ] **Gate check-in**, QR (the show must be today, see "Move a show" in the end-to-end section): pick the venue under "This gate is at" → **Scan QR with camera** → allow the camera → hold **one seat's** QR (website on a phone, or the app) up to it → green **Valid**, "Admit 1 · Seat A1". One tap, nothing to confirm. Scan the same QR again → amber **Seat A1 already used at <time>**. Scan seat A2's QR → green, "Admit 1 · Seat A2".
- [ ] **Typed code with confirm:** book 3 seats. Type the booking code → **Confirm admission** panel, "Admit 3 · A1, A2, A3", and nothing admitted yet (the ticket page still shows all 3 valid). Tap **Cancel** → nothing happens. Type it again, then scan seat A2's QR in between, then tap **Confirm** → green "Admit 2 · A1, A3 (A2 already scanned)". Type it once more → amber **Already used at <time>**.
- [ ] Pick a different venue and scan → red **Wrong venue**. Type a random code → red **Invalid ticket**. A ticket for another day → red **Wrong show date**. A seat QR of a cancelled booking → red **Invalid**, "This booking was cancelled".
- [ ] An old-format QR (any text starting `T1.` and longer than 40 characters, e.g. from a booking made before migration 000004) → red **Invalid ticket**.
- [ ] **Shows** form: typing a price shows its GST split, e.g. ₹236 → "₹200 + ₹36 GST (18%)", ₹105 → "₹100 + ₹5 GST (5%)".
- [ ] **Cancel show** on one you booked (with a reason): your booking becomes Cancelled with a **full** refund including the fee.
- [ ] As a newly registered (pending) partner, adding a venue is refused: "must be approved".

## Phase 1: admin panel (http://localhost:3002)

- [ ] **Review queue**: approve the business you registered (or reject it with a reason; the partner panel shows the reason).
- [ ] **Movies**: add an invented title without a poster URL → listed with "placeholder poster". Archive / Activate works.
- [ ] **Bookings**: search your booking code: customer phone, amounts, refund status.
- [ ] **Settlements**: empty until a show has ended. To see one now, in psql run
  `UPDATE shows SET starts_at = now() - interval '3 hours', ends_at = now() - interval '1 hour' WHERE id = '<a show you booked>';`
  and wait ~1 minute (worker): one row with TCS = 0.5% and TDS = 0.1% of the taxable value (`TDS_BASE=excl_gst`; with `incl_gst` TDS is on the GST-inclusive value). The same row shows in the partner panel.
- [ ] **Partners**: set a partner's commission to 7.5% → Save. The next booking at that partner settles at 7.5%; new partners start at 5%.

## Phase 1: phone (Expo Go)

- [ ] Home shows Now showing / Coming soon with placeholder posters. Tap a movie → dates → a showtime.
- [ ] Seat map (refreshes every 5 s). Pick seats → Continue → Review & pay → **Pay (test)** → ticket with **one scannable QR per seat** and the BKS code.
- [ ] **Add to calendar** opens the system calendar screen pre-filled with the movie, venue, start and end time.
- [ ] My Bookings lists it; open it → Cancel booking → a refund line appears.

## Phase 1: notifications

- [ ] Worker console after a confirmed booking: `DEV SMS/WhatsApp … Booking confirmed: …`. With `PUSH_PROVIDER=log` the push prints as `DEV PUSH`.
- [ ] Cancel it: `Booking cancelled: …`, then after the refund `Refund processed: ₹…`.
- [ ] Real push on your phone: see section E of the end-to-end flow below.

## Phase 2.0: KYC, bank details and the payout hold

Setup: Phase 1 setup, worker running. Use a **second** partner you register yourself (the seeded Demo Cinemas is
pre-approved), and the admin panel in another browser profile. Use invented values only, e.g. PAN `AAACT1234K`,
account `000111222333`, IFSC `TEST0001234`.

- [ ] Partner panel → your new partner (approved by the admin) → **KYC & bank** tab is visible to the owner. Add a manager or gate staff (SQL or later UI): they don't see the tab, and opening `/p/<id>/kyc` says only the owner can.
- [ ] Before KYC: **Shows** → schedule a show → error "Your KYC must be approved before you can publish". Same for **Submit for review** on an event.
- [ ] Submit KYC with PAN `ABCDE12345`: rejected. With GSTIN `00AAACT1234K1Z5`: "state code" error. With a valid PAN: status **Under review**. The PAN field now shows only `••••••234K`.
- [ ] Admin → **Review queue → KYC awaiting review** → the partner: PAN shows only the last 4. **Reject** without a reason is disabled; reject with a reason: the partner panel shows the reason. Resubmit, then **Approve KYC**. Scheduling a show now works.
- [ ] DevTools → Network on both panels: no response contains the full PAN or account number. In the DB: `SELECT data FROM audit_log ORDER BY id DESC LIMIT 5;` shows last 4 only.
- [ ] **Bank account:** add one. The panel shows **Payouts on hold**. The worker console logs an SMS and an email "Bank details changed…" for the owner (the email address is masked).
- [ ] Admin → Review queue → **Payouts on hold** lists the partner. On its page, the account shows `••••2333` and a **Bank details verified** button.
- [ ] Book and pay for a show of this partner, then end the show (`UPDATE shows SET starts_at = now() - interval '3 hours', ends_at = now() - interval '30 minutes' WHERE id = '<id>';`). After a worker cycle, Admin → Settlements shows **nothing** for this partner and the worker logs "payouts on hold".
- [ ] Admin clicks **Bank details verified**: within a worker cycle the settlement appears (and with `RAZORPAY_ROUTE_ENABLED=true`, the held transfer is released).
- [ ] Edit the account, add a second one, or switch the payout account: each puts payouts on hold again and sends a new SMS + email.

## Phase 2A: events

Setup: Phase 1 setup with the seed re-run (it adds the demo events in Noida), worker running.

**Website (http://localhost:3000)**

- [ ] `/noida` shows a **Movies | Events** switch. **Events** lists Laugh Riot Night, Monsoon Strings Live and The Glass Courtyard on placeholder posters, each with date, venue and "From ₹…".
- [ ] Category chips filter (Comedy shows only Laugh Riot Night). **Today**, **This weekend** and a picked date filter by IST date; a day with nothing shows the empty message.
- [ ] An event page shows description, lineup, terms and dates grouped by day, each with "Open in Maps" and **Book**.
- [ ] **GA session:** steppers per ticket type with price "incl. GST 18% (₹…)". **+** stops at the per-order maximum. Pay → Review & pay shows the 10:00 countdown and the GST included; after paying, the ticket page shows **one QR per person**, labelled "Early Bird 1", "Early Bird 2".
- [ ] **Simulate a failed payment** on a GA hold: the error says your tickets are still held; another browser sees the remaining count unchanged. **Change tickets** (closing the window) returns them.
- [ ] **Seated session (The Glass Courtyard):** the seat map uses the layout's own categories and colours (Gold / Silver / Balcony) and says "Stage this way"; live updates work as for movies.
- [ ] **My account** lists movie and event bookings together, newest first, each tagged Movie or Event.

**Phone (Expo Go)**

- [ ] Home has **Movies | Events** chips. Events: category chips, Any day / Today / This weekend / the next 6 days, then the list.
- [ ] Event → date → GA steppers or the seat map (with category colours and a legend) → Review & pay → ticket with a QR per person. My Bookings shows both kinds.

**Partner panel (http://localhost:3001), KYC approved**

- [ ] **Venues & layouts:** add a venue of type *Event venue* with capacity 200. Add a layout with categories **Gold** and **Silver** (add/rename/recolour; max 8) and rows using them.
- [ ] Open the layout: rename Gold → "Gold Circle" and save; removing a category that seats use is refused.
- [ ] **Events → Create draft** → **Add session** (GA at the event venue, with a refund tier) → **Add ticket type** (GA quotas over the venue capacity are refused; the GST rate defaults to the category's) → **Submit for review**.
- [ ] Add a seated session on the layout: ticket types pick a seat category instead of a quota.
- [ ] Admin approves it (below): the event goes **Live** and shows on the website.
- [ ] Edit the live event's title: the panel says it's waiting for review; the website still shows the old title. After admin approval the website shows the new one. After a rejection, the panel shows the reason and the old title stays.
- [ ] Add a new session to the live event: it appears on the website straight away.
- [ ] Change a ticket type's price: bookings already held or paid keep the old price; a new hold uses the new one.
- [ ] Session page: sales per ticket type (sold / quota, revenue). **Download attendees (CSV)**: names and phones show only the last 4 characters.
- [ ] **Cancel session** with a reason: every customer's booking becomes Cancelled with a full refund (fee included) after a worker cycle.
- [ ] **Gate check-in:** pick the event venue. Scan an event ticket QR (move the session to today in SQL first): Valid, and the **Admitted today** counter shows `1/2`. Scanning at another venue says Wrong venue.

**Admin panel (http://localhost:3002)**

- [ ] **Review queue** lists new events and edits. An edit opens a side-by-side table with changed fields highlighted; approve and reject (reason required) work.
- [ ] **Events:** set a featured rank on a live event: it appears under **Featured** on the website's Events page.
- [ ] **Categories & GST:** change a category's default GST, add a category, deactivate a GST rate (it disappears from the partner's GST list; existing ticket types keep it).
- [ ] **Banners:** add an Events banner for Noida: it shows at the top of `/noida/events`.

## Phase 2B: restaurants and search

Setup: re-run the seed (it adds **Banyan Courtyard Kitchen**, free, and **Tidewater Grill**, ₹300 deposit per guest, in
Noida) and keep the worker running (it builds the slots; the seed also builds them once).

**Website (http://localhost:3000)**

- [ ] `/noida` shows **Movies | Events | Restaurants | Bus | Flights**, and a **Search** link. (With `FEATURE_BUS=false` in `services/api/.env`, Bus is greyed out too.)
- [ ] **Restaurants** lists both demo restaurants on placeholder photos with cuisines, cost for two, "Free reservation" or "Deposit ₹300/guest", and the next offer.
- [ ] Filters: a cuisine chip, **Pure veg**, **Under ₹… for two** and **Available tonight** (with a guest count) narrow the list; no match shows the empty message.
- [ ] Banyan Courtyard Kitchen: opening hours (today in bold), date chips for 7 days, guests, slot chips (an orange dot = offer; picking it shows the offer). Pick a time → **Reserve**: you land on the booking page, status Confirmed, "Table for 2", a QR and the BKS code, "Free reservation" instead of a payment block.
- [ ] Book 3 free tables, then try a 4th: "You can hold up to 3 upcoming free reservations. Cancel one to book another.". Cancel one from its booking page ("Cancel free until …"): the 4th now works.
- [ ] Tidewater Grill (pick a Friday/Saturday evening for the offer): **Reserve · pay ₹…** opens Review & pay with "Deposit (2 guests)", convenience fee and GST; pay (test) → Confirmed, and the payment block says the deposit is deducted from the bill. Cancel it: the refund follows the tiers (100% up to 24 h before).
- [ ] **Change table** on the payment screen gives the covers back (another browser sees the slot available again).
- [ ] **My account** lists the reservations with the movie and event bookings, tagged **Table**.
- [ ] **Search** (`/search?city=noida`): type "tidewater" → Restaurants group; "tidwater" (typo) still finds it; a movie or event title shows in its own group. "chai" shows only The Last Chai Stall (no fuzzy extras when the full text already found something). Open a result, come back: it is under **Recent searches** (on this browser only); **Clear** empties the list.

**Phone (Expo Go)**

- [ ] Home chips: Movies, Events, Restaurants, **Bus** and **Flights** (each opens its search).
- [ ] Restaurants: filter chips and the list → restaurant screen → date chips, guests −/+, slot chips, special request → Reserve (free goes straight to the booking with a QR; deposit goes to Review & pay).
- [ ] **Search** tab: results grouped Movies / Events / Restaurants; recent searches persist after closing the app; **Clear** works.
- [ ] My Bookings shows the reservation tagged **Table**; its screen says "Your table", "Table for N" and "Show this QR at the restaurant". With the worker running and a reservation more than 2 h ahead, the reminder push arrives 2 h before (dev build only).

**Partner panel (http://localhost:3001), KYC approved**

- [ ] **Venues & layouts:** add a venue of type *Restaurant*.
- [ ] **Restaurants → New restaurant** on that venue: fill in name, cuisines, opening hours, mode. A photo URL that isn't https, or a 9th photo, is refused.
- [ ] **Slot rules:** **Fill from opening hours**, save. Change a rule to end after closing time: **422** "… is outside the opening hours for … Slot rules must sit inside one opening period."
- [ ] **Submit for review** → admin approves → status **Live**; the restaurant appears on the website.
- [ ] Edit the live restaurant's name: "waiting for review"; the website and search still show the old name until the admin approves.
- [ ] **Overrides:** close tomorrow → its slots disappear on the website (after a worker cycle or straight away via the job); set covers for another date.
- [ ] Change the rules so a slot that already has a reservation is no longer made: the reservation and its slot stay in **Today** (marked retired), and nobody else can book it.
- [ ] **Today** view (open it in one tab, book from the website in another): within ~10 s the new reservation appears with an **"N new"** badge; **Mark as seen** clears it. The **worker** console shows the partner alerts (`DEV SMS/WhatsApp` and `DEV email` lines, plus `DEV PUSH` if a partner user has a device) for a new booking, and again for a cancellation and a refund (outbox kinds `partner_reservation_new` / `_cancelled` / `_refunded`).
- [ ] For a deposit reservation the row says "Guest paid ₹600 deposit; deduct ₹600 from the bill; you receive ₹570 after commission."
- [ ] **Arrived → Seated**, **Undo**; **No-show** (allowed from 15 minutes after the slot starts). Three no-shows in 90 days for one customer: that customer's next free reservation is refused (deposit ones still work).
- [ ] **Block** a slot (website stops offering it) and **Unblock**; **Cancel slot** with a reason: every reservation in it is cancelled, deposits refunded in full (fee included), and the partner gets cancellation alerts.
- [ ] **Gate check-in:** scan a reservation QR (or type its code): it shows "Table for N", the special request and **Seated** / **No-show** buttons.
- [ ] Sign in as gate staff: Restaurants lists the restaurants without edit links; **Today's reservations** works (mark guests) but settings, blocking and slot cancellation are hidden.

**Admin panel (http://localhost:3002)**

- [ ] Dashboard shows **Restaurants & edits awaiting review**; the restaurant review page shows the settings and, for an edit, the side-by-side diff. Approve / reject (reason required).
- [ ] **Restaurants:** suspend a live restaurant (reason required): it disappears from the website and search; unsuspend brings it back.
- [ ] **Cuisines:** add one, rename one, deactivate one (it disappears from the filters).

## Search: coming-soon movies

- [ ] Website `/search?city=noida`: type the title of a demo movie that is only in **Coming soon** on `/noida`: it appears in Movies, after any bookable match, with a **Coming soon** badge and "Releases …". Its page says "Coming soon. Releases …" and has no showtimes or booking button.
- [ ] Phone **Search** tab: the same movie shows the **Coming soon** badge; its screen has no booking button.

## Phase 3.0: production guards and providers

Run these in a PowerShell window in `services/api`; restore your `.env` afterwards.

- [ ] `$env:APP_ENV="staging"; go run ./cmd/api`: refuses to start and lists `SMS_PROVIDER=log` and `EMAIL_PROVIDER=log` (dev logger) with the other problems. `go run ./cmd/worker` refuses the same way.
- [ ] With `APP_ENV=staging`, `SMS_PROVIDER=msg91` but no `MSG91_AUTH_KEY`: refused ("SMS_PROVIDER=msg91 needs MSG91_AUTH_KEY and MSG91_OTP_TEMPLATE_ID"). `EMAIL_PROVIDER=resend` without `RESEND_API_KEY` or a valid `EMAIL_FROM`: refused too.
- [ ] `TRAVEL_PII_KEY=abc` (not 32 bytes): refused in any environment. Unset in staging: refused ("TRAVEL_PII_KEY is required outside dev").
- [ ] `$env:APP_ENV="staging"; go run ./cmd/seed`: "refusing to seed demo data: APP_ENV=\"staging\" (only dev)". With `APP_ENV=dev` and a non-local `DATABASE_URL` host: refused too. Then `Remove-Item Env:APP_ENV`.
- [ ] Back in dev: the worker console prints `DEV SMS/WhatsApp` and `DEV email` lines for a booking, as before.

## Phase 3A: bus (mock supplier)

Setup: `FEATURE_BUS` empty (on in dev), API and **worker** running. The mock supplier's operators and routes are invented;
the demo cities are Bengaluru, Chennai, Hyderabad, Mumbai, Pune, Goa, Mysuru, Coimbatore, Kochi, Mangaluru, Vijayawada,
Delhi, Jaipur and Ahmedabad. `PAYMENT_PROVIDER=fake` + `DEV_WEBHOOK_SIM=true` for the test payment button.

**Website (http://localhost:3000)**

- [ ] Home has **Book a bus**; `/bus` shows the From / To / date form (today to 60 days ahead) and popular routes.
- [ ] Bengaluru → Chennai tomorrow: 4–8 buses with operator, bus type, times, duration, rating, "From ₹…" and seats left. **AC**, **Sleeper** and a departure window narrow the list; picking both AC and Non-AC means "any"; each sort works.
- [ ] Same city twice: "Pick two different cities". Delhi → Kochi (over 1,500 km, the mock runs no buses): "No buses left on this day. Try another date."
- [ ] **View seats** on a sleeper: lower and upper decks, booked seats grey, women-only seats pink. A 7th seat: "You can book up to 6 seats at a time". Continue stays disabled until a boarding and a dropping point are picked.
- [ ] Travellers: the "exactly as on the traveller's photo ID" note; a women-only seat has Male disabled. A name with digits → the API's message (422) and you're back on Travellers. An ID type without a number → "give both … or neither".
- [ ] Review: fare (includes GST), **Convenience fee ₹49**, **GST on fee (18%) ₹8.82**, total, the note "The convenience fee and its GST are not refunded if you cancel…", and the operator's policy lines (one of three mock policies, e.g. "48 hours or more before departure: 10% of the fare", …, "Less than 4 hours before departure: not cancellable").
- [ ] Signed out, **Hold seats & pay** goes to login and back to the bus.
- [ ] **Hold seats & pay** → Review & pay ("Bus fare (2 seats)", fee, GST, the fee note) → **Pay (test)** → the booking page says **Issuing ticket** and refreshes itself; within a few seconds (worker) **Confirmed** with the operator **PNR**, ticket number, boarding and dropping point, travellers with ID shown as `Passport ••••1234` only, and the payment block with the fee note and policy. No QR code. The worker console shows the confirmation SMS (`DEV SMS/WhatsApp`) and push.
- [ ] Another browser, same bus: those seats are now grey.
- [ ] **Change seats** on the payment screen releases the hold.
- [ ] **Cancel ticket** on a confirmed ticket: "Cancel and get ₹… back … The operator's cancellation charge and the convenience fee aren't refunded." → refund = fare − the policy charge; the operator's charge shows in the payment block.
- [ ] **My account** lists the bus booking tagged **Bus** ("Bengaluru → Chennai", operator, boarding point).
- [ ] With `FEATURE_BUS=false` (restart the API): `/bus` is a 404, the Bus tab says "Coming soon", and the home page has no bus button.

**Phone (Expo Go)**

- [ ] Home → **Bus**: pick From and To in the city list (⇅ swaps), a date chip, **Search buses**; filter and sort chips work; a sold-out bus can't be opened.
- [ ] Trip screen: decks, women-only seats, points, then Travellers (name, age, gender chips, optional ID chips + number), Review (fee + GST, note, policy), **Hold seats & pay** → Review & pay → **Pay (test)** → "Your bus ticket" shows **Issuing ticket**, then the PNR.
- [ ] My Bookings shows it tagged **Bus**; **Cancel ticket** asks first and shows the refund.

**Admin panel (http://localhost:3002) → Travel**

- [ ] **Orders:** counts per status; filter by status; find by booking code.
- [ ] An order: supplier (trip id, block key, ticket number, PNR, attempts, checks), money (fare, fare GST with `liable: undetermined`, fee, supplier wallet debit), travellers with masked IDs only, and the supplier calls.
- [ ] **Supplier wallet:** balance ₹2,00,000 (mock), minimum ₹5,000, ledger with one debit per ticket. **Record a top-up** (amount + note) adds a ledger row.
- [ ] **Fees:** change bus to ₹59 per traveller: the website's review screen shows "Convenience fee (₹59 per traveller)" for new bookings; an existing booking keeps its fee. Put it back to ₹49 per booking.
- [ ] **Reconciliation → Run now** adds a run (checked / changed / errors) and lists recent supplier calls.
- [ ] Set `BUS_GST_LIABILITY=company=operator,non_company=platform,unknown=platform` and restart: new tickets show "of which GST 5%" in the payment block; without it customers never see the fare GST.
- [ ] Crash recovery and the 90-day purge are covered by the automated tests below (`bus_test.go`).

**Supplier faults and ops alerts**

Set `DEV_FAULT_INJECTION=true` (dev on a local machine only; the API refuses to start with it anywhere else) and restart the API
**and** the worker. Then `POST /api/v1/dev/bus/faults` with a signed-in user's bearer token. Each call replaces the faults; `{}` clears them.

- [ ] `{"fare_bump_paise":1500}`: **Hold seats & pay** shows the new total and asks you to accept it.
- [ ] `{"confirm":"reject"}`: after paying, the booking is cancelled and everything is refunded, fee included.
- [ ] `{"confirm":"unknown_after"}`: "Issuing ticket", then the PNR after the first status check (30 s).
- [ ] `{"confirm":"unknown_after","status_error":true}`: after 6 checks (about 40 minutes) the order needs attention. Admin → **Alerts** lists it, the menu shows a red count and the worker console prints the SMS, email and push. A reminder goes out after 30 more minutes. **Resolve** (confirm or refund) closes the alert.
- [ ] Refund that order, clear the faults, then **Reconciliation → Run now**: a "Reconciliation mismatch" alert says the supplier still has a live ticket. It closes only with **Mark resolved** and a note.
- [ ] `{"operator_cancel_booking_id":"<id>"}` (your own booking), then **Run now**: full refund; the ticket's PNR says "not valid for travel"; the alert is under **Show closed too**.
- [ ] `{"balance_paise":100000}`: a new booking is refused before payment and a low-wallet alert opens. **Record a top-up** closes it.

## Phase 3B: flights (mock supplier)

Setup: `FEATURE_FLIGHTS` empty (on in dev), API and **worker** running, `PAYMENT_PROVIDER=fake` + `DEV_WEBHOOK_SIM=true`. Airlines and
flights are invented; airports are real.

**Website (http://localhost:3000)**

- [ ] Home has **Book a flight**; `/flights` shows the search form and popular routes. Typing "bang", "blr" or "bombay" in From finds the airport; arrow keys and Enter pick it; ⇄ swaps.
- [ ] 10 seats → "You can book up to 9 seats at a time". 1 adult + 2 infants → "Each infant needs an adult". Same airport twice → "Pick two different airports".
- [ ] Delhi → Mumbai next week, 2 adults + 1 child + 1 infant: flights with times, duration, stops, terminals and three fares each, prices for all travellers. **Non-stop**, **Refundable**, airline and departure filters narrow the list; each sort works.
- [ ] **Choose** → Travellers: names are "exactly as on the photo ID"; only the child and the infant need a date of birth. A wrong age, digits in a name or two identical names are refused with a clear message.
- [ ] Review: fare breakdown adds up to the air fare; **Convenience fee (₹199 per traveller)** + 18% GST; the note; the airline's rules, ending with "Airport fees and other statutory charges are always refunded…". A fare the airline can't hold says so, with 10 minutes to pay a difference.
- [ ] Signed out, **Continue to pay** goes to login and back.
- [ ] Pay (test) → **Issuing ticket** → **Confirmed** with the airline PNR and a ticket number per traveller. No date of birth anywhere on the page.
- [ ] **Cancel ticket** shows the refund line by line; airport fees come back in full even on a Lite (non-refundable) fare; the convenience fee is kept. Afterwards the ticket shows the refund and the date it must arrive by.
- [ ] `FEATURE_FLIGHTS=false`: `/flights` is a 404 and the tab says "Coming soon".

**Phone (Expo Go):** Home → **Flights**: airport search, date chips or a typed date, traveller counters, cabin, results, then Travellers → Review → pay → "Your flight ticket". A fare rise shows the same pay / decline card as the website.

**Admin → Travel:** the Buses / Flights filter; a flight order (offer, hold, PNR, fare breakdown, schedule changes, refund breakdown, travellers without dates of birth, supplier calls); **Supplier wallet → Flight supplier** has its own balance, ledger and top-ups.

**Faults:** `POST /api/v1/dev/flights/faults` with `DEV_FAULT_INJECTION=true`; each call replaces the faults, `{}` clears them. Choose a fare that says it can't be held for the two fare cases.

- [ ] Before paying, `{"fare_bump_paise":50000}`: after payment the booking page says **The airline raised this fare** with a countdown. **Pay … more** → ticketed at the new fare. Repeat with **Decline and refund me** → everything refunded, fee included. Repeat and wait 10 minutes → the same.
- [ ] `{"fare_bump_paise":-50000}`: ticketed at the lower fare and the difference is refunded.
- [ ] `{"ticket":"reject"}`: full refund. `{"ticket":"unknown_after"}`: "Issuing ticket", then the PNR after the status check.
- [ ] `{"booking_id":"<id>","shift_minutes":30}`, then admin → **Reconciliation → Run now**: the ticket shows old and new times and an SMS/push is sent, but the normal refund rules stay. `shift_minutes: 180`: the full refund is offered as well. `30` with `"airline_free_cancel":true`: the full refund is offered too.
- [ ] `{"booking_id":"<id>","airline_cancel":true}`, then **Run now**: full refund. `"no_show":true` (after departure): only airport fees and statutory charges are refunded.

## End to end on real devices: Razorpay test keys, cloudflared, EAS dev build, webcam gate, push

The whole flow with real pieces: your phone runs the development build, pays with Razorpay **test** keys, receives
push, and shows its seat QRs to your laptop's webcam on the partner gate page. No real money moves.

You need: your Razorpay account in **Test Mode**, an Expo account, a Firebase project (for Android push), an
Android phone on the **same Wi-Fi** as the laptop, and the laptop's webcam. All commands are PowerShell from
`C:\dev\bookmyseat` (capital C) unless noted.

### A. Tunnel and API

- [ ] `docker compose up -d --wait`, then in `services\api`: `go run ./cmd/migrate up` (applies migration 000004, per-seat tickets) and `go run ./cmd/seed`.
- [ ] Terminal 1: `cloudflared tunnel --url http://localhost:8090`. Copy the `https://<random-words>.trycloudflare.com` URL; call it `<TUNNEL>`. Keep the terminal open. The URL changes on every restart, and then B3, C2 and C3 must be updated.
- [ ] Open `<TUNNEL>/readyz` in the phone's browser: `{"status":"ready"}`.

### B. Razorpay test keys

1. - [ ] Razorpay Dashboard → switch on **Test Mode** (top bar) → Account & Settings → API Keys → **Generate Test Key**. Copy the Key Id (`rzp_test_…`) and the Key Secret (shown once). Under Payment Capture, check that capture is **automatic**.
2. - [ ] `services\api\.env` (edit in VS Code, not `Set-Content`, see README "Encoding gotcha"):
   ```
   APP_ENV=dev
   PAYMENT_PROVIDER=razorpay
   RAZORPAY_KEY_ID=rzp_test_xxxxxxxxxxxxxx
   RAZORPAY_KEY_SECRET=<key secret>
   RAZORPAY_WEBHOOK_SECRET=<a long random string, the same one as in step 3>
   DEV_WEBHOOK_SIM=false
   RAZORPAY_ROUTE_ENABLED=false
   PUSH_PROVIDER=expo
   ```
3. - [ ] Dashboard (still Test Mode) → Account & Settings → Webhooks → **Add New Webhook**:
   - Webhook URL: `<TUNNEL>/api/v1/webhooks/razorpay`
   - Secret: the same string as `RAZORPAY_WEBHOOK_SECRET`
   - Active events: `payment.captured`, `payment.failed`, `order.paid`, `refund.processed`, `refund.failed`
   - Save. If it asks for an OTP in test mode, it's `754081`.
4. - [ ] Terminal 2: `cd services\api; go run ./cmd/api`. Terminal 3: `cd services\api; go run ./cmd/worker`. The worker sends push, refunds and reminders, so keep it running throughout.
5. - [ ] Quick check on the website (`npm run dev:web`, http://localhost:3000): book 1 seat → Razorpay Checkout opens in test mode → pay with UPI id `success@razorpay` → ticket Confirmed with one QR. Dashboard → Webhooks → your webhook → recent deliveries show **200**.

### C. EAS development build on your phone (once; again only when native config changes)

1. - [ ] `npm i -g eas-cli`, then `eas login`, then `cd C:\dev\bookmyseat\apps\user-app; eas init`. Copy the project id it prints. It can't write the id into `app.config.ts`, which reads it from `EAS_PROJECT_ID`.
2. - [ ] `apps\user-app\eas.json` → `build.development.env`: set `"EXPO_PUBLIC_API_URL": "<TUNNEL>"` and add `"EAS_PROJECT_ID": "<project id>"`. In `apps\user-app\.env` set the same two values.
3. - [ ] **Android push (FCM):** Firebase console → new project → add an Android app with package `com.bookmyseat.app` → download `google-services.json` into `apps\user-app\`. Then Project settings → Service accounts → **Generate new private key**. Then `eas credentials` → Android → development → Google Service Account → **FCM V1** → upload that JSON.
4. - [ ] Build. The repo has no commits, so EAS must not use git:
   ```powershell
   cd C:\dev\bookmyseat\apps\user-app
   $env:EAS_NO_VCS = "1"; $env:EAS_PROJECT_ID = "<project id>"
   eas build --profile development --platform android
   ```
   This uploads the repo root (including `packages\*`, skipping everything in `.gitignore`). When it finishes, open the link it prints on the phone and install the APK.
5. - [ ] Terminal 4: `cd C:\dev\bookmyseat\apps\user-app; npx expo start --dev-client`. Open the installed app: it finds Metro on the same Wi-Fi (or scan the QR Metro prints). If the phone can't reach the laptop, use `npx expo start --dev-client --tunnel` instead. JS changes and `.env` changes need only a Metro restart, not a rebuild.

### D. Book and pay on the phone

- [ ] Onboarding → city **Noida** → log in with your number (OTP in the API console, Terminal 2). Allow notifications when asked.
- [ ] psql check that the device registered: `docker compose exec postgres psql -U bookmyseat -d bookmyseat -c "SELECT platform, left(expo_push_token, 30), last_seen_at FROM user_devices;"` shows one `android` row.
- [ ] Pick a movie and a showtime **today** (see "Move a show" below), then **3 seats** → Continue → Review & pay → **Pay**. Razorpay Checkout opens (the native module, not the test button) → UPI `success@razorpay` or a Razorpay test card → you land on the ticket: **Confirmed**, BKS code, **3 QR codes, one per seat**, each labelled with its seat.
- [ ] **Add to calendar** opens the phone's calendar screen pre-filled with the movie, venue and times.
- [ ] Try a failed payment once: Checkout → UPI `failure@razorpay` → "payment failed" message; the seats stay held until the timer ends.

**Move a show to today** (the gate only admits today's shows; cancelling needs the show more than 2 hours away):
`docker compose exec postgres psql -U bookmyseat -d bookmyseat -c "UPDATE shows SET starts_at = now() + interval '30 minutes', ends_at = now() + interval '3 hours' WHERE id = '<show id from the URL>';"`

### E. Push notifications

- [ ] Right after paying, put the app in the background: a **"Booking confirmed: <movie>"** notification arrives within ~5 s (the worker sends every 5 s). Tap it → the ticket opens.
- [ ] psql: `SELECT kind, channel, status, last_error FROM notifications ORDER BY id DESC LIMIT 6;` shows `booking_confirmed / push / sent` (and `sms / sent`, printed in the worker console).
- [ ] **Reminder 2 hours before:** book a show starting in ~2h 10m → about 10 minutes later "<movie> starts in 2 hours" arrives. To test right away: `UPDATE notifications SET send_after = now() WHERE kind = 'show_reminder' AND status = 'pending';`.
- [ ] Log out on the phone (this removes the device), then book on the website with the same number: **no** push to the phone. Log back in before continuing.

### F. Webcam at the partner gate scans the phone's QR

- [ ] Terminal 5: `npm run dev:partner`. On the laptop open **http://localhost:3001** (localhost counts as a secure origin, so the webcam works without a tunnel) → sign in with `SEED_PARTNER_PHONE` → Demo Cinemas → **Gate check-in**.
- [ ] "This gate is at" → the venue of your booking (Noida: **Demo Cinemas: Sector 18 Galleria**). **Scan QR with camera** → allow the camera.
- [ ] Turn the phone's brightness up, open the ticket, and hold **seat 1's QR** about 15–25 cm from the webcam → green **Valid**, "Admit 1 · Seat A1". Each 45×45 QR should read in about a second.
- [ ] Hold the same QR again → amber **Seat A1 already used at <time>**. On the phone, go back and reopen the ticket → seat A1 shows "Scanned at <time>"; the others are still valid.
- [ ] **Typed code with confirm:** type the BKS code → **Confirm admission** panel, "Admit 2 · A2, A3". Before tapping Confirm, scan seat A2's QR → green "Admit 1 · Seat A2". Now tap **Confirm** → green "Admit 1 · A3 (A2 already scanned)". Nobody is admitted twice.
- [ ] Switch "This gate is at" to another venue and scan any seat QR of a new booking → red **Wrong venue**.
- [ ] A screenshot of a QR from a booking you then cancel → red **Invalid**, "This booking was cancelled".

### G. Cancel and refund through Razorpay

- [ ] Book 1 seat on a show **more than 2 hours away** (or move it with `now() + interval '1 day'`) → Cancel booking → confirm. The refund is the ticket price; the convenience fee isn't refunded.
- [ ] Push: **"Booking cancelled"**, then **"Refund processed: ₹…"** once Razorpay's `refund.processed` webhook arrives through the tunnel (or immediately if Razorpay processes it synchronously). The ticket shows **Refunded**.
- [ ] Razorpay Dashboard (Test Mode) → Transactions → Refunds lists it. Webhooks → deliveries all **200**.
- [ ] The cancelled booking's seat QRs disappear from the ticket, and an old screenshot of one is refused at the gate (F, last step).

### When something doesn't work

- Phone shows "Can't reach the server": `<TUNNEL>` changed. Update `apps\user-app\.env` and restart Metro; update the Razorpay webhook URL.
- "Razorpay needs the development build": you opened the project in Expo Go instead of the installed dev build.
- No push: `user_devices` is empty (notification permission denied, or no `google-services.json` / FCM V1 key when the build was made, then rebuild), or the worker isn't running. `notifications.last_error` says which.
- Camera says "needs https or localhost": open the partner panel at `http://localhost:3001`, not by IP address.
- Booking stays "Confirming your payment…": Payment Capture is set to manual in the Razorpay Dashboard; switch it to automatic.

## API (automated)

`powershell -ExecutionPolicy Bypass -File scripts\test-api.ps1` should print `ok` for `internal/auth`, `internal/brand`, `internal/inventory`, `internal/payments/razorpay`, `internal/pricing`, `internal/tickets` and `internal/server`. The server package includes the booking, refund, Route, settlement, SSE, per-seat QR check-in (including 8 gates scanning one seat at once) and typed-code confirm integration tests. Phase 2 adds `internal/config` (startup guard), `internal/kyc` (encryption round trip, PAN/GSTIN/IFSC validation) and, in `internal/server`:

- `kyc_test.go`: owner-only KYC and bank routes; no full PAN or account number in any API response, the audit log, notifications or jobs; reject with reason; bank change → payouts on hold → settlement run skips the partner → admin re-verifies → next run settles and releases (and every kind of bank change holds again).
- `events_test.go`: publish blocked before KYC and admin approval; city listing filters; published edits never visible on public endpoints until approved (reject keeps the old text); GA concurrency (50 buyers, last 5 tickets → exactly 5 sold); sale window and per-order max; reservation kept on payment failure, released on window close and on expiry; late payment re-reserves or refunds; session cancel refunds everyone in full; IDOR across partners; GST split per ticket type (0/18/40%); price and GST edits only affect new holds; seated sessions on custom layout categories (DB-enforced seat categories, category-in-use protection); seated-session live stream; event tickets at the gate with the admitted/total counter; attendee CSV masking; mixed My Bookings order.
- `restaurants_test.go` (Phase 2B): restaurant can't go live before KYC and admin approval, suspend/unsuspend; pending revisions never searchable or public until approved (restaurants and events); search ranking, typo tolerance and city scope; slot rules outside opening hours → 422, overrides can close a day but not add slots; materialisation idempotent and never deletes or shrinks reserved slots; concurrent reservations never overbook (free and deposit); free limit of 3 upcoming and the 30-minute cancel cut-off; no-show marking and the 3-in-90-days block (free only); deposit refunds by tier with partner alerts; late deposit payment and slot cancellation refunds; partner Today view with "new since last seen", partner notifications for FREE and DEPOSIT bookings and for cancellations, reservations in My Bookings; reservations at the gate (Seated / No-show); IDOR across partners.
- `TestSearchTypoMatchesOnlyWhenFullTextFindsNothing`: the search tuning cases (chai/chaat, court/corner, hotel/house, biriyani, panir, papr lanturn).
- Search quality check (manual, 2026-12-24): 36 queries (exact, typo, partial, Hindi spellings such as biryani/biriyani/biriani, and negatives) on the demo data plus five invented test restaurants. Trigram threshold 0.3: 20 ok, 11 with false positives. Threshold 0.4 with "typo matches only when full text finds nothing": 27 ok, no unrelated false positives. The four remaining extra results share a whole word ("Momo Bowl Express" for "monson express") or are genuinely ambiguous ("chat"). The five misses are coming-soon movies (not searchable by design) and description-only spelling variants ("dosai", "golgappa").
- Unit tests: `internal/restaurants` (hours validation, rules inside hours, slot planning, the partner money note) and `internal/search` (query normalisation, prefix query).
- `TestSearchComingSoonMovies` (restaurants_test.go): a movie releasing later is found (typos too), ranked after bookable movies and flagged `coming_soon` with its release date; its page has no showtimes; a released movie with no shows in the city and an archived movie are not returned; the city scope still applies.

Phase 3.0:

- `internal/config`: `TestDevFallbacksOnlyOnLocalMachine` (the fallback table now includes the SMS and email dev loggers, the derived travel key, the mock bus and flight suppliers and fault injection), `TestFaultInjectionOnlyInDev`, `TestDevLoggersOnlyInDevOrTest`, `TestMessagingProviderSettings` (MSG91 / Resend settings required), `TestTravelPIIKeyRules` (32 bytes, required outside dev), `TestSeedAllowed` (APP_ENV=dev and a local database only), `TestBusSettings`.
- `internal/messaging` (against local stub servers, no real account): MSG91 OTP API request, the kind's Flow template and variables, error classification (permanent vs retryable), Resend request with the idempotency key, `FromConfig`.

Phase 3A:

- `internal/travel`: fee per booking / per traveller with 18% GST, fare GST and liability by operator entity, passenger name and ID validation, the ID box bound to the passenger row (a sealed number can't be moved to another passenger), policy charges by hours before departure.
- `internal/travel/bus`: `TestContractMock` runs the supplier contract suite (`bustest.Run`: search, layout, block, fare re-quote, sold-out, confirm, idempotent status, unknown outcomes, cancel quote and cancel, operator cancellation, balance) against the mock. `TestContractSandbox` runs the same suite against a real supplier sandbox when `BUS_CONTRACT_PROVIDER` is set (skipped until Phase 3A.2).
- `internal/server/alerts_test.go`: ops alerts (each admin on the channels they have, one message per issue, one reminder after 30 minutes, short DLT variables, closing by themselves or by an admin with a note), the low wallet, reconciliation mismatches, a confirmed ticket the supplier lost, late supplier answers, and the fault switch (404 when off).
- `internal/server/bus_test.go`: feature flag off (404s, `/features`); search and trip; book → pay → `processing` → ticketed with the PNR (no gate QR), the wallet debit, the confirmation message with the PNR, masked IDs in customer and admin responses; fare changes (stale fare and a supplier re-quote, which the customer can then accept), seat contention between two customers, validation (names, IDs, women-only seats, points, max seats); hold expiry releases the order and a late payment is refunded; a refused ticket refunds everything including the fee; an unknown outcome is checked (never re-confirmed) and ends in needs attention, then admin resolve; a worker crash after the supplier call never tickets twice; reconciliation (operator cancellation refunded in full, stuck orders settled); customer cancellation (refund = fare − charge, fee kept, inside the last tier refused with `not_cancellable`); low wallet takes no payment; fee settings and the GST liability switch; passenger data purged 90 days after arrival.

Phase 3B:

- `internal/travel/flight`: `TestContractMock` runs the supplier contract suite (`flighttest.Run`); refund rules (charge cap, statutory charges, GST split), working days.
- `internal/server/flights_test.go`: feature flag; search and party rules; book → pay → ticketed with the wallet debit; passenger rules (names, titles, ages, sealed dates of birth); hold refusals; the fare falling and rising before ticketing (paid, declined, lapsed, risen twice); refused and unknown ticketing; cancellation with the refund breakdown; schedule changes (told about every one, full refund from 2 hours or the airline's policy); airline cancellation and no-show; refund deadline alerts; the 90-day purge.

Set `$env:TEST_LOG = "1"` to see the API's log lines while a test runs.
