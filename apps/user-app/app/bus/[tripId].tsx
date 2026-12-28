import { Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { ActivityIndicator, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from "react-native";
import {
  apiErrorCode,
  apiErrorMessage,
  busPolicyLines,
  formatPaise,
  formatShowDate,
  formatShowTime,
  ID_TYPE_LABELS,
  travelFeePreview,
  tripDuration,
  type BusPassengerInput,
  type BusPoint,
  type BusSeat,
  type BusTripResponse,
} from "@bookmyseat/types";
import { CheckoutView, type Held } from "@/components/Checkout";
import { Chip } from "@/components/EventsHome";
import { Button, ErrorText } from "@/components/ui";
import { api, newIdempotencyKey } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

type IdType = NonNullable<BusPassengerInput["id_type"]>;
type Pax = { name: string; age: string; gender: "" | "M" | "F"; id_type: "" | IdType; id_number: string };
type Step = "seats" | "details" | "review";

const LADIES = "#db2777";
const CELL = 38;
const emptyPax = (ladies: boolean): Pax => ({ name: "", age: "", gender: ladies ? "F" : "", id_type: "", id_number: "" });

/** Seat map → points → travellers (names as on ID) → review (fare, visible fee + GST, policy) → hold → pay. */
export default function BusTrip() {
  const { tripId } = useLocalSearchParams<{ tripId: string }>();
  const [resp, setResp] = useState<BusTripResponse | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [step, setStep] = useState<Step>("seats");
  const [selected, setSelected] = useState<string[]>([]);
  const [pax, setPax] = useState<Record<string, Pax>>({});
  const [boarding, setBoarding] = useState("");
  const [dropping, setDropping] = useState("");
  const [acceptedFare, setAcceptedFare] = useState<number | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [held, setHeld] = useState<Held | null>(null);
  const key = useRef<string | null>(null);

  const reload = useCallback(async (): Promise<BusTripResponse | null> => {
    if (!tripId) return null;
    const { data, error: err } = await api
      .GET("/api/v1/bus/trips/{tripId}", { params: { path: { tripId } } })
      .catch(() => ({ data: undefined, error: undefined }));
    if (data) setResp(data);
    else setLoadError(apiErrorMessage(err, "We can't reach the operator right now. Try again in a few minutes."));
    return data ?? null;
  }, [tripId]);

  useEffect(() => {
    reload();
  }, [reload]);

  if (!resp) return loadError ? <ErrorText>{loadError}</ErrorText> : <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />;

  const layout = resp.layout;
  const trip = layout.trip;
  const seatById = new Map(layout.seats.map((s) => [s.id, s]));
  const chosen = selected.map((id) => seatById.get(id)).filter((s): s is BusSeat => !!s);
  const layoutFare = chosen.reduce((a, s) => a + s.fare_paise, 0);
  const fare = acceptedFare ?? layoutFare;
  const fee = travelFeePreview(resp.fee_setting, chosen.length);
  const total = fare + fee.fee + fee.gst;
  const r = resp;

  function toggle(s: BusSeat) {
    setNotice(null);
    setAcceptedFare(null);
    if (selected.includes(s.id)) return setSelected(selected.filter((x) => x !== s.id));
    if (selected.length >= r.max_seats) return setNotice(`You can book up to ${r.max_seats} seats at a time.`);
    setSelected([...selected, s.id]);
    setPax((p) => (p[s.id] ? p : { ...p, [s.id]: emptyPax(s.ladies_only) }));
  }
  const setP = (id: string, patch: Partial<Pax>) => setPax((p) => ({ ...p, [id]: { ...(p[id] ?? emptyPax(false)), ...patch } }));

  function detailsError(): string | null {
    for (const [i, s] of chosen.entries()) {
      const p = pax[s.id] ?? emptyPax(s.ladies_only);
      const who = `Seat ${s.label}`;
      if (p.name.trim().length < 2) return `${who}: enter the name exactly as on the traveller's ID`;
      const age = Number(p.age);
      if (!Number.isInteger(age) || age < 1 || age > 120) return `${who}: enter an age from 1 to 120`;
      if (!p.gender) return `${who}: pick a gender`;
      if (s.ladies_only && p.gender !== "F") return `${who} is reserved for women`;
      if ((p.id_type && !p.id_number.trim()) || (!p.id_type && p.id_number.trim())) return `${who}: give both the ID type and number, or neither`;
      if (i === 0 && r.id_proof_required && !p.id_type) return "This operator needs the first traveller's ID";
    }
    return null;
  }

  async function freeSeatsOnly() {
    const fresh = await reload();
    if (fresh) {
      const free = new Set(fresh.layout.seats.filter((s) => s.available).map((s) => s.id));
      setSelected((sel) => sel.filter((id) => free.has(id)));
    }
  }

  async function hold() {
    setError(null);
    setNotice(null);
    setBusy(true);
    key.current ??= newIdempotencyKey();
    const { data, error: err, response } = await api
      .POST("/api/v1/bus/holds", {
        params: { header: { "Idempotency-Key": key.current } },
        body: {
          trip_id: trip.id,
          boarding_point_id: boarding,
          dropping_point_id: dropping,
          expected_fare_paise: fare,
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
      })
      .catch(() => ({ data: undefined, error: undefined, response: undefined }));
    setBusy(false);
    key.current = null;
    if (data) return setHeld({ booking: data.booking, checkout: data.checkout });
    const code = apiErrorCode(err);
    if (code === "fare_changed") {
      const next = Number((err as { error?: { details?: { new_fare_paise?: unknown } } })?.error?.details?.new_fare_paise);
      await reload();
      if (Number.isFinite(next) && next > 0) setAcceptedFare(next);
      return setNotice(`${apiErrorMessage(err)} Check the new total and continue if you're happy with it.`);
    }
    if (code === "seats_unavailable") {
      await freeSeatsOnly();
      setAcceptedFare(null);
      setStep("seats");
      return setError(apiErrorMessage(err));
    }
    if (response?.status === 422) setStep("details");
    setError(apiErrorMessage(err, "Network error. Try again."));
  }

  async function release() {
    if (!held) return;
    await api.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } }).catch(() => undefined);
    setHeld(null);
    setAcceptedFare(null);
    await freeSeatsOnly();
    setStep("seats");
  }

  if (held) return <CheckoutView held={held} onRelease={release} />;

  const decks = layout.decks > 1 ? (["lower", "upper"] as const) : (["lower"] as const);
  const canDetails = chosen.length > 0 && !!boarding && !!dropping;

  return (
    <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg, gap: spacing.lg }} keyboardShouldPersistTaps="handled">
      <Stack.Screen options={{ title: step === "seats" ? "Choose seats" : step === "details" ? "Travellers" : "Review" }} />
      <View style={styles.card}>
        <Text style={type.caption}>{trip.bus_type}</Text>
        <Text style={type.heading}>{trip.operator}</Text>
        <Text style={[type.body, { marginTop: spacing.xs }]}>
          {trip.origin} → {trip.destination}
        </Text>
        <Text style={type.caption}>
          {formatShowDate(trip.departs_at)}, {formatShowTime(trip.departs_at)} · {tripDuration(trip.departs_at, trip.arrives_at)}
        </Text>
      </View>
      {notice && <Text style={[type.caption, styles.notice]}>{notice}</Text>}
      {error && <ErrorText>{error}</ErrorText>}

      {step === "seats" && (
        <>
          <View style={styles.card}>
            <Legend />
            <ScrollView horizontal contentContainerStyle={{ gap: spacing.lg, marginTop: spacing.md }}>
              {decks.map((deck) => (
                <View key={deck}>
                  <Text style={[type.caption, { marginBottom: spacing.xs }]}>
                    {layout.decks > 1 ? (deck === "lower" ? "Lower deck" : "Upper deck") : "Seats"} · front ↑
                  </Text>
                  {Array.from({ length: layout.rows }, (_, row) => (
                    <View key={row} style={{ flexDirection: "row" }}>
                      {Array.from({ length: layout.cols }, (_, col) => {
                        const s = layout.seats.find((x) => x.deck === deck && x.row === row && x.col === col);
                        if (!s) return <View key={col} style={{ width: CELL + 6 }} />;
                        const on = selected.includes(s.id);
                        const tall = s.kind === "sleeper";
                        return (
                          <Pressable
                            key={col}
                            onPress={() => toggle(s)}
                            disabled={!s.available}
                            accessibilityRole="button"
                            accessibilityState={{ selected: on, disabled: !s.available }}
                            accessibilityLabel={`Seat ${s.label}, ${s.kind}, ${formatPaise(s.fare_paise)}${s.ladies_only ? ", reserved for women" : ""}${s.available ? "" : ", booked"}`}
                            style={[
                              styles.seat,
                              { height: tall ? CELL * 1.8 : CELL },
                              !s.available
                                ? { backgroundColor: colors.line, borderColor: colors.line }
                                : on
                                  ? { backgroundColor: colors.primary, borderColor: colors.primary }
                                  : { borderColor: s.ladies_only ? LADIES : colors.success },
                            ]}
                          >
                            <Text style={{ fontSize: 11, fontWeight: "600", color: !s.available ? colors.muted : on ? colors.primaryFg : s.ladies_only ? LADIES : colors.success }}>
                              {s.label}
                            </Text>
                          </Pressable>
                        );
                      })}
                    </View>
                  ))}
                </View>
              ))}
            </ScrollView>
          </View>
          <Points title="Boarding point" points={trip.boarding_points} value={boarding} onChange={setBoarding} />
          <Points title="Dropping point" points={trip.dropping_points} value={dropping} onChange={setDropping} />
          <View style={styles.card}>
            <Text style={type.caption}>{chosen.length === 0 ? "No seats picked yet" : `Seats ${chosen.map((s) => s.label).join(", ")}`}</Text>
            <Text style={type.heading}>{formatPaise(layoutFare)}</Text>
            <Text style={type.caption}>Fare as the operator charges it (includes GST). The fee is shown before you pay.</Text>
          </View>
          <Button
            title={chosen.length === 0 ? "Pick seats" : !boarding || !dropping ? "Pick boarding and dropping points" : "Continue"}
            onPress={() => { setError(null); setStep("details"); }}
            disabled={!canDetails}
          />
        </>
      )}

      {step === "details" && (
        <>
          <Text style={[type.caption, styles.notice]}>
            Enter each name exactly as on the traveller&apos;s photo ID: the operator may check it when you board.
            {r.id_proof_required ? " This operator needs the first traveller's ID number." : " ID numbers are optional."} We only ever show the last 4 characters.
          </Text>
          {chosen.map((s, i) => {
            const p = pax[s.id] ?? emptyPax(s.ladies_only);
            return (
              <View key={s.id} style={styles.card}>
                <Text style={[type.body, { fontWeight: "600" }]}>
                  Seat {s.label}
                  {i === 0 ? " · Primary traveller" : ""}
                </Text>
                {s.ladies_only && <Text style={{ color: LADIES, fontSize: 12 }}>Reserved for women</Text>}
                <TextInput
                  value={p.name}
                  onChangeText={(v) => setP(s.id, { name: v })}
                  placeholder="Full name (as on ID)"
                  placeholderTextColor={colors.muted}
                  maxLength={60}
                  autoCorrect={false}
                  style={styles.input}
                />
                <TextInput
                  value={p.age}
                  onChangeText={(v) => setP(s.id, { age: v.replace(/\D/g, "").slice(0, 3) })}
                  placeholder="Age"
                  placeholderTextColor={colors.muted}
                  keyboardType="number-pad"
                  style={styles.input}
                />
                <View style={{ flexDirection: "row", gap: spacing.sm, marginTop: spacing.sm }}>
                  <Chip label="Female" active={p.gender === "F"} onPress={() => setP(s.id, { gender: "F" })} />
                  {!s.ladies_only && <Chip label="Male" active={p.gender === "M"} onPress={() => setP(s.id, { gender: "M" })} />}
                </View>
                <Text style={[type.caption, { marginTop: spacing.md }]}>ID {i === 0 && r.id_proof_required ? "" : "(optional)"}</Text>
                <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm, marginTop: spacing.xs }}>
                  <Chip label="None" active={!p.id_type} onPress={() => setP(s.id, { id_type: "", id_number: "" })} />
                  {(Object.keys(ID_TYPE_LABELS) as IdType[]).map((k) => (
                    <Chip key={k} label={ID_TYPE_LABELS[k]} active={p.id_type === k} onPress={() => setP(s.id, { id_type: k })} />
                  ))}
                </ScrollView>
                {!!p.id_type && (
                  <TextInput
                    value={p.id_number}
                    onChangeText={(v) => setP(s.id, { id_number: v.toUpperCase() })}
                    placeholder={`${ID_TYPE_LABELS[p.id_type]} number`}
                    placeholderTextColor={colors.muted}
                    autoCapitalize="characters"
                    autoCorrect={false}
                    maxLength={20}
                    style={styles.input}
                  />
                )}
              </View>
            );
          })}
          <Button
            title="Review"
            onPress={() => {
              const e = detailsError();
              setError(e);
              if (!e) setStep("review");
            }}
          />
          <Button title="Back to seats" variant="ghost" onPress={() => setStep("seats")} />
        </>
      )}

      {step === "review" && (
        <>
          <View style={styles.card}>
            <Text style={type.heading}>Your trip</Text>
            <Text style={[type.body, { marginTop: spacing.sm }]}>Boarding: {pointLine(trip.boarding_points, boarding)}</Text>
            <Text style={type.body}>Dropping: {pointLine(trip.dropping_points, dropping)}</Text>
            {chosen.map((s) => {
              const p = pax[s.id] ?? emptyPax(false);
              return (
                <Row key={s.id} k={`Seat ${s.label}: ${p.name.trim()} (${p.gender}, ${p.age})${p.id_type ? ` · ${ID_TYPE_LABELS[p.id_type]} ••••${p.id_number.trim().slice(-4)}` : ""}`} v={formatPaise(s.fare_paise)} />
              );
            })}
          </View>
          <View style={styles.card}>
            <Row k={`Bus fare (${chosen.length} ${chosen.length === 1 ? "seat" : "seats"}, includes GST)`} v={formatPaise(fare)} />
            {acceptedFare !== null && acceptedFare !== layoutFare && (
              <Text style={[type.caption, { color: colors.warning }]}>The operator updated this fare from {formatPaise(layoutFare)}.</Text>
            )}
            <Row k={r.fee_setting.fee_mode === "per_pax" ? `Convenience fee (${formatPaise(r.fee_setting.amount_paise)} per traveller)` : "Convenience fee"} v={formatPaise(fee.fee)} />
            <Row k={`GST on fee (${r.fee_setting.gst_rate_bps / 100}%)`} v={formatPaise(fee.gst)} />
            <Row k="Total" v={formatPaise(total)} bold />
            <Text style={[type.caption, { marginTop: spacing.md }]}>{r.fee_setting.note}</Text>
          </View>
          <View style={styles.card}>
            <Text style={type.heading}>Cancellation policy (operator&apos;s)</Text>
            {busPolicyLines(trip.cancellation_policy).map((l) => (
              <Text key={l} style={[type.caption, { marginTop: spacing.xs }]}>• {l}</Text>
            ))}
            <Text style={[type.caption, { marginTop: spacing.sm }]}>If the operator cancels the bus, you get everything back, including the convenience fee.</Text>
          </View>
          <Button
            title={acceptedFare !== null ? `Accept new fare & pay ${formatPaise(total)}` : `Hold seats & pay ${formatPaise(total)}`}
            onPress={hold}
            loading={busy}
          />
          <Text style={[type.caption, { textAlign: "center" }]}>Seats are held for up to {r.hold_minutes} minutes while you pay.</Text>
          <Button title="Back" variant="ghost" onPress={() => setStep("details")} disabled={busy} />
        </>
      )}
    </ScrollView>
  );
}

function pointLine(points: BusPoint[], id: string) {
  const p = points.find((x) => x.id === id);
  return p ? `${formatShowTime(p.time)}, ${p.name}` : "Not chosen";
}

function Points({ title, points, value, onChange }: { title: string; points: BusPoint[]; value: string; onChange: (id: string) => void }) {
  return (
    <View style={styles.card}>
      <Text style={type.heading}>{title}</Text>
      {points.map((p) => (
        <Pressable
          key={p.id}
          onPress={() => onChange(p.id)}
          accessibilityRole="radio"
          accessibilityState={{ checked: value === p.id }}
          style={[styles.point, value === p.id && { borderColor: colors.ink }]}
        >
          <Text style={[type.body, { fontWeight: "600" }]}>
            {formatShowTime(p.time)} · {p.name}
          </Text>
          <Text style={type.caption}>{[p.landmark, p.address].filter(Boolean).join(", ")}</Text>
        </Pressable>
      ))}
    </View>
  );
}

function Legend() {
  const box = (style: object) => <View style={[{ width: 12, height: 12, borderRadius: 3, borderWidth: 1 }, style]} />;
  const item = (el: ReactNode, label: string) => (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
      {el}
      <Text style={type.caption}>{label}</Text>
    </View>
  );
  return (
    <View style={{ flexDirection: "row", flexWrap: "wrap", gap: spacing.md }}>
      {item(box({ borderColor: colors.success }), "Available")}
      {item(box({ borderColor: colors.primary, backgroundColor: colors.primary }), "Selected")}
      {item(box({ borderColor: LADIES }), "Women only")}
      {item(box({ borderColor: colors.line, backgroundColor: colors.line }), "Booked")}
    </View>
  );
}

function Row({ k, v, bold }: { k: string; v: string; bold?: boolean }) {
  const text = [type.body, bold && { fontWeight: "700" as const }];
  return (
    <View style={{ flexDirection: "row", justifyContent: "space-between", gap: spacing.md, marginTop: spacing.sm }}>
      <Text style={[text, { flexShrink: 1 }]}>{k}</Text>
      <Text style={text}>{v}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  card: { backgroundColor: colors.surface, borderRadius: radius.card, padding: spacing.lg, borderWidth: 1, borderColor: colors.line },
  notice: { padding: spacing.md, backgroundColor: "#fff7ed", borderRadius: radius.btn, color: colors.warning },
  seat: { width: CELL, margin: 3, borderRadius: radius.sm, borderWidth: 1.5, alignItems: "center", justifyContent: "center" },
  point: { marginTop: spacing.sm, padding: spacing.md, borderRadius: radius.btn, borderWidth: 1, borderColor: colors.line },
  input: {
    marginTop: spacing.sm, borderWidth: 1, borderColor: colors.line, borderRadius: radius.btn, paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm, fontSize: 15, color: colors.ink, backgroundColor: colors.surface,
  },
});
