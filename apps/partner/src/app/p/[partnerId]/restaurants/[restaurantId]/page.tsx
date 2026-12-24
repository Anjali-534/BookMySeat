import Link from "next/link";
import { notFound } from "next/navigation";
import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { OverridesForm, RESTAURANT_STATUS, RestaurantForm, SlotRulesEditor, SubmitRestaurantButton } from "@/components/RestaurantForms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string; restaurantId: string }> };

export const metadata = { title: "Restaurant" };

export default async function RestaurantPage({ params }: Props) {
  const { partnerId, restaurantId } = await params;
  const api = await serverApi(authConfig);
  const [{ data }, { data: c }, { data: g }] = await Promise.all([
    api.GET("/api/v1/partner/{partnerId}/restaurants/{restaurantId}", { params: { path: { partnerId, restaurantId } } }),
    publicApi().GET("/api/v1/cuisines"),
    publicApi().GET("/api/v1/gst-rates"),
  ]);
  if (!data) notFound();
  const r = data.restaurant;
  const rev = data.latest_revision;
  const st = RESTAURANT_STATUS[r.status];
  // The form shows the pending edit, so the partner keeps working on it.
  const shown = rev?.status === "pending" ? { ...r, ...rev.content } : r;

  return (
    <div className="space-y-6">
      <Link href={`/p/${partnerId}/restaurants`} className="text-sm text-primary">← Restaurants</Link>
      <div className="flex flex-wrap items-center gap-3">
        <h2 className="text-xl font-semibold">{r.name}</h2>
        <span className={`rounded-full px-2.5 py-0.5 text-xs font-medium ${st.cls}`}>{st.label}</span>
        <Link href={`/p/${partnerId}/restaurants/${restaurantId}/today`} className="rounded-btn border border-primary px-3 py-1.5 text-sm font-medium text-primary">
          Today&apos;s reservations
        </Link>
        {(r.status === "draft" || r.status === "rejected") && <SubmitRestaurantButton partnerId={partnerId} restaurantId={restaurantId} />}
      </div>
      {r.status === "draft" && (
        <p className="rounded-card bg-bg px-4 py-3 text-sm text-muted">
          Not live yet. Add slot rules, then submit for review. Your KYC must be approved before an admin can publish it.
        </p>
      )}
      {r.status === "rejected" && r.review_reason && (
        <p className="rounded-card bg-danger/10 px-4 py-3 text-sm text-danger">Not approved: {r.review_reason}. Make changes and submit again.</p>
      )}
      {r.status === "pending_review" && <p className="rounded-card bg-warning/10 px-4 py-3 text-sm text-warning">Our team is reviewing this restaurant.</p>}
      {r.status === "suspended" && (
        <p className="rounded-card bg-danger/10 px-4 py-3 text-sm text-danger">
          Suspended{r.review_reason ? `: ${r.review_reason}` : ""}. Customers can&apos;t see or book it; existing reservations stay.
        </p>
      )}
      {rev?.status === "pending" && (
        <p className="rounded-card bg-primary/5 px-4 py-3 text-sm text-primary">
          Your latest edit to the name, description, cuisines or photos is waiting for review. Customers see the approved version until then.
        </p>
      )}
      {rev?.status === "rejected" && rev.reason && (
        <p className="rounded-card bg-danger/10 px-4 py-3 text-sm text-danger">
          Your edit &ldquo;{rev.content.name}&rdquo; wasn&apos;t approved: {rev.reason}. The previous version is still live.
        </p>
      )}
      <div className="grid gap-6 lg:grid-cols-[1fr_460px]">
        <section className="space-y-6">
          <SlotRulesEditor key={JSON.stringify(data.slot_rules)} partnerId={partnerId} restaurantId={restaurantId} initial={data.slot_rules} hours={r.opening_hours} />
          <OverridesForm partnerId={partnerId} restaurantId={restaurantId} overrides={data.overrides} />
        </section>
        <aside>
          <RestaurantForm key={rev?.id ?? r.id} partnerId={partnerId} restaurant={shown} cuisines={c?.cuisines ?? []} gstRates={g?.gst_rates ?? []} />
        </aside>
      </div>
    </div>
  );
}
