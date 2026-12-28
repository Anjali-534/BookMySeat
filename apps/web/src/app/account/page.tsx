import type { Metadata } from "next";
import Link from "next/link";
import { BOOKING_STATUS_LABELS, VERTICAL_LABELS, formatPaise, formatShowDate, formatShowTime, type BookingSummary } from "@bookmyseat/types";
import { requireUser, serverApi } from "@bookmyseat/web-core/server";
import { LogoutButton } from "@bookmyseat/web-core/client";
import { authConfig } from "@/lib/auth-config";

export const metadata: Metadata = { title: "My account", robots: { index: false } };

// Protected by proxy.ts (/account/*).
export default async function AccountPage() {
  const user = await requireUser(authConfig);
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/bookings");
  const bookings = data?.bookings ?? [];
  const now = Date.now();
  // A paid bus booking is "processing" until the operator issues the ticket.
  const upcoming = bookings.filter((b) => (b.status === "confirmed" || b.status === "processing") && Date.parse(b.starts_at) > now);
  const past = bookings.filter((b) => !upcoming.includes(b) && b.status !== "pending_payment");

  return (
    <div className="space-y-8">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold">{user.name ?? "My account"}</h1>
          <p className="text-sm text-muted">{user.phone}</p>
        </div>
        <LogoutButton loginPath={authConfig.loginPath} />
      </div>

      <section>
        <h2 className="font-semibold">Upcoming</h2>
        {upcoming.length === 0 ? (
          <div className="mt-3 rounded-card border border-dashed border-line bg-surface p-8 text-center text-sm text-muted">
            No upcoming bookings. <Link href="/" className="text-primary">Find a movie, event or table</Link>
          </div>
        ) : (
          <BookingList items={upcoming} />
        )}
      </section>

      {past.length > 0 && (
        <section>
          <h2 className="font-semibold">Past &amp; cancelled</h2>
          <BookingList items={past} />
        </section>
      )}
    </div>
  );
}

function BookingList({ items }: { items: BookingSummary[] }) {
  return (
    <ul className="mt-3 divide-y divide-line rounded-card border border-line bg-surface shadow-card">
      {items.map((b) => (
        <li key={b.id}>
          <Link href={`/bookings/${b.id}`} className="flex flex-wrap items-center justify-between gap-2 px-5 py-4 hover:bg-bg">
            <span>
              <span className="mr-2 rounded-full bg-bg px-2 py-0.5 text-[10px] font-medium uppercase tracking-wide text-muted">
                {VERTICAL_LABELS[b.vertical]}
              </span>
              <span className="font-medium">{b.title}</span>
              <span className="block text-xs text-muted">
                {formatShowDate(b.starts_at)}, {formatShowTime(b.starts_at)} · {b.venue_name} · {b.seats}
              </span>
            </span>
            <span className="text-right text-sm">
              <span className="block font-medium">{formatPaise(b.total_paise)}</span>
              <span className="block text-xs text-muted">{BOOKING_STATUS_LABELS[b.status]}</span>
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}
