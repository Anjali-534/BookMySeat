import { Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, ScrollView, StyleSheet, Text, TextInput, View } from "react-native";
import {
  apiErrorCode,
  apiErrorMessage,
  CABIN_LABELS,
  flightFareLines,
  flightPaxError,
  flightRuleLines,
  formatPaise,
  gstRateLabel,
  PAX_TITLES,
  PAX_TYPE_LABELS,
  todayIST,
  type FlightOfferResponse,
  type FlightPassengerInput,
  type FlightPaxForm,
} from "@bookmyseat/types";
import { CheckoutView, type Held } from "@/components/Checkout";
import { Chip } from "@/components/EventsHome";
import { FlightLegs, PayRow } from "@/components/FlightTicket";
import { Button, ErrorText } from "@/components/ui";
import { api, newIdempotencyKey } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

/** Travellers (names as on ID) → review (fare breakdown, visible fee + GST, rules) → hold → pay. */
export default function FlightBook() {
  const { offerId } = useLocalSearchParams<{ offerId: string }>();
  const [resp, setResp] = useState<FlightOfferResponse | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [step, setStep] = useState<"details" | "review">("details");
  const [pax, setPax] = useState<FlightPaxForm[]>([]);
  const [oldFare, setOldFare] = useState<number | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [held, setHeld] = useState<Held | null>(null);
  const key = useRef<string | null>(null);

  const reload = useCallback(async (): Promise<FlightOfferResponse | null> => {
    if (!offerId) return null;
    const { data, error: err } = await api
      .GET("/api/v1/flights/offers/{offerId}", { params: { path: { offerId } } })
      .catch(() => ({ data: undefined, error: undefined }));
    if (data) {
      setResp(data);
      setPax((p) => (p.length > 0 ? p : data.offer.fares.map((f) => ({ type: f.pax_type, title: "", first_name: "", last_name: "", dob: "" }))));
    } else setLoadError(apiErrorMessage(err, "We can't reach the airline right now. Try again in a few minutes."));
    return data ?? null;
  }, [offerId]);

  useEffect(() => {
    reload();
  }, [reload]);

  if (!resp) {
    return loadError ? (
      <View style={{ padding: spacing.lg }}><ErrorText>{loadError}</ErrorText></View>
    ) : (
      <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />
    );
  }

  const { offer: o, fee, fee_setting: fs } = resp;
  const travelDate = todayIST(new Date(o.segments[0]!.departs_at));
  const setP = (i: number, patch: Partial<FlightPaxForm>) => setPax((ps) => ps.map((p, j) => (j === i ? { ...p, ...patch } : p)));
  const label = (i: number) => `${PAX_TYPE_LABELS[pax[i]!.type]} ${pax.slice(0, i + 1).filter((p) => p.type === pax[i]!.type).length}`;

  async function hold() {
    setError(null);
    setNotice(null);
    setBusy(true);
    key.current ??= newIdempotencyKey();
    const { data, error: err, response } = await api
      .POST("/api/v1/flights/holds", {
        params: { header: { "Idempotency-Key": key.current } },
        body: {
          offer_id: o.id,
          expected_fare_paise: o.total_paise,
          passengers: pax.map((p) => ({
            type: p.type,
            title: p.title as FlightPassengerInput["title"],
            first_name: p.first_name.trim(),
            last_name: p.last_name.trim(),
            ...(p.type === "adult" ? {} : { dob: p.dob }),
          })),
        },
      })
      .catch(() => ({ data: undefined, error: undefined, response: undefined }));
    setBusy(false);
    // No answer: keep the key, so trying again can't make a second booking.
    if (!response) return setError("Network error. Try again.");
    key.current = null;
    if (data) return setHeld({ booking: data.booking, checkout: data.checkout });
    if (apiErrorCode(err) === "fare_changed") {
      const before = o.total_paise;
      const fresh = await reload();
      if (fresh && fresh.offer.total_paise !== before) setOldFare(before);
      return setNotice(`${apiErrorMessage(err)} Check the new total and continue if you're happy with it.`);
    }
    if (response.status === 422) setStep("details");
    setError(apiErrorMessage(err));
  }

  async function release() {
    if (!held) return;
    await api.POST("/api/v1/bookings/{bookingId}/release", { params: { path: { bookingId: held.booking.id } } }).catch(() => undefined);
    setHeld(null);
    setOldFare(null);
    await reload();
    setStep("details");
  }

  if (held) return <CheckoutView held={held} onRelease={release} changeLabel="Change travellers" />;

  return (
    <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg, gap: spacing.lg }} keyboardShouldPersistTaps="handled">
      <Stack.Screen options={{ title: step === "details" ? "Travellers" : "Review" }} />
      <View style={styles.card}>
        <Text style={type.caption}>{CABIN_LABELS[o.cabin]} · {o.fare_name}</Text>
        <Text style={type.heading}>{o.segments[0]!.from_city} → {o.segments[o.segments.length - 1]!.to_city}</Text>
        <FlightLegs segments={o.segments} />
        <Text style={[type.caption, { marginTop: spacing.md }]}>Baggage per traveller: {o.baggage.checkin_kg} kg check-in, {o.baggage.cabin_kg} kg cabin</Text>
      </View>
      {notice && <Text style={[type.caption, styles.notice]}>{notice}</Text>}

      {step === "details" && (
        <>
          <Text style={[type.caption, styles.notice]}>
            Enter each name exactly as on the traveller&apos;s photo ID: airlines may refuse boarding when it doesn&apos;t match. Only one name on the ID? Enter it in both boxes.
          </Text>
          {pax.map((p, i) => (
            <View key={i} style={styles.card}>
              <Text style={[type.body, { fontWeight: "600" }]}>{label(i)}</Text>
              <View style={{ flexDirection: "row", gap: spacing.sm, marginTop: spacing.sm }}>
                {PAX_TITLES[p.type].map((t) => (
                  <Chip key={t} label={t === "Mstr" ? "Master" : t} active={p.title === t} onPress={() => setP(i, { title: t })} />
                ))}
              </View>
              <TextInput value={p.first_name} onChangeText={(v) => setP(i, { first_name: v })} placeholder="First and middle name" placeholderTextColor={colors.muted} maxLength={40} autoCorrect={false} style={styles.input} />
              <TextInput value={p.last_name} onChangeText={(v) => setP(i, { last_name: v })} placeholder="Last name" placeholderTextColor={colors.muted} maxLength={40} autoCorrect={false} style={styles.input} />
              {p.type !== "adult" && (
                <TextInput
                  value={p.dob}
                  onChangeText={(v) => setP(i, { dob: v })}
                  placeholder="Date of birth: YYYY-MM-DD"
                  placeholderTextColor={colors.muted}
                  keyboardType="numbers-and-punctuation"
                  maxLength={10}
                  style={styles.input}
                />
              )}
            </View>
          ))}
          {error && <ErrorText>{error}</ErrorText>}
          <Button
            title="Review"
            onPress={() => {
              const e = flightPaxError(pax, travelDate);
              setError(e);
              if (!e) setStep("review");
            }}
          />
        </>
      )}

      {step === "review" && (
        <>
          <View style={styles.card}>
            <Text style={type.heading}>Travellers</Text>
            {pax.map((p, i) => <PayRow key={i} k={`${p.title} ${p.first_name.trim()} ${p.last_name.trim()}`} v={label(i)} />)}
          </View>
          <View style={styles.card}>
            <PayRow k={`Air fare (${pax.length} ${pax.length === 1 ? "traveller" : "travellers"})`} v={formatPaise(o.total_paise)} />
            {flightFareLines(o.fares).map((l) => <PayRow key={l.label} sub k={l.label} v={formatPaise(l.paise)} />)}
            {oldFare !== null && <Text style={[type.caption, { color: colors.warning }]}>The airline changed this fare from {formatPaise(oldFare)}.</Text>}
            <PayRow k={fs.fee_mode === "per_pax" ? `Convenience fee (${formatPaise(fs.amount_paise)} per traveller)` : "Convenience fee"} v={formatPaise(fee.fee_paise)} />
            <PayRow k={`GST on fee (${gstRateLabel(fee.fee_gst_rate_bps)})`} v={formatPaise(fee.fee_gst_paise)} />
            <PayRow k="Total" v={formatPaise(resp.total_paise)} bold />
            <Text style={[type.caption, { marginTop: spacing.md }]}>{fs.note}</Text>
          </View>
          <View style={styles.card}>
            <Text style={type.heading}>Cancellation rules (airline&apos;s)</Text>
            {flightRuleLines(o.rules).map((l) => <Text key={l} style={[type.caption, { marginTop: spacing.xs }]}>• {l}</Text>)}
            <Text style={[type.caption, { marginTop: spacing.sm }]}>If the airline cancels the flight, you get everything back, including the convenience fee.</Text>
          </View>
          {!o.holdable && (
            <Text style={[type.caption, styles.notice]}>
              The airline can&apos;t hold this fare while you pay. If it rises before your ticket is issued, we&apos;ll ask you first: you&apos;ll have {resp.top_up_minutes} minutes
              to pay the difference or get everything back.
            </Text>
          )}
          {error && <ErrorText>{error}</ErrorText>}
          <Button title={`${oldFare !== null ? "Accept new fare & pay" : "Continue to pay"} ${formatPaise(resp.total_paise)}`} onPress={hold} loading={busy} />
          <Text style={[type.caption, { textAlign: "center" }]}>
            {o.holdable ? "The airline holds your seats and fare" : "Your booking is kept"} for up to {resp.hold_minutes} minutes while you pay.
          </Text>
          <Button title="Back" variant="ghost" onPress={() => setStep("details")} disabled={busy} />
        </>
      )}
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  card: { backgroundColor: colors.surface, borderRadius: radius.card, padding: spacing.lg, borderWidth: 1, borderColor: colors.line },
  notice: { padding: spacing.md, backgroundColor: "#fff7ed", borderRadius: radius.btn, color: colors.warning },
  input: {
    marginTop: spacing.sm, borderWidth: 1, borderColor: colors.line, borderRadius: radius.btn, paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm, fontSize: 15, color: colors.ink, backgroundColor: colors.surface,
  },
});
