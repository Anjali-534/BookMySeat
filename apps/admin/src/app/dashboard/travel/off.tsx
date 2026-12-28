/** Shown when the API answers 404 feature_disabled (FEATURE_BUS is off). */
export function BusOff() {
  return (
    <p className="rounded-card border border-dashed border-line bg-surface p-6 text-sm text-muted">
      Bus booking is turned off on this API (FEATURE_BUS=false). Turn it on to see travel orders, the supplier wallet and reconciliation.
    </p>
  );
}
