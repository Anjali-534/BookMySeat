import Link from "next/link";
import { notFound } from "next/navigation";
import { serverApi } from "@bookmyseat/web-core/server";
import { LayoutCategoriesForm } from "@/components/EventForms";
import { authConfig } from "@/lib/auth-config";

type Props = { params: Promise<{ partnerId: string; screenId: string }> };

export const metadata = { title: "Seat layout" };

export default async function ScreenPage({ params }: Props) {
  const { partnerId, screenId } = await params;
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/partner/{partnerId}/screens/{screenId}", { params: { path: { partnerId, screenId } } });
  if (!data) notFound();
  const colour = new Map(data.categories.map((c) => [c.id, c.colour]));
  const rows = new Map<string, typeof data.seats>();
  for (const s of data.seats) rows.set(s.row_label, [...(rows.get(s.row_label) ?? []), s]);
  const cols = Math.max(0, ...data.seats.map((s) => s.col_index)) + 1;
  return (
    <div className="space-y-6">
      <Link href={`/p/${partnerId}/venues`} className="text-sm text-primary">← Venues &amp; layouts</Link>
      <h2 className="text-xl font-semibold">
        {data.screen.name} <span className="text-base font-normal text-muted">· {data.screen.seat_count} seats</span>
      </h2>
      <div className="grid gap-6 lg:grid-cols-[1fr_380px]">
        <div className="overflow-x-auto rounded-card border border-line bg-surface p-4 shadow-card">
          <div className="mx-auto w-max space-y-1">
            {[...rows].map(([label, seats]) => (
              <div key={label} className="flex items-center gap-2">
                <span className="w-5 text-right text-xs text-muted">{label}</span>
                <div className="grid gap-1" style={{ gridTemplateColumns: `repeat(${cols}, 1.25rem)` }}>
                  {seats.map((s) => (
                    <span
                      key={s.id}
                      title={`${s.row_label}${s.seat_number} · ${s.category}`}
                      className="h-5 rounded border-2"
                      style={{ gridColumnStart: s.col_index + 1, borderColor: colour.get(s.category) ?? "#9ca3af" }}
                    />
                  ))}
                </div>
              </div>
            ))}
          </div>
        </div>
        <LayoutCategoriesForm
          partnerId={partnerId}
          screenId={screenId}
          initial={data.categories}
          usedIds={[...new Set(data.seats.map((s) => s.category))]}
        />
      </div>
    </div>
  );
}
