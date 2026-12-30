import { router, Stack } from "expo-router";
import { useEffect, useState } from "react";
import { ScrollView, StyleSheet, Text, View } from "react-native";
import { apiErrorMessage, formatPaise, type Booking, type Checkout } from "@bookmyseat/types";
import { Button, ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { payWithRazorpay, razorpayAvailable } from "@/lib/razorpay";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export type Held = { booking: Booking; checkout: Checkout };

/** Pays a payment order (Razorpay, or the dev simulator) and verifies it with the API. */
export function usePayment(bookingId: string, checkout: Checkout, onDone: () => void) {
  const { user } = useAppState();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const fake = checkout.provider === "fake";

  async function verify(paymentId: string, signature: string) {
    const { data, error: err, response } = await api.POST("/api/v1/bookings/{bookingId}/verify", {
      params: { path: { bookingId } },
      body: { razorpay_payment_id: paymentId, razorpay_signature: signature },
    });
    if (data || response.status === 202 || response.status === 502) {
      onDone();
      return;
    }
    setError(apiErrorMessage(err, "Payment could not be verified"));
  }

  async function pay() {
    setBusy(true);
    setError(null);
    try {
      if (fake) {
        const { data, error: err } = await api.POST("/api/v1/dev/razorpay/simulate", { body: { booking_id: bookingId, event: "payment.captured" } });
        if (!data?.checkout) return setError(apiErrorMessage(err, "Dev simulator unavailable: set DEV_WEBHOOK_SIM=true on the API"));
        return await verify(data.checkout.razorpay_payment_id, data.checkout.razorpay_signature);
      }
      const out = await payWithRazorpay(checkout, user?.phone);
      if (out.kind === "paid") await verify(out.paymentId, out.signature);
      else if (out.kind === "failed") setError(out.message);
      else if (out.kind === "unavailable") setError("Razorpay needs the development build (not Expo Go). See README.");
    } catch {
      setError("Network error. Try again.");
    } finally {
      setBusy(false);
    }
  }

  return { busy, setBusy, error, setError, fake, pay };
}

/** Review & pay for a held booking (movie seats, event tickets or a restaurant deposit). */
export function CheckoutView({ held, onRelease, changeLabel = "Change seats" }: { held: Held; onRelease: () => void; changeLabel?: string }) {
  const { booking: b, checkout } = held;
  const [left, setLeft] = useState(() => secondsLeft(b.hold_expires_at));
  const { busy, error, fake, pay } = usePayment(b.id, checkout, () => router.replace({ pathname: "/booking/[id]", params: { id: b.id } }));
  const table = b.vertical === "restaurant";
  const bus = b.vertical === "bus";
  const flight = b.vertical === "flight";
  const native = razorpayAvailable();

  useEffect(() => {
    const t = setInterval(() => setLeft(secondsLeft(b.hold_expires_at)), 1000);
    return () => clearInterval(t);
  }, [b.hold_expires_at]);

  const expired = left <= 0;
  return (
    <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg }}>
      <Stack.Screen options={{ title: "Review & pay" }} />
      <View style={styles.card}>
        <Text style={[type.caption, { color: left < 60 ? colors.danger : colors.muted }]}>
          {expired ? "Hold expired. Go back and pick again." : `Held for ${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`}
        </Text>
        <Text style={[type.heading, { marginTop: spacing.sm }]}>{b.show.title}</Text>
        <Text style={type.caption}>{b.seats.map((s) => s.label).join(", ")}</Text>
        <Line
          k={
            table
              ? `Deposit (${b.seat_count} ${b.seat_count === 1 ? "guest" : "guests"})`
              : bus
                ? `Bus fare (${b.seat_count} ${b.seat_count === 1 ? "seat" : "seats"})`
                : flight
                  ? `Air fare (${b.flight?.fares.length === 1 ? "1 traveller" : `${b.flight?.fares.length} travellers`})`
                  : `Tickets (${b.seat_count})`
          }
          v={formatPaise(b.ticket_amount_paise)}
        />
        <Line k="Convenience fee" v={formatPaise(b.fee_paise)} />
        <Line k="GST on fee (18%)" v={formatPaise(b.fee_gst_paise)} />
        <Line k="Total" v={formatPaise(b.total_paise)} bold />
        {b.vertical === "event" && b.ticket_gst.length > 0 && (
          <Text style={[type.caption, { marginTop: spacing.sm }]}>
            Tickets include GST {b.ticket_gst.map((g) => `${g.rate_bps / 100}% ${formatPaise(g.gst_paise)}`).join(" · ")}
          </Text>
        )}
        <Text style={[type.caption, { marginTop: spacing.sm }]}>
          {table
            ? "The deposit includes GST and is deducted from your bill at the restaurant. The convenience fee isn't refunded if you cancel."
            : bus
              ? `The fare includes GST, as the operator charges it. ${b.bus?.fee.note ?? ""}`
              : flight
                ? `The fare includes taxes and GST, as the airline charges it. ${b.flight?.fee.note ?? ""}`
                : "Ticket prices include GST. The convenience fee isn't refunded if you cancel."}
        </Text>
      </View>
      {error && <ErrorText>{error}</ErrorText>}
      <View style={{ marginTop: spacing.lg, gap: spacing.sm }}>
        <Button title={fake ? `Pay ${formatPaise(b.total_paise)} (test)` : `Pay ${formatPaise(b.total_paise)}`} onPress={pay} loading={busy} disabled={expired || (!fake && !native)} />
        <Button title={changeLabel} variant="ghost" onPress={onRelease} disabled={busy} />
      </View>
      {fake && <Text style={[type.caption, styles.note]}>Dev mode (PAYMENT_PROVIDER=fake): payment goes through the signed-webhook simulator. No money moves.</Text>}
      {!fake && !native && (
        <Text style={[type.caption, styles.note]}>Razorpay Checkout is a native module. Use the EAS development build to pay (README step 6).</Text>
      )}
    </ScrollView>
  );
}

function Line({ k, v, bold }: { k: string; v: string; bold?: boolean }) {
  return (
    <View style={{ flexDirection: "row", justifyContent: "space-between", marginTop: spacing.sm }}>
      <Text style={[type.body, bold && { fontWeight: "700" }]}>{k}</Text>
      <Text style={[type.body, bold && { fontWeight: "700" }]}>{v}</Text>
    </View>
  );
}

function secondsLeft(iso: string) {
  return Math.max(0, Math.floor((Date.parse(iso) - Date.now()) / 1000));
}

const styles = StyleSheet.create({
  card: { backgroundColor: colors.surface, borderRadius: radius.card, padding: spacing.lg, borderWidth: 1, borderColor: colors.line },
  note: { marginTop: spacing.lg, padding: spacing.md, backgroundColor: "#fff7ed", borderRadius: radius.btn, color: colors.warning },
});
