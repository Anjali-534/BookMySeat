"use client";

import { useRef, useState, type FormEvent } from "react";
import { useRouter } from "next/navigation";
import { apiErrorMessage } from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";

type BusinessType = "cinema" | "event_organiser" | "restaurant" | "other";

export function RegisterBusinessForm() {
  const router = useRouter();
  const [legalName, setLegalName] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [type, setType] = useState<BusinessType>("cinema");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // One key per submission attempt, reused if the user retries after a network error.
  const idemKey = useRef<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    idemKey.current ??= newIdempotencyKey();
    const { data, error: err } = await browserApi
      .POST("/api/v1/partners", {
        params: { header: { "Idempotency-Key": idemKey.current } },
        body: { legal_name: legalName, display_name: displayName, business_type: type },
      })
      .catch(() => ({ data: undefined, error: { error: { code: "network", message: "Network error. Try again." } } }));
    setBusy(false);
    if (!data) {
      setError(apiErrorMessage(err));
      return;
    }
    idemKey.current = null;
    router.push(`/p/${data.partner.id}`);
    router.refresh();
  }

  const input = "mt-1.5 w-full rounded-btn border border-line px-3 py-2 text-ink outline-none focus:border-primary focus:ring-2 focus:ring-primary/20";
  return (
    <form onSubmit={submit} className="max-w-lg space-y-4 rounded-card border border-line bg-surface p-6 shadow-card">
      <div>
        <h2 className="text-lg font-semibold">Register your business</h2>
        <p className="mt-1 text-sm text-muted">
          You&apos;ll be the owner. Our team reviews new partners before they can go live.
        </p>
      </div>
      <label className="block">
        <span className="text-sm font-medium">Legal name (as on PAN / GST)</span>
        <input required minLength={2} maxLength={200} value={legalName} onChange={(e) => setLegalName(e.target.value)} className={input} />
      </label>
      <label className="block">
        <span className="text-sm font-medium">Display name</span>
        <input required minLength={2} maxLength={120} value={displayName} onChange={(e) => setDisplayName(e.target.value)} className={input} />
      </label>
      <label className="block">
        <span className="text-sm font-medium">Business type</span>
        <select value={type} onChange={(e) => setType(e.target.value as BusinessType)} className={input}>
          <option value="cinema">Cinema / theatre</option>
          <option value="event_organiser">Event organiser</option>
          <option value="restaurant">Restaurant</option>
          <option value="other">Other</option>
        </select>
      </label>
      {error && <p role="alert" className="text-sm text-danger">{error}</p>}
      <button
        type="submit"
        disabled={busy}
        className="rounded-btn bg-primary px-4 py-2 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-60"
      >
        {busy ? "Submitting…" : "Submit for review"}
      </button>
    </form>
  );
}
