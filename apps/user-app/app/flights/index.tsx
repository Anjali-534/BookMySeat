import { Ionicons } from "@expo/vector-icons";
import { router, Stack } from "expo-router";
import { useEffect, useMemo, useState } from "react";
import { FlatList, Modal, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from "react-native";
import {
  apiErrorMessage,
  CABIN_LABELS,
  DEPARTURE_WINDOWS,
  FLIGHT_MAX_ADVANCE_DAYS,
  flightTrip,
  formatDateOnly,
  formatPaise,
  formatShowDate,
  formatShowTime,
  groupFlightOffers,
  istHour,
  istToday,
  partyError,
  partyLabel,
  tripDuration,
  type Airport,
  type FlightCabin,
  type FlightSearchResponse,
} from "@bookmyseat/types";
import { Chip } from "@/components/EventsHome";
import { Button, EmptyState, ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

const DAYS = 30; // date chips shown; any later day can be typed
type Sort = "price" | "departure" | "duration";
const SORTS: { key: Sort; label: string }[] = [
  { key: "price", label: "Cheapest" },
  { key: "departure", label: "Earliest" },
  { key: "duration", label: "Fastest" },
];

const dayChip = (date: string, i: number) => (i === 0 ? "Today" : i === 1 ? "Tomorrow" : formatDateOnly(date));

/** Flight search (airports, date, travellers, cabin) and the day's flights with every fare. */
export default function FlightSearch() {
  const days = useMemo(() => Array.from({ length: DAYS }, (_, i) => istToday(i)), []);
  const [from, setFrom] = useState<Airport | null>(null);
  const [to, setTo] = useState<Airport | null>(null);
  const [date, setDate] = useState(days[1] ?? istToday(1));
  const [later, setLater] = useState("");
  const [party, setParty] = useState({ adults: 1, children: 0, infants: 0 });
  const [cabin, setCabin] = useState<FlightCabin>("economy");
  const [picking, setPicking] = useState<"from" | "to" | null>(null);
  const [res, setRes] = useState<FlightSearchResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [nonStop, setNonStop] = useState(false);
  const [refundable, setRefundable] = useState(false);
  const [windows, setWindows] = useState<Set<string>>(new Set());
  const [sort, setSort] = useState<Sort>("price");

  /** A changed search makes the shown fares wrong: clear them. */
  const change = (fn: () => void) => {
    fn();
    setRes(null);
    setError(null);
  };

  async function search() {
    if (!from || !to) return setError("Pick where you're flying from and to");
    if (from.code === to.code) return setError("Pick two different airports");
    const bad = partyError(party.adults, party.children, party.infants);
    if (bad) return setError(bad);
    if (date < istToday() || date > istToday(FLIGHT_MAX_ADVANCE_DAYS)) return setError("Pick a travel date from today to 11 months ahead");
    setError(null);
    setLoading(true);
    const { data, error: err } = await api
      .GET("/api/v1/flights/search", { params: { query: { from: from.code, to: to.code, date, ...party, cabin } } })
      .catch(() => ({ data: undefined, error: undefined }));
    setLoading(false);
    if (!data) {
      setRes(null);
      return setError(apiErrorMessage(err, "Flight search isn't available right now. Try again in a few minutes."));
    }
    setRes(data);
  }

  const shown = useMemo(() => {
    const out = groupFlightOffers(
      (res?.offers ?? []).filter((o) => {
        if (nonStop && o.segments.length > 1) return false;
        if (refundable && !o.rules.refundable) return false;
        const h = istHour(o.segments[0]!.departs_at);
        return windows.size === 0 || DEPARTURE_WINDOWS.some((w) => windows.has(w.key) && h >= w.from && h < w.to);
      }),
    ).map((g) => {
      const trip = flightTrip(g.offers[0]!.segments);
      const dep = Date.parse(trip.departsAt);
      return { ...g, trip, price: g.offers[0]!.total_paise, dep, len: Date.parse(trip.arrivesAt) - dep };
    });
    const by = { price: "price", departure: "dep", duration: "len" } as const;
    return out.sort((a, b) => a[by[sort]] - b[by[sort]] || a.price - b.price);
  }, [res, nonStop, refundable, windows, sort]);

  const bump = (k: keyof typeof party, d: number) =>
    change(() => setParty((p) => ({ ...p, [k]: Math.min(9, Math.max(k === "adults" ? 1 : 0, p[k] + d)) })));
  const counter = (k: keyof typeof party, label: string, hint: string) => (
    <View style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between", marginTop: spacing.sm }}>
      <Text style={type.body}>{label} <Text style={type.caption}>({hint})</Text></Text>
      <View style={{ flexDirection: "row", alignItems: "center", gap: spacing.md }}>
        <Step icon="remove" label={`Fewer ${label.toLowerCase()}`} onPress={() => bump(k, -1)} />
        <Text style={[type.body, { minWidth: 16, textAlign: "center" }]} accessibilityLabel={`${party[k]} ${label.toLowerCase()}`}>{party[k]}</Text>
        <Step icon="add" label={`More ${label.toLowerCase()}`} onPress={() => bump(k, 1)} />
      </View>
    </View>
  );

  return (
    <View style={{ flex: 1, backgroundColor: colors.bg }}>
      <Stack.Screen options={{ title: "Flight tickets" }} />
      <FlatList
        data={shown}
        keyExtractor={(g) => g.key}
        keyboardShouldPersistTaps="handled"
        contentContainerStyle={{ padding: spacing.lg, gap: spacing.md }}
        ListHeaderComponent={
          <View style={{ gap: spacing.md }}>
            <View style={styles.card}>
              <AirportField label="From" airport={from} onPress={() => setPicking("from")} />
              <Pressable onPress={() => change(() => { setFrom(to); setTo(from); })} accessibilityRole="button" accessibilityLabel="Swap from and to" style={styles.swap}>
                <Ionicons name="swap-vertical" size={18} color={colors.primary} />
              </Pressable>
              <AirportField label="To" airport={to} onPress={() => setPicking("to")} />
            </View>
            <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm }}>
              {days.map((d, i) => (
                <Chip key={d} label={dayChip(d, i)} active={date === d} onPress={() => change(() => { setDate(d); setLater(""); })} />
              ))}
            </ScrollView>
            <TextInput
              value={later}
              onChangeText={(v) => {
                setLater(v);
                if (/^\d{4}-\d{2}-\d{2}$/.test(v) && !Number.isNaN(Date.parse(v))) change(() => setDate(v));
              }}
              placeholder="Travelling later? Type the date: YYYY-MM-DD"
              placeholderTextColor={colors.muted}
              keyboardType="numbers-and-punctuation"
              maxLength={10}
              style={styles.input}
            />
            <View style={styles.card}>
              {counter("adults", "Adults", "12+")}
              {counter("children", "Children", "2-11")}
              {counter("infants", "Infants", "under 2")}
              <View style={{ flexDirection: "row", flexWrap: "wrap", gap: spacing.sm, marginTop: spacing.md }}>
                {(Object.keys(CABIN_LABELS) as FlightCabin[]).map((c) => (
                  <Chip key={c} label={CABIN_LABELS[c]} active={cabin === c} onPress={() => change(() => setCabin(c))} />
                ))}
              </View>
            </View>
            <Button title="Search flights" onPress={search} loading={loading} />
            {error && <ErrorText>{error}</ErrorText>}
            {res && res.offers.length > 0 && (
              <>
                <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm }}>
                  <Chip label="Non-stop" active={nonStop} onPress={() => setNonStop(!nonStop)} />
                  <Chip label="Refundable" active={refundable} onPress={() => setRefundable(!refundable)} />
                  {DEPARTURE_WINDOWS.map((w) => (
                    <Chip
                      key={w.key}
                      label={w.label}
                      active={windows.has(w.key)}
                      onPress={() => setWindows((s) => { const n = new Set(s); if (!n.delete(w.key)) n.add(w.key); return n; })}
                    />
                  ))}
                </ScrollView>
                <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm }}>
                  {SORTS.map((s) => <Chip key={s.key} label={s.label} active={sort === s.key} onPress={() => setSort(s.key)} />)}
                </ScrollView>
                <Text style={type.caption}>
                  {shown.length} {shown.length === 1 ? "flight" : "flights"} · {formatDateOnly(res.date)} · prices for {partyLabel(res.adults, res.children, res.infants)}, taxes included
                </Text>
              </>
            )}
          </View>
        }
        ListEmptyComponent={
          res === null ? undefined : (
            <EmptyState
              icon={<Ionicons name="airplane-outline" size={40} color={colors.primary} />}
              title={res.offers.length === 0 ? "No flights left for this search" : "No flights match these filters"}
              body={res.offers.length === 0 ? "Try another date or cabin." : "Clear a filter to see more."}
            />
          )
        }
        renderItem={({ item: g }) => (
          <View style={styles.card}>
            <Text style={[type.body, { fontWeight: "600" }]}>{g.offers[0]!.carrier}</Text>
            <Text style={type.caption}>{g.trip.numbers}</Text>
            <View style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between", marginTop: spacing.sm }}>
              <View>
                <Text style={type.heading}>{formatShowTime(g.trip.departsAt)}</Text>
                <Text style={type.caption}>{g.trip.first.from}</Text>
              </View>
              <View style={{ alignItems: "center", flexShrink: 1 }}>
                <Text style={type.caption}>{tripDuration(g.trip.departsAt, g.trip.arrivesAt)}</Text>
                <Text style={[type.caption, { textAlign: "center" }]}>{g.trip.stopsLabel}</Text>
              </View>
              <View style={{ alignItems: "flex-end" }}>
                <Text style={type.heading}>{formatShowTime(g.trip.arrivesAt)}</Text>
                <Text style={type.caption}>
                  {g.trip.last.to}{formatShowDate(g.trip.arrivesAt) !== formatShowDate(g.trip.departsAt) ? ` · ${formatShowDate(g.trip.arrivesAt)}` : ""}
                </Text>
              </View>
            </View>
            {g.offers.map((o) => (
              <Pressable
                key={o.id}
                onPress={() => router.push({ pathname: "/flights/[offerId]", params: { offerId: o.id } })}
                accessibilityRole="button"
                accessibilityLabel={`${o.fare_name} fare, ${formatPaise(o.total_paise)}, ${o.rules.refundable ? "refundable" : "non-refundable"}`}
                style={styles.fare}
              >
                <View style={{ flexShrink: 1 }}>
                  <Text style={[type.body, { fontWeight: "600" }]}>{o.fare_name}</Text>
                  <Text style={type.caption}>
                    {o.rules.refundable ? "Refundable, less airline's charge" : "Non-refundable"} · {o.baggage.checkin_kg} kg
                  </Text>
                  {o.seats_left < 6 && <Text style={{ color: colors.danger, fontSize: 12 }}>{o.seats_left} seats left</Text>}
                </View>
                <Text style={[type.heading, { color: colors.primary }]}>{formatPaise(o.total_paise)}</Text>
              </Pressable>
            ))}
          </View>
        )}
      />
      <Modal visible={picking !== null} animationType="slide" onRequestClose={() => setPicking(null)}>
        {picking !== null && (
          <AirportPicker
            title={picking === "from" ? "Flying from" : "Flying to"}
            onClose={() => setPicking(null)}
            onPick={(a) => {
              change(() => (picking === "from" ? setFrom(a) : setTo(a)));
              setPicking(null);
            }}
          />
        )}
      </Modal>
    </View>
  );
}

function AirportPicker({ title, onPick, onClose }: { title: string; onPick: (a: Airport) => void; onClose: () => void }) {
  const [q, setQ] = useState("");
  const [list, setList] = useState<Airport[]>([]);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    let stale = false;
    const t = setTimeout(async () => {
      const { data, error: err } = await api
        .GET("/api/v1/flights/airports", { params: { query: { q: q.trim() || undefined } } })
        .catch(() => ({ data: undefined, error: undefined }));
      if (stale) return;
      setError(data ? null : apiErrorMessage(err, "Couldn't load airports. Check your connection."));
      if (data) setList(data.airports);
    }, q ? 200 : 0);
    return () => {
      stale = true;
      clearTimeout(t);
    };
  }, [q]);
  return (
    <View style={{ flex: 1, backgroundColor: colors.bg, paddingTop: spacing.xxl }}>
      <View style={{ flexDirection: "row", justifyContent: "space-between", alignItems: "center", paddingHorizontal: spacing.lg }}>
        <Text style={type.title}>{title}</Text>
        <Pressable onPress={onClose} accessibilityRole="button" accessibilityLabel="Close">
          <Ionicons name="close" size={26} color={colors.ink} />
        </Pressable>
      </View>
      <View style={{ paddingHorizontal: spacing.lg }}>
        <TextInput value={q} onChangeText={setQ} autoFocus autoCorrect={false} placeholder="City, airport or code" placeholderTextColor={colors.muted} maxLength={60} style={[styles.input, { marginTop: spacing.md }]} />
        {error && <ErrorText>{error}</ErrorText>}
      </View>
      <FlatList
        data={list}
        keyExtractor={(a) => a.code}
        keyboardShouldPersistTaps="handled"
        contentContainerStyle={{ padding: spacing.lg }}
        ItemSeparatorComponent={() => <View style={{ height: 1, backgroundColor: colors.line }} />}
        renderItem={({ item: a }) => (
          <Pressable onPress={() => onPick(a)} accessibilityRole="button" style={{ paddingVertical: spacing.md }}>
            <Text style={type.body}>{a.city} ({a.code})</Text>
            <Text style={type.caption}>{a.name}</Text>
          </Pressable>
        )}
      />
    </View>
  );
}

function AirportField({ label, airport, onPress }: { label: string; airport: Airport | null; onPress: () => void }) {
  return (
    <Pressable onPress={onPress} accessibilityRole="button" accessibilityLabel={`${label}: ${airport?.city ?? "choose an airport"}`} style={{ paddingVertical: spacing.sm }}>
      <Text style={type.caption}>{label}</Text>
      <Text style={[type.heading, !airport && { color: colors.muted }]}>{airport ? `${airport.city} (${airport.code})` : "Choose an airport"}</Text>
    </Pressable>
  );
}

function Step({ icon, label, onPress }: { icon: "add" | "remove"; label: string; onPress: () => void }) {
  return (
    <Pressable onPress={onPress} accessibilityRole="button" accessibilityLabel={label} hitSlop={8} style={styles.step}>
      <Ionicons name={icon} size={18} color={colors.primary} />
    </Pressable>
  );
}

const styles = StyleSheet.create({
  card: { backgroundColor: colors.surface, borderRadius: radius.card, padding: spacing.lg, borderWidth: 1, borderColor: colors.line },
  swap: {
    position: "absolute", right: spacing.lg, top: "50%", marginTop: 4, width: 36, height: 36, borderRadius: radius.pill,
    borderWidth: 1, borderColor: colors.line, alignItems: "center", justifyContent: "center", backgroundColor: colors.surface,
  },
  step: { width: 32, height: 32, borderRadius: radius.pill, borderWidth: 1, borderColor: colors.line, alignItems: "center", justifyContent: "center" },
  fare: {
    flexDirection: "row", alignItems: "center", justifyContent: "space-between", gap: spacing.md,
    marginTop: spacing.md, paddingTop: spacing.md, borderTopWidth: 1, borderTopColor: colors.line,
  },
  input: {
    borderWidth: 1, borderColor: colors.line, borderRadius: radius.btn, paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm, fontSize: 15, color: colors.ink, backgroundColor: colors.surface,
  },
});
