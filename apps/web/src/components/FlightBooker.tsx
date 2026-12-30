"use client";

import { useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  apiErrorCode,
  apiErrorMessage,
  flightFareLines,
  flightPaxError,
  flightRuleLines,
  formatPaise,
  gstRateLabel,
  istToday,
  PAX_TITLES,
  PAX_TYPE_LABELS,
  todayIST,
  type FlightOfferResponse,
  type FlightPassengerInput,
  type FlightPaxForm,
} from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { PayLine } from "@/components/FlightTicket";
import { CheckoutPanel, type Held } from "@/components/SeatPicker";

const input = "mt-1 w-full rounded-btn border border-line bg-surface px-3 py-2 text-sm outline-none focus:border-primary";
const AGE_HINT = { adult: "12 or older", child: "2 to 11 years", infant: "under 2, on an adult's lap" };

/** Travellers (names exactly as on ID) → review (fare breakdown, visible fee + GST, rules) → hold → pay. */
export function FlightBooker({ initial }: { initial: FlightOfferResponse }) {
  const router = useRouter();
  const [resp, setResp] = useState(initial);
  const [step, setStep] = useState<"details" | "review">("details");
  const [pax, setPax] = useState<FlightPaxForm[]>(() => initial.offer.fares.map((f) => ({ type: f.pax_type, title: "", first_name: "", last_name: "", dob: "" })));
  const [email, setEmail] = useState("");
  const [oldFare, setOldFare] = useState<number | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [held, setHeld] = useState<Held | null>(null);
  const key = useRef<string | null>(null);

  const { offer: o, fee, fee_setting: fs } = resp;
  const path = `/flights/book/${encodeURIComponent(o.id)}`;
  const travelDate = todayIST(new Date(o.segments[0]!.departs_at));
  const label = (i: number) => `${PAX_TYPE_LABELS[pax[i]!.type]} ${pax.slice(0, i + 1).filter((p) => p.type === pax[i]!.type).length}`;
  const setP = (i: number, patch: Partial<FlightPaxForm>) => setPax((ps) => ps.map((p, j) => (j === i ? { ...p, ...patch } : p)));

  async function reload() {
    const { data } = await browserApi.GET("/api/v1/flights/offers/{offerId}", { params: { path: { offerId: o.id } } });
    if (data) setResp(data);
    return data ?? null;
  }

  async function hold() {
    setError(null);
    setNotice(null);
    setBusy(true);
    key.current ??= newIdempotencyKey();
    const { data, error: err, response } = await browserApi.POST("/api/v1/flights/holds", {
      params: { header: { "Idempotency-Key": key.current } },
      body: {
        offer_id: o.id,
        expected_fare_paise: o.total_paise,
        contact_email: email.trim() || undefined,
        passengers: pax.map((p) => ({
          type: p.type,
          title: p.title as FlightPassengerInput["title"],
          first_name: p.first_name.trim(),
          last_name: p.last_name.trim(),
          ...(p.type === "adult" ? {} : { dob: p.dob }),
        })),
      },
    }).catch(() => ({ data: undefined, error: undefined, response: undefined }));
    setBusy(false);
    // No answer: keep the key, so trying again can't make a second booking.
    if (!response) return setError("Network error. Try again.");
    if (response.status === 401) {
      router.push(`/login?next=${encodeURIComponent(path)}`);
      return;
    }
    // Any refusal changes what the next request sends: start a new key.
    key.current = null;
    if (data) return setHeld({ booking: data.booking, checkout: data.checkout });
    if (apiErrorCode(err) === "fare_changed") {
      const before = o.total_paise;
      const fresh = await reload();
      if (fresh && fresh.offer.total_paise !== before) setOldFare(before);
      return setNotice(`${apiErrorMessage(err)} Check the new total below and continue if you're happy with it.`);
    }
    if (response.status === 422) setStep("details");
    setError(apiErrorMessage(err));
  }

  async function release() {
    if (!held) return;
    await browserApi.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } });
    setHeld(null);
    setOldFare(null);
    await reload();
    setStep("details");
  }

  if (held) return <CheckoutPanel held={held} onRelease={release} onDone={(id) => router.push(`/bookings/${id}`)} changeLabel="Change travellers" />;

  return (
    <div className="space-y-5">
      <ol className="flex flex-wrap gap-2 text-sm" aria-label="Steps">
        {(["details", "review"] as const).map((s, i) => (
          <li key={s} aria-current={step === s ? "step" : undefined} className={`rounded-full px-3 py-1 ${step === s ? "bg-ink text-surface" : "bg-bg text-muted"}`}>
            {i + 1}. {s === "details" ? "Travellers" : "Review"}
          </li>
        ))}
      </ol>
      {notice && <p role="status" className="rounded-card bg-warning/10 p-3 text-sm text-warning">{notice}</p>}
      {error && <p role="alert" className="rounded-card bg-danger/10 p-3 text-sm text-danger">{error}</p>}

      {step === "details" && (
        <section className="space-y-4">
          <p className="rounded-card bg-bg p-3 text-sm">
            Enter each name <span className="font-medium">exactly as on the traveller&apos;s photo ID</span>. Airlines may refuse boarding when it doesn&apos;t match, and
            usually don&apos;t allow name changes.
          </p>
          {pax.map((p, i) => (
            <fieldset key={i} className="rounded-card border border-line bg-surface p-4 shadow-card">
              <legend className="px-1 text-sm font-medium">
                {label(i)} <span className="text-xs font-normal text-muted">({AGE_HINT[p.type]} on the day of travel)</span>
              </legend>
              <div className={`grid gap-3 ${p.type === "adult" ? "sm:grid-cols-[100px_1fr_1fr]" : "sm:grid-cols-[100px_1fr_1fr_170px]"}`}>
                <label className="text-sm">
                  <span className="text-xs text-muted">Title</span>
                  <select value={p.title} onChange={(e) => setP(i, { title: e.target.value })} className={input}>
                    <option value="">Pick</option>
                    {PAX_TITLES[p.type].map((t) => <option key={t} value={t}>{t === "Mstr" ? "Master" : t}</option>)}
                  </select>
                </label>
                <label className="text-sm">
                  <span className="text-xs text-muted">First and middle name</span>
                  <input value={p.first_name} onChange={(e) => setP(i, { first_name: e.target.value })} maxLength={40} autoComplete="off" className={input} />
                </label>
                <label className="text-sm">
                  <span className="text-xs text-muted">Last name</span>
                  <input value={p.last_name} onChange={(e) => setP(i, { last_name: e.target.value })} maxLength={40} autoComplete="off" className={input} />
                </label>
                {p.type !== "adult" && (
                  <label className="text-sm">
                    <span className="text-xs text-muted">Date of birth</span>
                    <input type="date" value={p.dob} max={istToday()} onChange={(e) => setP(i, { dob: e.target.value })} className={input} />
                  </label>
                )}
              </div>
            </fieldset>
          ))}
          <p className="text-xs text-muted">Only one name on the ID? Enter it in both boxes.</p>
          <label className="block max-w-md text-sm">
            <span className="text-xs text-muted">Email for the ticket (optional)</span>
            <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} maxLength={120} className={input} />
            <span className="text-xs text-muted">Ticket and flight-change SMSes go to your account&apos;s phone number.</span>
          </label>
          <button
            type="button"
            onClick={() => {
              const e = flightPaxError(pax, travelDate);
              setError(e);
              if (!e) setStep("review");
            }}
            className="rounded-btn bg-primary px-5 py-2.5 font-medium text-primary-fg hover:bg-primary-hover"
          >
            Review
          </button>
        </section>
      )}

      {step === "review" && (
        <section className="mx-auto max-w-xl space-y-4">
          <div className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <h2 className="font-semibold">Travellers</h2>
            <ul className="mt-2 space-y-1">
              {pax.map((p, i) => (
                <li key={i} className="flex justify-between gap-3">
                  <span>{p.title} {p.first_name.trim()} {p.last_name.trim()}</span>
                  <span className="text-muted">{label(i)}</span>
                </li>
              ))}
            </ul>
          </div>

          <div className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <dl className="space-y-1.5">
              <PayLine k={`Air fare (${pax.length} ${pax.length === 1 ? "traveller" : "travellers"})`} v={formatPaise(o.total_paise)} />
              {flightFareLines(o.fares).map((l) => <PayLine key={l.label} sub k={l.label} v={formatPaise(l.paise)} />)}
              {oldFare !== null && <p className="text-xs text-warning">The airline changed this fare from {formatPaise(oldFare)}.</p>}
              <PayLine k={fs.fee_mode === "per_pax" ? `Convenience fee (${formatPaise(fs.amount_paise)} per traveller)` : "Convenience fee"} v={formatPaise(fee.fee_paise)} />
              <PayLine k={`GST on fee (${gstRateLabel(fee.fee_gst_rate_bps)})`} v={formatPaise(fee.fee_gst_paise)} />
              <PayLine k="Total" v={formatPaise(resp.total_paise)} bold />
            </dl>
            <p className="mt-3 rounded-btn bg-bg p-3 text-xs">{fs.note}</p>
          </div>

          <div className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <h3 className="font-medium">Cancellation rules (airline&apos;s)</h3>
            <ul className="mt-2 list-disc space-y-1 pl-5 text-muted">
              {flightRuleLines(o.rules).map((l) => <li key={l}>{l}</li>)}
            </ul>
            <p className="mt-2 text-xs text-muted">If the airline cancels the flight, you get everything back, including the convenience fee.</p>
          </div>

          {!o.holdable && (
            <p className="rounded-card bg-warning/10 p-3 text-sm text-warning">
              The airline can&apos;t hold this fare while you pay. If it rises before your ticket is issued, we&apos;ll ask you first: you&apos;ll have{" "}
              {resp.top_up_minutes} minutes to pay the difference or get everything back.
            </p>
          )}

          <div className="flex gap-3">
            <button type="button" onClick={() => setStep("details")} disabled={busy} className="rounded-btn px-4 py-2.5 text-primary">Back</button>
            <button
              type="button"
              onClick={hold}
              disabled={busy}
              className="flex-1 rounded-btn bg-primary py-3 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-60"
            >
              {busy ? "Checking with the airline…" : `${oldFare !== null ? "Accept new fare: continue" : "Continue"} to pay ${formatPaise(resp.total_paise)}`}
            </button>
          </div>
          <p className="text-center text-xs text-muted">
            {o.holdable ? "The airline holds your seats and fare" : "Your booking is kept"} for up to {resp.hold_minutes} minutes while you pay.
          </p>
        </section>
      )}
      <p className="text-sm"><Link href="/flights" className="text-primary">Search other flights</Link></p>
    </div>
  );
}
