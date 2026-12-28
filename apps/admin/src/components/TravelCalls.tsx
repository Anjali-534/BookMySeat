import { formatShowDate, formatShowTime, type TravelCall } from "@bookmyseat/types";

/** Supplier calls (no passenger data is ever logged). */
export function CallsTable({ calls }: { calls: TravelCall[] }) {
  if (calls.length === 0) return <p className="mt-2 text-muted">No calls.</p>;
  return (
    <div className="mt-2 overflow-x-auto">
      <table className="w-full text-left text-xs">
        <thead className="text-muted">
          <tr>
            <th className="py-1 pr-3 font-medium">When</th>
            <th className="py-1 pr-3 font-medium">Call</th>
            <th className="py-1 pr-3 font-medium">Outcome</th>
            <th className="py-1 pr-3 text-right font-medium">ms</th>
            <th className="py-1 font-medium">Error</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line">
          {calls.map((c) => (
            <tr key={c.id}>
              <td className="py-1 pr-3 whitespace-nowrap">{formatShowDate(c.created_at)} {formatShowTime(c.created_at)}</td>
              <td className="py-1 pr-3">{c.supplier}.{c.op}</td>
              <td className={`py-1 pr-3 ${c.outcome === "ok" ? "text-success" : "text-danger"}`}>{c.outcome}</td>
              <td className="py-1 pr-3 text-right">{c.duration_ms}</td>
              <td className="py-1 text-muted">{c.error}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
