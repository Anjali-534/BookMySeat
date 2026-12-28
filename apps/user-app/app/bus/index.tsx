import { Ionicons } from "@expo/vector-icons";
import { router, Stack } from "expo-router";
import { useEffect, useMemo, useState } from "react";
import { ActivityIndicator, FlatList, Modal, Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import {
  apiErrorMessage,
  DEPARTURE_WINDOWS,
  formatDateOnly,
  formatPaise,
  formatShowTime,
  istHour,
  istToday,
  tripDuration,
  type BusCity,
  type BusTrip,
} from "@bookmyseat/types";
import { Chip } from "@/components/EventsHome";
import { Button, EmptyState, ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

const DAYS = 30; // date chips shown (the API allows 60 days ahead)
type Sort = "departure" | "price" | "duration" | "rating";
type Toggle = "ac" | "non_ac" | "sleeper" | "seater";
const TOGGLES: { key: Toggle; label: string }[] = [
  { key: "ac", label: "AC" },
  { key: "non_ac", label: "Non-AC" },
  { key: "sleeper", label: "Sleeper" },
  { key: "seater", label: "Seater" },
];
const SORTS: { key: Sort; label: string }[] = [
  { key: "departure", label: "Earliest" },
  { key: "price", label: "Cheapest" },
  { key: "duration", label: "Fastest" },
  { key: "rating", label: "Top rated" },
];

function dayChip(date: string, i: number) {
  if (i === 0) return "Today";
  if (i === 1) return "Tomorrow";
  return formatDateOnly(date);
}

/** Bus search (from, to, date) and the day's buses with filters and sorting. */
export default function BusSearch() {
  const days = useMemo(() => Array.from({ length: DAYS }, (_, i) => istToday(i)), []);
  const [cities, setCities] = useState<BusCity[] | null>(null);
  const [from, setFrom] = useState<BusCity | null>(null);
  const [to, setTo] = useState<BusCity | null>(null);
  const [date, setDate] = useState(days[1] ?? istToday(1));
  const [picking, setPicking] = useState<"from" | "to" | null>(null);
  const [trips, setTrips] = useState<BusTrip[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [toggles, setToggles] = useState<Set<Toggle>>(new Set());
  const [windows, setWindows] = useState<Set<string>>(new Set());
  const [sort, setSort] = useState<Sort>("departure");

  useEffect(() => {
    api
      .GET("/api/v1/bus/cities")
      .then(({ data, error: err }) => {
        if (!data) throw err;
        setCities(data.cities);
      })
      .catch((e) => {
        setError(apiErrorMessage(e, "Bus search isn't available right now"));
        setCities([]);
      });
  }, []);

  async function search(d = date) {
    if (!from || !to) return setError("Pick where you're leaving from and going to");
    if (from.id === to.id) return setError("Pick two different cities");
    setError(null);
    setLoading(true);
    const { data, error: err } = await api
      .GET("/api/v1/bus/search", { params: { query: { from: from.id, to: to.id, date: d } } })
      .catch(() => ({ data: undefined, error: undefined }));
    setLoading(false);
    if (!data) {
      setTrips(null);
      return setError(apiErrorMessage(err, "Bus search isn't available right now. Try again in a few minutes."));
    }
    setTrips(data.trips);
  }

  const flip = <T,>(set: Set<T>, v: T) => {
    const n = new Set(set);
    if (n.has(v)) n.delete(v);
    else n.add(v);
    return n;
  };

  const shown = useMemo(() => {
    if (!trips) return [];
    const has = (k: Toggle) => toggles.has(k);
    const mins = (t: BusTrip) => Date.parse(t.arrives_at) - Date.parse(t.departs_at);
    const by: Record<Sort, (a: BusTrip, b: BusTrip) => number> = {
      departure: (a, b) => Date.parse(a.departs_at) - Date.parse(b.departs_at),
      price: (a, b) => a.fare_from_paise - b.fare_from_paise,
      duration: (a, b) => mins(a) - mins(b),
      rating: (a, b) => b.rating - a.rating,
    };
    return trips
      .filter((t) => {
        if (has("ac") !== has("non_ac") && t.ac !== has("ac")) return false;
        if (has("sleeper") !== has("seater") && t.sleeper !== has("sleeper")) return false;
        if (windows.size > 0) {
          const h = istHour(t.departs_at);
          if (!DEPARTURE_WINDOWS.some((w) => windows.has(w.key) && h >= w.from && h < w.to)) return false;
        }
        return true;
      })
      .sort(by[sort]);
  }, [trips, toggles, windows, sort]);

  return (
    <View style={{ flex: 1, backgroundColor: colors.bg }}>
      <Stack.Screen options={{ title: "Bus tickets" }} />
      <FlatList
        data={shown}
        keyExtractor={(t) => t.id}
        contentContainerStyle={{ padding: spacing.lg, gap: spacing.md }}
        ListHeaderComponent={
          <View style={{ gap: spacing.md }}>
            <View style={styles.card}>
              <CityField label="From" city={from} onPress={() => setPicking("from")} />
              <Pressable
                onPress={() => { setFrom(to); setTo(from); }}
                accessibilityRole="button"
                accessibilityLabel="Swap from and to"
                style={styles.swap}
              >
                <Ionicons name="swap-vertical" size={18} color={colors.primary} />
              </Pressable>
              <CityField label="To" city={to} onPress={() => setPicking("to")} />
            </View>
            <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm }}>
              {days.map((d, i) => (
                <Chip key={d} label={dayChip(d, i)} active={date === d} onPress={() => { setDate(d); if (trips) search(d); }} />
              ))}
            </ScrollView>
            <Button title="Search buses" onPress={() => search()} loading={loading} disabled={cities === null} />
            {error && <ErrorText>{error}</ErrorText>}
            {trips && trips.length > 0 && (
              <>
                <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm }}>
                  {TOGGLES.map((t) => (
                    <Chip key={t.key} label={t.label} active={toggles.has(t.key)} onPress={() => setToggles((s) => flip(s, t.key))} />
                  ))}
                  {DEPARTURE_WINDOWS.map((w) => (
                    <Chip key={w.key} label={w.label} active={windows.has(w.key)} onPress={() => setWindows((s) => flip(s, w.key))} />
                  ))}
                </ScrollView>
                <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm }}>
                  {SORTS.map((s) => (
                    <Chip key={s.key} label={s.label} active={sort === s.key} onPress={() => setSort(s.key)} />
                  ))}
                </ScrollView>
                <Text style={type.caption}>
                  {shown.length} of {trips.length} buses · {formatDateOnly(date)}
                </Text>
              </>
            )}
          </View>
        }
        ListEmptyComponent={
          trips === null ? undefined : (
            <EmptyState
              icon={<Ionicons name="bus-outline" size={40} color={colors.primary} />}
              title={trips.length === 0 ? "No buses left on this day" : "No buses match these filters"}
              body={trips.length === 0 ? "Try another date." : "Clear a filter to see more."}
            />
          )
        }
        renderItem={({ item: t }) => {
          const soldOut = t.seats_available === 0;
          return (
            <Pressable
              onPress={() => !soldOut && router.push({ pathname: "/bus/[tripId]", params: { tripId: t.id } })}
              disabled={soldOut}
              accessibilityRole="button"
              style={[styles.card, soldOut && { opacity: 0.6 }]}
            >
              <View style={{ flexDirection: "row", justifyContent: "space-between", gap: spacing.sm }}>
                <View style={{ flex: 1 }}>
                  <Text style={[type.body, { fontWeight: "600" }]} numberOfLines={1}>{t.operator}</Text>
                  <Text style={type.caption} numberOfLines={1}>{t.bus_type}</Text>
                </View>
                <Text style={{ color: colors.success, fontWeight: "600" }}>★ {t.rating.toFixed(1)}</Text>
              </View>
              <View style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between", marginTop: spacing.md }}>
                <Text style={type.heading}>{formatShowTime(t.departs_at)}</Text>
                <Text style={type.caption}>{tripDuration(t.departs_at, t.arrives_at)}</Text>
                <Text style={type.heading}>{formatShowTime(t.arrives_at)}</Text>
                <View style={{ alignItems: "flex-end" }}>
                  <Text style={[type.heading, { color: colors.ink }]}>{formatPaise(t.fare_from_paise)}</Text>
                  <Text style={[type.caption, t.seats_available < 6 && { color: colors.danger }]}>
                    {soldOut ? "Sold out" : `${t.seats_available} left`}
                  </Text>
                </View>
              </View>
            </Pressable>
          );
        }}
      />
      <Modal visible={picking !== null} animationType="slide" onRequestClose={() => setPicking(null)}>
        <View style={{ flex: 1, backgroundColor: colors.bg, paddingTop: spacing.xxl }}>
          <View style={{ flexDirection: "row", justifyContent: "space-between", alignItems: "center", paddingHorizontal: spacing.lg }}>
            <Text style={type.title}>{picking === "from" ? "Leaving from" : "Going to"}</Text>
            <Pressable onPress={() => setPicking(null)} accessibilityRole="button" accessibilityLabel="Close">
              <Ionicons name="close" size={26} color={colors.ink} />
            </Pressable>
          </View>
          {cities === null ? (
            <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} />
          ) : (
            <FlatList
              data={cities}
              keyExtractor={(c) => c.id}
              contentContainerStyle={{ padding: spacing.lg }}
              ItemSeparatorComponent={() => <View style={{ height: 1, backgroundColor: colors.line }} />}
              renderItem={({ item: c }) => (
                <Pressable
                  onPress={() => {
                    if (picking === "from") setFrom(c);
                    else setTo(c);
                    setPicking(null);
                  }}
                  accessibilityRole="button"
                  style={{ paddingVertical: spacing.md }}
                >
                  <Text style={type.body}>{c.name}</Text>
                  <Text style={type.caption}>{c.state}{c.popular ? " · Popular" : ""}</Text>
                </Pressable>
              )}
            />
          )}
        </View>
      </Modal>
    </View>
  );
}

function CityField({ label, city, onPress }: { label: string; city: BusCity | null; onPress: () => void }) {
  return (
    <Pressable onPress={onPress} accessibilityRole="button" accessibilityLabel={`${label}: ${city?.name ?? "choose a city"}`} style={{ paddingVertical: spacing.sm }}>
      <Text style={type.caption}>{label}</Text>
      <Text style={[type.heading, !city && { color: colors.muted }]}>{city?.name ?? "Choose a city"}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  card: { backgroundColor: colors.surface, borderRadius: radius.card, padding: spacing.lg, borderWidth: 1, borderColor: colors.line },
  swap: {
    position: "absolute", right: spacing.lg, top: "50%", marginTop: 4, width: 36, height: 36, borderRadius: radius.pill,
    borderWidth: 1, borderColor: colors.line, alignItems: "center", justifyContent: "center", backgroundColor: colors.surface,
  },
});
