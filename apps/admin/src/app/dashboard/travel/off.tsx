/** Shown when the API answers 404 feature_disabled (the vertical, or both, are off). */
export function TravelOff() {
  return (
    <p className="rounded-card border border-dashed border-line bg-surface p-6 text-sm text-muted">
      This is turned off on this API. Set FEATURE_BUS or FEATURE_FLIGHTS to true to see travel orders, supplier wallets and reconciliation.
    </p>
  );
}
