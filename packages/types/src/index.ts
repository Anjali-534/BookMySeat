// Shared API types generated from services/api/api/openapi.yaml.
// Regenerate with: npm run gen:types   (or scripts/gen.ps1)
import createClient, { type ClientOptions, type Middleware } from "openapi-fetch";
import type { components, paths } from "./api";

export type { paths, components, Middleware };
export type Schemas = components["schemas"];

export type User = Schemas["User"];
export type Session = Schemas["Session"];
export type City = Schemas["City"];
export type Membership = Schemas["Membership"];
export type Partner = Schemas["Partner"];
export type PartnerSummary = Schemas["PartnerSummary"];
export type PartnerRole = Schemas["PartnerRole"];
export type ApiErrorBody = Schemas["Error"];
export type Movie = Schemas["Movie"];
export type Showtime = Schemas["Showtime"];
export type VenueShows = Schemas["VenueShows"];
export type ShowDetail = Schemas["ShowDetail"];
export type Price = Schemas["Price"];
export type MapSeat = Schemas["MapSeat"];
export type SeatCategory = Schemas["SeatCategory"];
export type SeatStatus = Schemas["SeatStatus"];
export type Checkout = Schemas["Checkout"];
export type Booking = Schemas["Booking"];
export type BookingSummary = Schemas["BookingSummary"];
export type BookingStatus = Schemas["BookingStatus"];
export type Refund = Schemas["Refund"];
export type Venue = Schemas["Venue"];
export type Screen = Schemas["Screen"];
export type RowSpec = Schemas["RowSpec"];
export type PartnerShow = Schemas["PartnerShow"];
export type PartnerBooking = Schemas["PartnerBooking"];
export type Settlement = Schemas["Settlement"];
export type GSTLine = Schemas["GSTLine"];
export type ScanResult = Schemas["ScanResult"];
export type Vertical = Schemas["Vertical"];
export type LayoutCategory = Schemas["LayoutCategory"];
export type EventCategory = Schemas["EventCategory"];
export type GSTRate = Schemas["GSTRate"];
export type LineupEntry = Schemas["LineupEntry"];
export type EventContent = Schemas["EventContent"];
export type EventStatus = Schemas["EventStatus"];
export type PartnerEvent = Schemas["PartnerEvent"];
export type PartnerEventRow = Schemas["PartnerEventRow"];
export type PartnerEventDetail = Schemas["PartnerEventDetail"];
export type EventRevision = Schemas["EventRevision"];
export type PolicyTier = Schemas["PolicyTier"];
export type CancellationPolicy = Schemas["CancellationPolicy"];
export type PartnerSession = Schemas["PartnerSession"];
export type TicketType = Schemas["TicketType"];
export type TicketTypeInput = Schemas["TicketTypeInput"];
export type CityEvent = Schemas["CityEvent"];
export type FeaturedEvent = Schemas["FeaturedEvent"];
export type Banner = Schemas["Banner"];
export type BannerInput = Schemas["BannerInput"];
export type PublicEvent = Schemas["PublicEvent"];
export type PublicSession = Schemas["PublicSession"];
export type PublicTicketType = Schemas["PublicTicketType"];
export type SessionDetail = Schemas["SessionDetail"];
export type KYC = Schemas["KYC"];
export type BankAccount = Schemas["BankAccount"];
export type Payout = Schemas["Payout"];
export type KYCBundle = Schemas["KYCBundle"];
export type ReviewQueueItem = Schemas["ReviewQueueItem"];
export type AdmissionCount = Schemas["AdmissionCount"];
// Restaurants & search (Phase 2B)
export type BookingReservation = Schemas["BookingReservation"];
export type ReservationMode = Schemas["ReservationMode"];
export type ReservationStatus = Schemas["ReservationStatus"];
export type RestaurantStatus = Schemas["RestaurantStatus"];
export type Cuisine = Schemas["Cuisine"];
export type OpeningPeriod = Schemas["OpeningPeriod"];
export type OpeningHours = Schemas["OpeningHours"];
export type RestaurantContent = Schemas["RestaurantContent"];
export type RestaurantSettings = Schemas["RestaurantSettings"];
export type RestaurantInput = Schemas["RestaurantInput"];
export type PartnerRestaurant = Schemas["PartnerRestaurant"];
export type PartnerRestaurantRow = Schemas["PartnerRestaurantRow"];
export type PartnerRestaurantDetail = Schemas["PartnerRestaurantDetail"];
export type RestaurantRevision = Schemas["RestaurantRevision"];
export type SlotRule = Schemas["SlotRule"];
export type SlotOverride = Schemas["SlotOverride"];
export type PartnerSlot = Schemas["PartnerSlot"];
export type PartnerReservation = Schemas["PartnerReservation"];
export type ReservationSlot = Schemas["ReservationSlot"];
export type ReservationDay = Schemas["ReservationDay"];
export type CityRestaurant = Schemas["CityRestaurant"];
export type PublicRestaurant = Schemas["PublicRestaurant"];
export type PublicSlot = Schemas["PublicSlot"];
export type PublicSlots = Schemas["PublicSlots"];
export type DepositQuote = Schemas["DepositQuote"];
export type SearchResults = Schemas["SearchResults"];
export type SearchMovie = Schemas["SearchMovie"];
export type SearchEvent = Schemas["SearchEvent"];
export type SearchRestaurant = Schemas["SearchRestaurant"];
export type RestaurantReviewItem = Schemas["RestaurantReviewItem"];
export type Features = Schemas["Features"];
export type BusCity = Schemas["BusCity"];
export type BusPoint = Schemas["BusPoint"];
export type BusPolicyTier = Schemas["BusPolicyTier"];
export type BusTrip = Schemas["BusTrip"];
export type BusSeat = Schemas["BusSeat"];
export type BusLayout = Schemas["BusLayout"];
export type TravelFee = Schemas["TravelFee"];
export type TravelFeeSetting = Schemas["TravelFeeSetting"];
export type OpsAlert = Schemas["OpsAlert"];
export type BusTripResponse = Schemas["BusTripResponse"];
export type BusPassengerInput = Schemas["BusPassengerInput"];
export type BusHoldInput = Schemas["BusHoldInput"];
export type BusPassenger = Schemas["BusPassenger"];
export type FareGST = Schemas["FareGST"];
export type TravelOrderStatus = Schemas["TravelOrderStatus"];
export type BusBooking = Schemas["BusBooking"];
export type TravelCall = Schemas["TravelCall"];
export type AdminTravelOrderRow = Schemas["AdminTravelOrderRow"];
export type AdminTravelOrder = Schemas["AdminTravelOrder"];
export type WalletEntry = Schemas["WalletEntry"];
export type AdminWallet = Schemas["AdminWallet"];
export type ReconNote = Schemas["ReconNote"];
export type ReconRun = Schemas["ReconRun"];
export type Airport = Schemas["Airport"];
export type FlightCabin = Schemas["FlightCabin"];
export type FlightPaxType = Schemas["FlightPaxType"];
export type FlightSegment = Schemas["FlightSegment"];
export type FlightFare = Schemas["FlightFare"];
export type FlightRules = Schemas["FlightRules"];
export type FlightOffer = Schemas["FlightOffer"];
export type FlightOfferResponse = Schemas["FlightOfferResponse"];
export type FlightSearchResponse = Schemas["FlightSearchResponse"];
export type FlightPassengerInput = Schemas["FlightPassengerInput"];
export type FlightRefund = Schemas["FlightRefund"];
export type FlightFareChange = Schemas["FlightFareChange"];
export type FlightBooking = Schemas["FlightBooking"];
export type AdminFlightOrder = Schemas["AdminFlightOrder"];

/** "18%" from basis points. */
export const gstRateLabel = (bps: number) => `${bps / 100}%`;

/** A message on the seat SSE stream (exactly these two fields). */
export type SeatEvent = { seat_id: string; status: SeatStatus };

/** Fallback names for the movie categories; layouts send their own names (LayoutCategory). */
export const SEAT_CATEGORY_LABELS: Record<string, string> = {
  classic: "Classic",
  premium: "Premium",
  recliner: "Recliner",
};

/** Fallback colours for the movie categories (same as the API's defaults). */
export const DEFAULT_CATEGORY_COLOURS: Record<string, string> = {
  classic: "#16a34a",
  premium: "#2563eb",
  recliner: "#d97706",
};

/** Display name of a seat category: the layout's own name, else the fallback. */
export function categoryName(id: string, cats?: readonly LayoutCategory[]): string {
  return cats?.find((c) => c.id === id)?.name ?? SEAT_CATEGORY_LABELS[id] ?? id;
}

/** "Hindi · 16+ · 2h 0m" style rating for events: "16+" or "All ages". */
export function ageLabel(age: number): string {
  return age > 0 ? `${age}+` : "All ages";
}

/** Max 8 categories per layout (matches the API). */
export const MAX_LAYOUT_CATEGORIES = 8;

const IST = "Asia/Kolkata";

/** "Fri, 14 Nov" in IST. */
export function formatShowDate(iso: string): string {
  return new Intl.DateTimeFormat("en-IN", { timeZone: IST, weekday: "short", day: "numeric", month: "short" }).format(new Date(iso));
}

/** "9:15 PM" in IST. */
export function formatShowTime(iso: string): string {
  return new Intl.DateTimeFormat("en-IN", { timeZone: IST, hour: "numeric", minute: "2-digit", hour12: true })
    .format(new Date(iso))
    .toUpperCase();
}

/** A YYYY-MM-DD date (no time zone) as "Fri, 14 Nov". */
export function formatDateOnly(ymd: string): string {
  const [y = 1970, m = 1, d = 1] = ymd.slice(0, 10).split("-").map(Number);
  return new Intl.DateTimeFormat("en-IN", { timeZone: "UTC", weekday: "short", day: "numeric", month: "short" }).format(
    new Date(Date.UTC(y, m - 1, d)),
  );
}

/** Today's date in IST as YYYY-MM-DD. */
export function todayIST(now: Date = new Date()): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone: IST, year: "numeric", month: "2-digit", day: "2-digit" }).format(now);
}

/** True when a YYYY-MM-DD release date is still ahead (the movie is "coming soon"). */
export function isComingSoon(releaseDate: string, now: Date = new Date()): boolean {
  return releaseDate.slice(0, 10) > todayIST(now);
}

export function formatDuration(min: number): string {
  const h = Math.floor(min / 60);
  const m = min % 60;
  return h ? `${h}h ${m}m` : `${m}m`;
}

/**
 * Placeholder poster colours for a movie without poster_url. Derived from
 * the slug so the same movie always gets the same artwork on web and mobile.
 */
export function posterColors(slug: string): [string, string] {
  // FNV-1a, then the golden angle so neighbouring hashes land far apart on the colour wheel.
  let h = 0x811c9dc5;
  for (let i = 0; i < slug.length; i++) h = Math.imul(h ^ slug.charCodeAt(i), 0x01000193) >>> 0;
  const hue = Math.round((h % 1000) * 137.508) % 360;
  return [`hsl(${hue} 70% 42%)`, `hsl(${(hue + 40) % 360} 75% 22%)`];
}

/** Opening-hours keys, indexed by weekday (0 = Sunday), as the API stores them. */
export const WEEKDAY_KEYS = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"] as const;
export const WEEKDAY_NAMES = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"] as const;

/** Minutes after midnight → "19:30" (1440 → "24:00"). */
export function clockLabel(min: number): string {
  return `${String(Math.floor(min / 60)).padStart(2, "0")}:${String(min % 60).padStart(2, "0")}`;
}

/** "19:30" → 1170; null when not HH:MM (24:00 allowed). */
export function parseClock(s: string): number | null {
  const m = /^(\d{1,2}):(\d{2})$/.exec(s.trim());
  if (!m) return null;
  const v = Number(m[1]) * 60 + Number(m[2]);
  return Number(m[2]) < 60 && v <= 1440 ? v : null;
}

/** Today's date in IST as YYYY-MM-DD (restaurant days are IST days). */
export function istToday(offsetDays = 0): string {
  const d = new Date(Date.now() + offsetDays * 86_400_000);
  return new Intl.DateTimeFormat("en-CA", { timeZone: IST, year: "numeric", month: "2-digit", day: "2-digit" }).format(d);
}

export const RESERVATION_STATUS_LABELS: Record<ReservationStatus, string> = {
  booked: "Booked",
  arrived: "Arrived",
  seated: "Seated",
  no_show: "No-show",
};

/** 30 → "30 minutes", 120 → "2 hours", 90 → "90 minutes". */
export function minutesLabel(m: number): string {
  if (m >= 60 && m % 60 === 0) return `${m / 60} hour${m === 60 ? "" : "s"}`;
  return `${m} minute${m === 1 ? "" : "s"}`;
}

/** "Table for 2" (matches the API's booking line). */
export const tableLabel = (n: number) => `Table for ${n}`;

/**
 * The verticals on the home screen. Bus and Flights are behind feature flags
 * (GET /api/v1/features): use verticalReady() to decide whether to link them.
 */
export const HOME_VERTICALS = [
  { key: "movies", label: "Movies", ready: true },
  { key: "events", label: "Events", ready: true },
  { key: "restaurants", label: "Restaurants", ready: true },
  { key: "bus", label: "Bus", ready: false },
  { key: "flights", label: "Flights", ready: false },
] as const;

/** True when a home vertical can be opened: always for the ready ones, by flag for Bus / Flights. */
export function verticalReady(v: (typeof HOME_VERTICALS)[number], features?: Features | null): boolean {
  if (v.ready) return true;
  if (v.key === "bus") return !!features?.bus;
  if (v.key === "flights") return !!features?.flights;
  return false;
}

// ---------- travel (bus, flights) ----------

/** GST on the convenience fee (pricing.FeeGSTBps). */
export const FEE_GST_BPS = 1800;
/** Bus search window: today to this many days ahead (IST), as the API enforces. */
export const BUS_MAX_ADVANCE_DAYS = 60;

/** bps of an amount, rounded half-up to the paisa (pricing.PctOf). */
function pctOf(amount: number, bps: number): number {
  return amount <= 0 || bps <= 0 ? 0 : Math.floor((amount * bps + 5000) / 10000);
}

/**
 * The convenience fee and its GST for n travellers, exactly like the API's
 * travel.ComputeFee. Display only: the hold's numbers are authoritative.
 */
export function travelFeePreview(setting: { fee_mode: "per_booking" | "per_pax"; amount_paise: number }, pax: number) {
  const fee = setting.fee_mode === "per_pax" ? setting.amount_paise * pax : setting.amount_paise;
  return { fee, gst: pctOf(fee, FEE_GST_BPS) };
}

/** "8h 35m" between two instants. */
export function tripDuration(departsAt: string, arrivesAt: string): string {
  return formatDuration(Math.max(0, Math.round((Date.parse(arrivesAt) - Date.parse(departsAt)) / 60000)));
}

/** Hour of day (0-23) in IST. */
export function istHour(iso: string): number {
  return Number(new Intl.DateTimeFormat("en-GB", { timeZone: IST, hour: "2-digit", hourCycle: "h23" }).format(new Date(iso)));
}

/** Bus departure-time filter buckets (IST). */
export const DEPARTURE_WINDOWS = [
  { key: "early", label: "Before 6 AM", from: 0, to: 6 },
  { key: "morning", label: "6 AM to 12 PM", from: 6, to: 12 },
  { key: "afternoon", label: "12 PM to 6 PM", from: 12, to: 18 },
  { key: "night", label: "After 6 PM", from: 18, to: 24 },
] as const;

const pct = (bps: number) => `${bps / 100}%`;
const hrs = (h: number) => `${h} hour${h === 1 ? "" : "s"}`;

/**
 * A bus cancellation policy as lines, most generous first:
 * "24 hours or more before departure: 10% of the fare", …, "Less than 6 hours before departure: not cancellable".
 */
export function busPolicyLines(tiers: readonly BusPolicyTier[]): string[] {
  const t = [...tiers].sort((a, b) => b.hours_before - a.hours_before);
  if (t.length === 0) return ["This ticket can't be cancelled."];
  const lines = t.map((x, i) => {
    const charge = x.charge_bps === 0 ? "free" : `${pct(x.charge_bps)} of the fare`;
    if (i === 0) return `${hrs(x.hours_before)} or more before departure: ${charge}`;
    return `${x.hours_before} to ${hrs(t[i - 1]!.hours_before)} before departure: ${charge}`;
  });
  const min = t[t.length - 1]!.hours_before;
  if (min > 0) lines.push(`Less than ${hrs(min)} before departure: not cancellable`);
  return lines;
}

export const ID_TYPE_LABELS: Record<NonNullable<BusPassengerInput["id_type"]>, string> = {
  aadhaar: "Aadhaar",
  pan: "PAN",
  passport: "Passport",
  driving_licence: "Driving licence",
  voter_id: "Voter ID",
};

// ---------- flights ----------

/** Flight search window and party size, as the API enforces. */
export const FLIGHT_MAX_ADVANCE_DAYS = 330;
export const FLIGHT_MAX_SEATED = 9;

export const CABIN_LABELS: Record<FlightCabin, string> = { economy: "Economy", premium_economy: "Premium economy", business: "Business" };
export const PAX_TYPE_LABELS: Record<FlightPaxType, string> = { adult: "Adult", child: "Child", infant: "Infant" };
export const PAX_TITLES: Record<FlightPaxType, FlightPassengerInput["title"][]> = {
  adult: ["Mr", "Mrs", "Ms"],
  child: ["Mstr", "Miss"],
  infant: ["Mstr", "Miss"],
};

/** Why a party can't be booked together, or null. */
export function partyError(adults: number, children: number, infants: number): string | null {
  if (adults < 1) return "At least one adult must travel";
  if (adults + children > FLIGHT_MAX_SEATED) return `You can book up to ${FLIGHT_MAX_SEATED} seats at a time`;
  if (infants > adults) return "Each infant needs an adult to travel with";
  return null;
}

/** "2 adults, 1 child". */
export function partyLabel(adults: number, children: number, infants: number): string {
  const n = (x: number, one: string, many: string) => (x > 0 ? `${x} ${x === 1 ? one : many}` : "");
  return [n(adults, "adult", "adults"), n(children, "child", "children"), n(infants, "infant", "infants")].filter(Boolean).join(", ");
}

/** First departure, last arrival, stops and flight numbers of an itinerary. */
export function flightTrip(segments: readonly FlightSegment[]) {
  const first = segments[0]!;
  const last = segments[segments.length - 1]!;
  const stops = segments.length - 1;
  return {
    first,
    last,
    stops,
    departsAt: first.departs_at,
    arrivesAt: last.arrives_at,
    numbers: segments.map((s) => s.flight_no).join(", "),
    stopsLabel: stops === 0 ? "Non-stop" : `${stops} ${stops === 1 ? "stop" : "stops"} · ${segments.slice(0, -1).map((s) => s.to_city).join(", ")}`,
  };
}

/** Offers of the same flights as one group (one row per fare, cheapest first). */
export function groupFlightOffers(offers: readonly FlightOffer[]): { key: string; offers: FlightOffer[] }[] {
  const groups = new Map<string, FlightOffer[]>();
  for (const o of offers) {
    const key = o.segments.map((s) => `${s.flight_no}@${s.departs_at}`).join("|");
    groups.set(key, [...(groups.get(key) ?? []), o]);
  }
  return [...groups].map(([key, list]) => ({ key, offers: [...list].sort((a, b) => a.total_paise - b.total_paise) }));
}

/** The fare of the whole party, line by line, as the airline breaks it down. */
export function flightFareLines(fares: readonly FlightFare[]): { label: string; paise: number }[] {
  const sum = (k: "base_paise" | "fuel_paise" | "airport_fees_paise" | "other_taxes_paise" | "gst_paise") => fares.reduce((a, f) => a + f[k], 0);
  return [
    { label: "Base fare", paise: sum("base_paise") },
    { label: "Fuel surcharge", paise: sum("fuel_paise") },
    { label: "Airport fees", paise: sum("airport_fees_paise") },
    { label: "Other taxes and charges", paise: sum("other_taxes_paise") },
    { label: "GST on fare", paise: sum("gst_paise") },
  ].filter((l) => l.paise > 0);
}

/** The fare's cancellation rules as lines, earliest first. */
export function flightRuleLines(rules: FlightRules): string[] {
  const t = [...rules.tiers].sort((a, b) => b.hours_before - a.hours_before);
  if (t.length === 0) return ["This ticket can't be cancelled online."];
  const lines = t.map((x, i) => {
    const charge = !rules.refundable
      ? "base fare and fuel surcharge aren't refunded"
      : x.charge_paise === 0
        ? "no airline charge"
        : `airline charge of up to ${formatPaise(x.charge_paise)} per traveller`;
    if (i === 0) return `${hrs(x.hours_before)} or more before departure: ${charge}`;
    return `${x.hours_before} to ${hrs(t[i - 1]!.hours_before)} before departure: ${charge}`;
  });
  const min = t[t.length - 1]!.hours_before;
  if (min > 0) lines.push(`Less than ${hrs(min)} before departure: can't be cancelled online`);
  lines.push("Airport fees and other statutory charges are always refunded. The airline's charge is never more than the base fare plus fuel surcharge.");
  return lines;
}

/** How a cancellation refund adds up (negative = kept by the airline). */
export function flightRefundLines(r: FlightRefund): { label: string; paise: number }[] {
  return [
    { label: "Base fare and fuel surcharge", paise: r.fare_paise },
    { label: "Airline's cancellation charge", paise: -r.charge_paise },
    { label: "Airport fees and other statutory charges", paise: r.statutory_paise },
    { label: "GST refunded with the fare", paise: r.gst_refund_paise },
  ].filter((l) => l.paise !== 0);
}

/** Each flight of a schedule change: "6E 201: Fri, 2 Jan, 6:00 AM → Fri, 2 Jan, 8:30 AM". */
export function scheduleChangeLines(b: Pick<FlightBooking, "segments">, c: FlightBooking["schedule_changes"][number]): string[] {
  const at = (iso: string) => `${formatShowDate(iso)}, ${formatShowTime(iso)}`;
  return c.new.flatMap((n, i) => {
    const o = c.old[i];
    if (!o || (o.departs_at === n.departs_at && o.arrives_at === n.arrives_at)) return [];
    const no = b.segments[i]?.flight_no ?? `Flight ${i + 1}`;
    return [`${no}: departs ${at(n.departs_at)} (was ${at(o.departs_at)}), arrives ${at(n.arrives_at)} (was ${at(o.arrives_at)})`];
  });
}

export type FlightPaxForm = { type: FlightPaxType; title: string; first_name: string; last_name: string; dob: string };

/** First problem with the travellers before they're sent, or null. The API checks again. */
export function flightPaxError(pax: readonly FlightPaxForm[], travelDate: string): string | null {
  const name = /^[A-Za-z]([A-Za-z .'-]*[A-Za-z.])?$/;
  const seen = new Set<string>();
  const count: Record<string, number> = {};
  for (const p of pax) {
    count[p.type] = (count[p.type] ?? 0) + 1;
    const who = `${PAX_TYPE_LABELS[p.type]} ${count[p.type]}`;
    if (!p.title) return `${who}: pick a title`;
    if (!name.test(p.first_name.trim())) return `${who}: enter the first name exactly as on the ID (letters only)`;
    if (!name.test(p.last_name.trim())) return `${who}: enter the last name exactly as on the ID (letters only). With a single name, enter it in both boxes.`;
    const full = `${p.first_name.trim()} ${p.last_name.trim()}`.toLowerCase();
    if (seen.has(full)) return `${who}: two travellers have the same name. Airlines refuse this in one booking: book them separately.`;
    seen.add(full);
    if (p.type === "adult") continue;
    if (!/^\d{4}-\d{2}-\d{2}$/.test(p.dob) || Number.isNaN(Date.parse(p.dob)) || p.dob > istToday()) return `${who}: enter the date of birth`;
    const [min, max] = p.type === "child" ? [2, 11] : [0, 1];
    let age = Number(travelDate.slice(0, 4)) - Number(p.dob.slice(0, 4));
    if (travelDate.slice(5) < p.dob.slice(5)) age--;
    if (age < min || age > max) {
      return `${who}: ${p.type === "child" ? "a child is 2 to 11 years old" : "an infant is under 2 years old"} on the day of travel. Search again with the right traveller types.`;
    }
  }
  return null;
}

export const FLIGHT_CANCEL_REASONS: Record<string, string> = {
  user: "You cancelled this ticket.",
  ticket_failed: "The airline couldn't issue your ticket. You get a full refund, including the convenience fee.",
  operator_cancelled: "The airline cancelled this flight. You get a full refund, including the convenience fee.",
  fare_changed: "The fare went up before your ticket was issued. Everything you paid is being refunded, including the convenience fee.",
  schedule_change: "You cancelled after the airline moved this flight. You get a full refund, including the convenience fee.",
  late_payment: "Your payment arrived after the time to pay ran out. It's being refunded in full.",
  amount_mismatch: "There was a problem with the payment amount. It's being refunded in full.",
  admin: "Cancelled by support.",
};

export const TRAVEL_ORDER_STATUS_LABELS: Record<TravelOrderStatus, string> = {
  held: "Held",
  expired: "Expired",
  ticketing: "Issuing ticket",
  fare_changed: "Fare rose: waiting for customer",
  confirmed: "Ticketed",
  failed: "Failed",
  needs_attention: "Needs attention",
  cancelled: "Cancelled",
  operator_cancelled: "Cancelled by operator / airline",
};

/** Label for a booking's vertical in lists. */
export const VERTICAL_LABELS: Record<Vertical, string> = { movie: "Movie", event: "Event", restaurant: "Table", bus: "Bus", flight: "Flight" };

export const BOOKING_STATUS_LABELS: Record<BookingStatus, string> = {
  pending_payment: "Payment pending",
  processing: "Issuing ticket",
  confirmed: "Confirmed",
  expired: "Expired",
  cancelled: "Cancelled",
  released: "Not completed",
};

/** Typed client. `baseUrl` is the API origin (or a same-origin proxy prefix). */
export function createApiClient(options: ClientOptions) {
  return createClient<paths>(options);
}
export type ApiClient = ReturnType<typeof createApiClient>;

/** Formats integer paise as ₹ for display. Never do arithmetic on the result. */
export function formatPaise(paise: number): string {
  const rupees = paise / 100;
  return new Intl.NumberFormat("en-IN", {
    style: "currency",
    currency: "INR",
    minimumFractionDigits: paise % 100 === 0 ? 0 : 2,
    maximumFractionDigits: 2,
  }).format(rupees);
}

/** Extracts a user-facing message from an API error body. */
export function apiErrorMessage(err: unknown, fallback = "Something went wrong"): string {
  const e = err as Partial<ApiErrorBody> | undefined;
  return e?.error?.message ?? fallback;
}

export function apiErrorCode(err: unknown): string | undefined {
  return (err as Partial<ApiErrorBody> | undefined)?.error?.code;
}

/**
 * Splits a GST-inclusive seat price exactly like services/api/internal/pricing
 * (SplitSeatPrice): 5% when the value before GST at 5% is ≤ ₹100, else 18%;
 * the taxable value is rounded half-up to the paisa. Display only: the API's
 * numbers are authoritative.
 */
export function splitSeatPrice(pricePaise: number): { taxable: number; gst: number; rateBps: number } {
  const roundDiv = (n: number, d: number) => Math.floor((n + Math.floor(d / 2)) / d);
  const taxableAt = (bps: number) => roundDiv(pricePaise * 10000, 10000 + bps);
  const rateBps = taxableAt(500) <= 10000 ? 500 : 1800;
  const taxable = taxableAt(rateBps);
  return { taxable, gst: pricePaise - taxable, rateBps };
}
