import Link from "next/link";
import { notFound } from "next/navigation";
import { formatPaise, type RestaurantContent } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { RestaurantReviewActions, SuspendRestaurant } from "@/components/RestaurantAdmin";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ restaurantId: string }> };

export const metadata = { title: "Restaurant review" };

const FIELDS: { key: keyof RestaurantContent; label: string }[] = [
  { key: "name", label: "Name" },
  { key: "description", label: "Description" },
  { key: "cuisines", label: "Cuisines" },
  { key: "photos", label: "Photos" },
];

function show(v: unknown): string {
  if (v == null || v === "") return "—";
  if (Array.isArray(v)) return v.join("\n") || "—";
  return String(v);
}

export default async function RestaurantReviewPage({ params }: Props) {
  const { restaurantId } = await params;
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/restaurants/{restaurantId}", { params: { path: { restaurantId } } });
  if (!data) notFound();
  const r = data.restaurant;
  const rev = data.latest_revision;
  const pendingRev = rev?.status === "pending" ? rev : null;

  return (
    <div className="max-w-5xl space-y-6">
      <Link href="/dashboard" className="text-sm text-primary">← Review queue</Link>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">{r.name}</h1>
          <p className="text-sm text-muted">
            {data.partner_name} · {r.status.replace("_", " ")} · /restaurants/{r.slug}
          </p>
        </div>
        {(r.status === "published" || r.status === "suspended") && <SuspendRestaurant id={r.id} suspended={r.status === "suspended"} />}
      </div>

      <section className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
        <h2 className="mb-2 font-medium">Booking settings (live, not reviewed)</h2>
        <p>
          {r.reservation_mode === "deposit"
            ? `Deposit ${formatPaise(r.deposit_per_cover_paise)} per person · GST ${r.deposit_gst_rate_bps / 100}% · refunds: ${
                r.cancellation_policy.tiers.map((t) => `${t.refund_bps / 100}% up to ${t.hours_before} h before`).join(", ") || "none"
              }`
            : "Free reservations"}
          {` · cost for two ${formatPaise(r.cost_for_two_paise)}${r.veg_only ? " · pure veg" : ""} · parties up to ${r.max_party_size}`}
        </p>
      </section>

      {r.status === "pending_review" && (
        <section className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
          <h2 className="font-medium">New restaurant: approve to publish</h2>
          <p className="text-xs text-muted">Approval needs the partner&apos;s KYC to be verified.</p>
          <dl className="grid grid-cols-[9rem_1fr] gap-y-1.5 text-sm">
            {FIELDS.map((f) => (
              <div key={f.key} className="contents">
                <dt className="text-muted">{f.label}</dt>
                <dd className="whitespace-pre-line break-all">{show(r[f.key])}</dd>
              </div>
            ))}
          </dl>
          <RestaurantReviewActions kind="restaurant" id={r.id} />
        </section>
      )}

      {pendingRev && (
        <section className="space-y-3 rounded-card border border-line bg-surface p-5 shadow-card">
          <h2 className="font-medium">Proposed edit to a live restaurant</h2>
          <p className="text-xs text-muted">Customers and search see the left column until you approve. Changed fields are highlighted.</p>
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-xs text-muted">
                <th className="w-32 py-1">Field</th>
                <th className="py-1">Live (approved)</th>
                <th className="py-1">Proposed</th>
              </tr>
            </thead>
            <tbody className="align-top">
              {FIELDS.map((f) => {
                const a = show(r[f.key]);
                const b = show(pendingRev.content[f.key]);
                const changed = a !== b;
                return (
                  <tr key={f.key} className={changed ? "bg-warning/10" : ""}>
                    <td className="py-1.5 pr-3 text-muted">{f.label}</td>
                    <td className="whitespace-pre-line break-all py-1.5 pr-3">{a}</td>
                    <td className={`whitespace-pre-line break-all py-1.5 ${changed ? "font-medium" : "text-muted"}`}>{b}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          <RestaurantReviewActions kind="revision" id={pendingRev.id} />
        </section>
      )}

      {!pendingRev && r.status !== "pending_review" && (
        <p className="text-sm text-muted">
          Nothing to review.
          {rev && ` Last edit ${rev.status}${rev.reason ? `: ${rev.reason}` : ""}.`}
        </p>
      )}
    </div>
  );
}
