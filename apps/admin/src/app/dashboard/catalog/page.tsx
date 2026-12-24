import { serverApi } from "@bookmyseat/web-core/server";
import { AddGstRateForm, CategoryForm, GstRateToggle } from "@/components/Phase2Forms";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Categories & GST" };

export default async function CatalogPage() {
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/event-categories");
  const rates = data?.gst_rates ?? [];
  return (
    <div className="max-w-4xl space-y-8">
      <section className="space-y-3">
        <h1 className="text-xl font-semibold">Event categories</h1>
        <p className="text-sm text-muted">
          The default GST rate is pre-selected for new ticket types in the category; partners can pick another rate from the list.
          Existing ticket types keep their rate. <strong>TODO(CA):</strong> confirm the correct GST rate per category with the CA before launch.
        </p>
        <ul className="divide-y divide-line rounded-card border border-line bg-surface px-5 shadow-card">
          {(data?.categories ?? []).map((c) => (
            <li key={c.slug} className="py-3">
              <CategoryForm category={c} rates={rates} />
            </li>
          ))}
          <li className="py-3">
            <CategoryForm rates={rates} />
          </li>
        </ul>
      </section>

      <section className="space-y-3">
        <h2 className="text-lg font-semibold">GST rates</h2>
        <p className="text-sm text-muted">Only active rates can be chosen for new or changed ticket types.</p>
        <ul className="divide-y divide-line rounded-card border border-line bg-surface px-5 shadow-card">
          {rates.map((r) => (
            <li key={r.rate_bps} className="flex items-center justify-between py-3 text-sm">
              <span>
                <span className="font-medium">{r.label}</span> <span className="text-muted">({r.rate_bps} bps)</span>
                {!r.active && <span className="ml-2 text-xs text-muted">inactive</span>}
              </span>
              <GstRateToggle rate={r} />
            </li>
          ))}
          <li className="py-3">
            <AddGstRateForm />
          </li>
        </ul>
      </section>
    </div>
  );
}
