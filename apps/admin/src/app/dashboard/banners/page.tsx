import { publicApi, serverApi } from "@bookmyseat/web-core/server";
import { BannerForm, DeleteBannerButton } from "@/components/Phase2Forms";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Banners" };

export default async function BannersPage() {
  const api = await serverApi(authConfig);
  const [{ data }, { data: c }] = await Promise.all([api.GET("/api/v1/admin/banners"), publicApi().GET("/api/v1/cities")]);
  const cities = c?.cities ?? [];
  return (
    <div className="max-w-5xl space-y-6">
      <h1 className="text-xl font-semibold">Banners</h1>
      <p className="text-sm text-muted">Shown at the top of each vertical&apos;s home page, per city or everywhere. Use invented artwork only.</p>
      <section className="rounded-card border border-line bg-surface p-5 shadow-card">
        <h2 className="mb-3 font-medium">Add a banner</h2>
        <BannerForm cities={cities} />
      </section>
      <ul className="space-y-3">
        {(data?.banners ?? []).map((b) => (
          <li key={b.id} className="space-y-2 rounded-card border border-line bg-surface p-5 shadow-card">
            <div className="flex justify-between text-sm">
              <span className="font-medium">
                {b.vertical} · {b.title}
              </span>
              <DeleteBannerButton id={b.id} />
            </div>
            <BannerForm banner={b} cities={cities} />
          </li>
        ))}
      </ul>
    </div>
  );
}
