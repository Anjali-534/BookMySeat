"use client";

import { useRef, useState } from "react";
import { useRouter } from "next/navigation";
import {
  apiErrorCode,
  apiErrorMessage,
  busPolicyLines,
  formatPaise,
  formatShowTime,
  ID_TYPE_LABELS,
  travelFeePreview,
  type BusPassengerInput,
  type BusPoint,
  type BusSeat,
  type BusTripResponse,
} from "@bookmyseat/types";
import { browserApi, newIdempotencyKey } from "@bookmyseat/web-core/client";
import { CheckoutPanel, type Held } from "@/components/SeatPicker";

type IdType = NonNullable<BusPassengerInput["id_type"]>;
type Pax = { name: string; age: string; gender: "" | "M" | "F"; id_type: "" | IdType; id_number: string };
type Step = "seats" | "details" | "review";

const LADIES = "#db2777";
const emptyPax = (ladies: boolean): Pax => ({ name: "", age: "", gender: ladies ? "F" : "", id_type: "", id_number: "" });
const input = "w-full rounded-btn border border-line bg-surface px-3 py-2 text-sm outline-none focus:border-primary";

/**
 * Seat map (decks, ladies-only seats) → boarding / dropping point → travellers
 * (names exactly as on ID) → review (fare, visible fee + GST, policy) → hold → pay.
 */
export function BusBooker({ initial }: { initial: BusTripResponse }) {
  const router = useRouter();
  const [resp, setResp] = useState(initial);
  const [step, setStep] = useState<Step>("seats");
  const [selected, setSelected] = useState<string[]>([]);
  const [pax, setPax] = useState<Record<string, Pax>>({});
  const [boarding, setBoarding] = useState("");
  const [dropping, setDropping] = useState("");
  const [email, setEmail] = useState("");
  // A supplier re-quote the customer has seen (409 fare_changed): sent as the expected fare.
  const [acceptedFare, setAcceptedFare] = useState<number | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [held, setHeld] = useState<Held | null>(null);
  const key = useRef<string | null>(null);

  const layout = resp.layout;
  const trip = layout.trip;
  const seatById = new Map(layout.seats.map((s) => [s.id, s]));
  const chosen = selected.map((id) => seatById.get(id)).filter((s): s is BusSeat => !!s);
  const layoutFare = chosen.reduce((a, s) => a + s.fare_paise, 0);
  const fare = acceptedFare ?? layoutFare;
  const fee = travelFeePreview(resp.fee_setting, chosen.length);
  const total = fare + fee.fee + fee.gst;
  const tripPath = `/bus/trip/${encodeURIComponent(trip.id)}`;

  async function reload(): Promise<BusTripResponse | null> {
    const { data } = await browserApi.GET("/api/v1/bus/trips/{tripId}", { params: { path: { tripId: trip.id } } });
    if (data) setResp(data);
    return data ?? null;
  }

  function toggle(s: BusSeat) {
    setNotice(null);
    setAcceptedFare(null);
    if (selected.includes(s.id)) {
      setSelected(selected.filter((x) => x !== s.id));
      return;
    }
    if (selected.length >= resp.max_seats) {
      setNotice(`You can book up to ${resp.max_seats} seats at a time.`);
      return;
    }
    setSelected([...selected, s.id]);
    setPax((p) => (p[s.id] ? p : { ...p, [s.id]: emptyPax(s.ladies_only) }));
  }

  const setP = (id: string, patch: Partial<Pax>) => setPax((p) => ({ ...p, [id]: { ...(p[id] ?? emptyPax(false)), ...patch } }));

  function detailsError(): string | null {
    for (const [i, s] of chosen.entries()) {
      const p = pax[s.id] ?? emptyPax(s.ladies_only);
      const who = `Seat ${s.label}`;
      if (p.name.trim().length < 2) return `${who}: enter the traveller's name exactly as on their ID`;
      const age = Number(p.age);
      if (!Number.isInteger(age) || age < 1 || age > 120) return `${who}: enter an age from 1 to 120`;
      if (!p.gender) return `${who}: pick a gender`;
      if (s.ladies_only && p.gender !== "F") return `${who} is reserved for women`;
      if ((p.id_type && !p.id_number.trim()) || (!p.id_type && p.id_number.trim())) return `${who}: give both the ID type and number, or neither`;
      if (i === 0 && resp.id_proof_required && !p.id_type) return "This operator needs the first traveller's ID";
    }
    return null;
  }

  async function hold() {
    setError(null);
    setNotice(null);
    setBusy(true);
    key.current ??= newIdempotencyKey();
    const { data, error: err, response } = await browserApi.POST("/api/v1/bus/holds", {
      params: { header: { "Idempotency-Key": key.current } },
      body: {
        trip_id: trip.id,
        boarding_point_id: boarding,
        dropping_point_id: dropping,
        expected_fare_paise: fare,
        contact_email: email.trim() || undefined,
        passengers: chosen.map((s) => {
          const p = pax[s.id] ?? emptyPax(s.ladies_only);
          return {
            seat_id: s.id,
            name: p.name.trim(),
            age: Number(p.age),
            gender: p.gender as "M" | "F",
            ...(p.id_type ? { id_type: p.id_type, id_number: p.id_number.trim() } : {}),
          };
        }),
      },
    });
    setBusy(false);
    if (response.status === 401) {
      router.push(`/login?next=${encodeURIComponent(tripPath)}`);
      return;
    }
    // Any refusal changes what the next request sends: start a new key.
    key.current = null;
    if (data) {
      setHeld({ booking: data.booking, checkout: data.checkout });
      return;
    }
    const code = apiErrorCode(err);
    if (code === "fare_changed") {
      const next = Number((err as { error?: { details?: { new_fare_paise?: unknown } } })?.error?.details?.new_fare_paise);
      await reload();
      if (Number.isFinite(next) && next > 0) setAcceptedFare(next);
      setNotice(`${apiErrorMessage(err)} Check the new total below and continue if you're happy with it.`);
      return;
    }
    if (code === "seats_unavailable") {
      const fresh = await reload();
      if (fresh) {
        const free = new Set(fresh.layout.seats.filter((s) => s.available).map((s) => s.id));
        setSelected((sel) => sel.filter((id) => free.has(id)));
      }
      setAcceptedFare(null);
      setStep("seats");
      setError(apiErrorMessage(err));
      return;
    }
    if (response.status === 422) setStep("details");
    setError(apiErrorMessage(err));
  }

  async function release() {
    if (!held) return;
    await browserApi.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } });
    setHeld(null);
    setAcceptedFare(null);
    const fresh = await reload();
    if (fresh) {
      const free = new Set(fresh.layout.seats.filter((s) => s.available).map((s) => s.id));
      setSelected((sel) => sel.filter((id) => free.has(id)));
    }
    setStep("seats");
  }

  if (held) {
    return <CheckoutPanel held={held} onRelease={release} onDone={(id) => router.push(`/bookings/${id}`)} />;
  }

  const steps: { key: Step; label: string }[] = [
    { key: "seats", label: "Seats & points" },
    { key: "details", label: "Travellers" },
    { key: "review", label: "Review" },
  ];
  const canDetails = chosen.length > 0 && !!boarding && !!dropping;

  return (
    <div className="space-y-5">
      <ol className="flex flex-wrap gap-2 text-sm" aria-label="Steps">
        {steps.map((s, i) => (
          <li
            key={s.key}
            aria-current={step === s.key ? "step" : undefined}
            className={`rounded-full px-3 py-1 ${step === s.key ? "bg-ink text-surface" : "bg-bg text-muted"}`}
          >
            {i + 1}. {s.label}
          </li>
        ))}
      </ol>

      {notice && <p role="status" className="rounded-card bg-warning/10 p-3 text-sm text-warning">{notice}</p>}
      {error && <p role="alert" className="rounded-card bg-danger/10 p-3 text-sm text-danger">{error}</p>}

      {step === "seats" && (
        <div className="grid gap-5 lg:grid-cols-[1fr_340px]">
          <section className="rounded-card border border-line bg-surface p-5 shadow-card">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="font-semibold">Choose seats</h2>
              <Legend />
            </div>
            <div className="mt-4 flex flex-wrap gap-6">
              {(layout.decks > 1 ? (["lower", "upper"] as const) : (["lower"] as const)).map((deck) => (
                <Deck
                  key={deck}
                  name={layout.decks > 1 ? (deck === "lower" ? "Lower deck" : "Upper deck") : null}
                  driver={deck === "lower"}
                  rows={layout.rows}
                  cols={layout.cols}
                  seats={layout.seats.filter((s) => s.deck === deck)}
                  selected={selected}
                  onToggle={toggle}
                />
              ))}
            </div>
          </section>
          <aside className="space-y-4">
            <PointPicker title="Boarding point" points={trip.boarding_points} value={boarding} onChange={setBoarding} />
            <PointPicker title="Dropping point" points={trip.dropping_points} value={dropping} onChange={setDropping} />
            <div className="rounded-card border border-line bg-surface p-4 text-sm shadow-card">
              <p className="text-muted">
                {chosen.length === 0 ? "No seats picked yet" : `Seats ${chosen.map((s) => s.label).join(", ")}`}
              </p>
              <p className="mt-1 text-lg font-semibold">{formatPaise(layoutFare)}</p>
              <p className="text-xs text-muted">Fare as the operator charges it (includes GST). Fee shown before you pay.</p>
              <button
                type="button"
                disabled={!canDetails}
                onClick={() => { setError(null); setStep("details"); }}
                className="mt-3 w-full rounded-btn bg-primary py-2.5 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-50"
              >
                {chosen.length === 0 ? "Pick seats" : !boarding || !dropping ? "Pick boarding and dropping points" : "Continue"}
              </button>
            </div>
          </aside>
        </div>
      )}

      {step === "details" && (
        <section className="space-y-4">
          <p className="rounded-card bg-bg p-3 text-sm">
            Enter each name <span className="font-medium">exactly as on the traveller&apos;s photo ID</span>: the operator may check it when you board.
            {resp.id_proof_required ? " This operator needs the first traveller's ID number." : " ID numbers are optional."} We only ever show the last 4
            characters of an ID number.
          </p>
          {chosen.map((s, i) => {
            const p = pax[s.id] ?? emptyPax(s.ladies_only);
            return (
              <fieldset key={s.id} className="rounded-card border border-line bg-surface p-4 shadow-card">
                <legend className="px-1 text-sm font-medium">
                  Seat {s.label} · {s.kind === "sleeper" ? "Sleeper" : "Seater"}
                  {i === 0 && <span className="ml-2 text-xs text-muted">Primary traveller</span>}
                  {s.ladies_only && <span className="ml-2 text-xs" style={{ color: LADIES }}>Reserved for women</span>}
                </legend>
                <div className="grid gap-3 sm:grid-cols-[1fr_90px_auto]">
                  <label className="text-sm">
                    <span className="text-xs text-muted">Full name (as on ID)</span>
                    <input value={p.name} onChange={(e) => setP(s.id, { name: e.target.value })} maxLength={60} autoComplete="off" className={input} />
                  </label>
                  <label className="text-sm">
                    <span className="text-xs text-muted">Age</span>
                    <input value={p.age} onChange={(e) => setP(s.id, { age: e.target.value.replace(/\D/g, "").slice(0, 3) })} inputMode="numeric" className={input} />
                  </label>
                  <div className="text-sm">
                    <span className="text-xs text-muted">Gender</span>
                    <div className="mt-1 flex gap-2" role="radiogroup" aria-label={`Seat ${s.label} gender`}>
                      {(["F", "M"] as const).map((g) => (
                        <button
                          key={g}
                          type="button"
                          role="radio"
                          aria-checked={p.gender === g}
                          disabled={s.ladies_only && g === "M"}
                          onClick={() => setP(s.id, { gender: g })}
                          className={`rounded-btn border px-3 py-2 disabled:opacity-40 ${p.gender === g ? "border-ink bg-ink text-surface" : "border-line"}`}
                        >
                          {g === "F" ? "Female" : "Male"}
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
                <div className="mt-3 grid gap-3 sm:grid-cols-[200px_1fr]">
                  <label className="text-sm">
                    <span className="text-xs text-muted">ID type {i === 0 && resp.id_proof_required ? "" : "(optional)"}</span>
                    <select value={p.id_type} onChange={(e) => setP(s.id, { id_type: e.target.value as Pax["id_type"] })} className={input}>
                      <option value="">None</option>
                      {(Object.keys(ID_TYPE_LABELS) as IdType[]).map((k) => (
                        <option key={k} value={k}>{ID_TYPE_LABELS[k]}</option>
                      ))}
                    </select>
                  </label>
                  <label className="text-sm">
                    <span className="text-xs text-muted">ID number</span>
                    <input
                      value={p.id_number}
                      onChange={(e) => setP(s.id, { id_number: e.target.value.toUpperCase() })}
                      disabled={!p.id_type}
                      maxLength={20}
                      autoComplete="off"
                      className={`${input} font-mono disabled:opacity-50`}
                    />
                  </label>
                </div>
              </fieldset>
            );
          })}
          <label className="block max-w-md text-sm">
            <span className="text-xs text-muted">Email for the ticket (optional)</span>
            <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} maxLength={120} className={input} />
            <span className="text-xs text-muted">The ticket SMS goes to your account&apos;s phone number.</span>
          </label>
          <div className="flex gap-3">
            <button type="button" onClick={() => setStep("seats")} className="rounded-btn px-4 py-2.5 text-primary">
              Back
            </button>
            <button
              type="button"
              onClick={() => {
                const e = detailsError();
                setError(e);
                if (!e) setStep("review");
              }}
              className="rounded-btn bg-primary px-5 py-2.5 font-medium text-primary-fg hover:bg-primary-hover"
            >
              Review
            </button>
          </div>
        </section>
      )}

      {step === "review" && (
        <section className="mx-auto max-w-xl space-y-4">
          <div className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <h2 className="font-semibold">Your trip</h2>
            <p className="mt-2">
              <span className="text-muted">Boarding:</span> {pointLine(trip.boarding_points, boarding)}
            </p>
            <p>
              <span className="text-muted">Dropping:</span> {pointLine(trip.dropping_points, dropping)}
            </p>
            <ul className="mt-3 space-y-1">
              {chosen.map((s) => {
                const p = pax[s.id] ?? emptyPax(false);
                return (
                  <li key={s.id} className="flex justify-between gap-3">
                    <span>
                      Seat {s.label}: {p.name.trim()} ({p.gender}, {p.age})
                      {p.id_type && <span className="text-muted"> · {ID_TYPE_LABELS[p.id_type]} ••••{p.id_number.trim().slice(-4)}</span>}
                    </span>
                    <span>{formatPaise(s.fare_paise)}</span>
                  </li>
                );
              })}
            </ul>
          </div>

          <div className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <dl className="space-y-1.5">
              <Row k={`Bus fare (${chosen.length} ${chosen.length === 1 ? "seat" : "seats"}, includes GST)`} v={formatPaise(fare)} />
              {acceptedFare !== null && acceptedFare !== layoutFare && (
                <p className="text-xs text-warning">The operator updated this fare from {formatPaise(layoutFare)}.</p>
              )}
              <Row
                k={resp.fee_setting.fee_mode === "per_pax" ? `Convenience fee (${formatPaise(resp.fee_setting.amount_paise)} per traveller)` : "Convenience fee"}
                v={formatPaise(fee.fee)}
              />
              <Row k={`GST on fee (${resp.fee_setting.gst_rate_bps / 100}%)`} v={formatPaise(fee.gst)} />
              <div className="border-t border-line pt-2">
                <Row k="Total" v={formatPaise(total)} bold />
              </div>
            </dl>
            <p className="mt-3 rounded-btn bg-bg p-3 text-xs">{resp.fee_setting.note}</p>
          </div>

          <div className="rounded-card border border-line bg-surface p-5 text-sm shadow-card">
            <h3 className="font-medium">Cancellation policy (operator&apos;s)</h3>
            <ul className="mt-2 list-disc space-y-1 pl-5 text-muted">
              {busPolicyLines(trip.cancellation_policy).map((l) => (
                <li key={l}>{l}</li>
              ))}
            </ul>
            <p className="mt-2 text-xs text-muted">
              Charges are a share of the fare. If the operator cancels the bus, you get everything back, including the convenience fee.
            </p>
          </div>

          <div className="flex gap-3">
            <button type="button" onClick={() => setStep("details")} disabled={busy} className="rounded-btn px-4 py-2.5 text-primary">
              Back
            </button>
            <button
              type="button"
              onClick={hold}
              disabled={busy}
              className="flex-1 rounded-btn bg-primary py-3 font-medium text-primary-fg hover:bg-primary-hover disabled:opacity-60"
            >
              {busy ? "Holding your seats…" : acceptedFare !== null ? `Accept new fare: hold seats & pay ${formatPaise(total)}` : `Hold seats & pay ${formatPaise(total)}`}
            </button>
          </div>
          <p className="text-center text-xs text-muted">Seats are held for up to {resp.hold_minutes} minutes while you pay.</p>
        </section>
      )}
    </div>
  );
}

function pointLine(points: BusPoint[], id: string) {
  const p = points.find((x) => x.id === id);
  return p ? `${formatShowTime(p.time)}, ${p.name}` : "Not chosen";
}

function Row({ k, v, bold }: { k: string; v: string; bold?: boolean }) {
  return (
    <div className={`flex justify-between gap-4 ${bold ? "font-semibold" : ""}`}>
      <dt className={bold ? "" : "text-muted"}>{k}</dt>
      <dd>{v}</dd>
    </div>
  );
}

function Legend() {
  const box = "inline-block h-3.5 w-3.5 rounded-sm border";
  return (
    <ul className="flex flex-wrap gap-3 text-xs text-muted">
      <li><span className={`${box} border-success`} /> Available</li>
      <li><span className={`${box} border-primary bg-primary`} /> Selected</li>
      <li><span className={box} style={{ borderColor: LADIES }} /> Women only</li>
      <li><span className={`${box} border-line bg-line`} /> Booked</li>
    </ul>
  );
}

function Deck({
  name,
  driver,
  rows,
  cols,
  seats,
  selected,
  onToggle,
}: {
  name: string | null;
  driver: boolean;
  rows: number;
  cols: number;
  seats: BusSeat[];
  selected: string[];
  onToggle: (s: BusSeat) => void;
}) {
  const sleeper = seats.some((s) => s.kind === "sleeper");
  return (
    <div>
      <div className="mb-2 flex items-center justify-between text-xs text-muted">
        <span>{name}</span>
        <span>{driver ? "Front · Driver" : "Front"}</span>
      </div>
      <div
        className="grid gap-1.5 rounded-card border border-line p-3"
        style={{ gridTemplateColumns: `repeat(${cols}, 2.5rem)`, gridTemplateRows: `repeat(${rows}, ${sleeper ? "4.5rem" : "2.5rem"})` }}
      >
        {seats.map((s) => {
          const on = selected.includes(s.id);
          const label = `Seat ${s.label}, ${s.kind}, ${formatPaise(s.fare_paise)}${s.ladies_only ? ", reserved for women" : ""}${s.available ? "" : ", booked"}`;
          return (
            <button
              key={s.id}
              type="button"
              disabled={!s.available}
              aria-pressed={on}
              aria-label={label}
              title={label}
              onClick={() => onToggle(s)}
              style={{ gridRow: s.row + 1, gridColumn: s.col + 1, ...(s.ladies_only && s.available && !on ? { borderColor: LADIES, color: LADIES } : {}) }}
              className={`flex items-center justify-center rounded-btn border text-xs font-medium transition ${
                !s.available
                  ? "cursor-not-allowed border-line bg-line text-muted"
                  : on
                    ? "border-primary bg-primary text-primary-fg"
                    : "border-success text-success hover:bg-success/10"
              }`}
            >
              {s.label}
            </button>
          );
        })}
      </div>
    </div>
  );
}

function PointPicker({ title, points, value, onChange }: { title: string; points: BusPoint[]; value: string; onChange: (id: string) => void }) {
  return (
    <fieldset className="rounded-card border border-line bg-surface p-4 shadow-card">
      <legend className="px-1 text-sm font-medium">{title}</legend>
      <div className="space-y-2">
        {points.map((p) => (
          <label key={p.id} className={`flex cursor-pointer gap-3 rounded-btn border p-2 text-sm ${value === p.id ? "border-ink" : "border-line"}`}>
            <input type="radio" name={title} value={p.id} checked={value === p.id} onChange={() => onChange(p.id)} className="mt-1" />
            <span>
              <span className="font-medium">{formatShowTime(p.time)}</span> · {p.name}
              <span className="block text-xs text-muted">{[p.landmark, p.address].filter(Boolean).join(", ")}</span>
            </span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}
