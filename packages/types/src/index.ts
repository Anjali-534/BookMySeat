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

/** The verticals on the home screen. Bus and Flights are placeholders. */
export const HOME_VERTICALS = [
  { key: "movies", label: "Movies", ready: true },
  { key: "events", label: "Events", ready: true },
  { key: "restaurants", label: "Restaurants", ready: true },
  { key: "bus", label: "Bus", ready: false },
  { key: "flights", label: "Flights", ready: false },
] as const;

export const BOOKING_STATUS_LABELS: Record<BookingStatus, string> = {
  pending_payment: "Payment pending",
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
