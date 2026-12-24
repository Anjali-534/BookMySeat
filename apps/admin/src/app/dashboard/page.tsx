import Link from "next/link";
import { serverApi } from "@bookmyseat/web-core/server";
import { PartnerReview } from "@/components/AdminForms";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Review queue" };

export default async function Dashboard() {
  const api = await serverApi(authConfig);
  const [{ data }, { data: all }, { data: q }, { data: rq }] = await Promise.all([
    api.GET("/api/v1/admin/partners", { params: { query: { status: "pending", limit: 50 } } }),
    api.GET("/api/v1/admin/partners", { params: { query: { limit: 200 } } }),
    api.GET("/api/v1/admin/events/review-queue"),
    api.GET("/api/v1/admin/restaurants/review-queue"),
  ]);
  const rqueue = rq?.queue ?? [];
  const pending = data?.partners ?? [];
  const kyc = (all?.partners ?? []).filter((p) => p.kyc_status === "submitted");
  const held = (all?.partners ?? []).filter((p) => p.payout_status === "on_hold");
  const queue = q?.queue ?? [];
  return (
    <div className="space-y-6">
      <h1 className="text-xl font-semibold">Review queue</h1>
      <section className="rounded-card border border-line bg-surface shadow-card">
        <h2 className="border-b border-line px-5 py-3 font-medium">Partners awaiting review ({pending.length})</h2>
        {pending.length === 0 ? (
          <p className="px-5 py-6 text-sm text-muted">Nothing to review.</p>
        ) : (
          <ul className="divide-y divide-line">
            {pending.map((p) => (
              <li key={p.id} className="space-y-2 px-5 py-4 text-sm">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span>
                    <span className="font-medium">{p.display_name}</span>
                    <span className="text-muted"> · {p.legal_name} · {p.business_type}</span>
                  </span>
                  <span className="text-muted">{new Date(p.created_at).toLocaleDateString("en-IN")}</span>
                </div>
                <PartnerReview partnerId={p.id} />
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="rounded-card border border-line bg-surface shadow-card">
        <h2 className="border-b border-line px-5 py-3 font-medium">Events &amp; edits awaiting review ({queue.length})</h2>
        {queue.length === 0 ? (
          <p className="px-5 py-6 text-sm text-muted">Nothing to review.</p>
        ) : (
          <ul className="divide-y divide-line">
            {queue.map((x) => (
              <li key={x.ref_id}>
                <Link href={`/dashboard/events/${x.event_id}`} className="flex flex-wrap items-center justify-between gap-2 px-5 py-3 text-sm hover:bg-bg">
                  <span>
                    <span className="mr-2 rounded-full bg-bg px-2 py-0.5 text-xs text-muted">{x.kind === "event" ? "New event" : "Edit"}</span>
                    <span className="font-medium">{x.title}</span>
                    <span className="text-muted"> · {x.partner_name} · {x.category}</span>
                  </span>
                  <span className="text-muted">{new Date(x.submitted_at).toLocaleString("en-IN")}</span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="rounded-card border border-line bg-surface shadow-card">
        <h2 className="border-b border-line px-5 py-3 font-medium">Restaurants &amp; edits awaiting review ({rqueue.length})</h2>
        {rqueue.length === 0 ? (
          <p className="px-5 py-6 text-sm text-muted">Nothing to review.</p>
        ) : (
          <ul className="divide-y divide-line">
            {rqueue.map((x) => (
              <li key={x.ref_id}>
                <Link href={`/dashboard/restaurants/${x.restaurant_id}`} className="flex flex-wrap items-center justify-between gap-2 px-5 py-3 text-sm hover:bg-bg">
                  <span>
                    <span className="mr-2 rounded-full bg-bg px-2 py-0.5 text-xs text-muted">{x.kind === "restaurant" ? "New restaurant" : "Edit"}</span>
                    <span className="font-medium">{x.name}</span>
                    <span className="text-muted"> · {x.partner_name}</span>
                  </span>
                  <span className="text-muted">{new Date(x.submitted_at).toLocaleString("en-IN")}</span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="rounded-card border border-line bg-surface shadow-card">
        <h2 className="border-b border-line px-5 py-3 font-medium">KYC awaiting review ({kyc.length})</h2>
        <PartnerLinks items={kyc} empty="No KYC submissions waiting." />
      </section>

      <section className="rounded-card border border-line bg-surface shadow-card">
        <h2 className="border-b border-line px-5 py-3 font-medium">Payouts on hold: bank details changed ({held.length})</h2>
        <PartnerLinks items={held} empty="No partner payouts are on hold." />
      </section>
    </div>
  );
}

function PartnerLinks({ items, empty }: { items: { id: string; display_name: string; legal_name: string }[]; empty: string }) {
  if (items.length === 0) return <p className="px-5 py-6 text-sm text-muted">{empty}</p>;
  return (
    <ul className="divide-y divide-line">
      {items.map((p) => (
        <li key={p.id}>
          <Link href={`/dashboard/partners/${p.id}`} className="block px-5 py-3 text-sm hover:bg-bg">
            <span className="font-medium">{p.display_name}</span> <span className="text-muted">· {p.legal_name}</span>
          </Link>
        </li>
      ))}
    </ul>
  );
}
