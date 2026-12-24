import { Ionicons } from "@expo/vector-icons";
import { router } from "expo-router";
import { useCallback, useEffect, useState } from "react";
import { ActivityIndicator, Image, Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import { apiErrorMessage, formatPaise, posterColors, type CityRestaurant, type Cuisine } from "@bookmyseat/types";
import { Chip } from "@/components/EventsHome";
import { EmptyState, ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

const COSTS = [800, 1500, 2500];

/** Restaurant cover: the first photo, or a gradient placeholder from the slug. */
export function RestaurantCover({ slug, name, uri, height = 150 }: { slug: string; name: string; uri?: string; height?: number }) {
  if (uri) return <Image source={{ uri }} accessibilityLabel={name} style={[styles.cover, { height }]} />;
  const [a, b] = posterColors(slug);
  return (
    <View accessibilityRole="image" accessibilityLabel={`${name} (placeholder photo)`} style={[styles.cover, { height, backgroundColor: b }]}>
      <View style={[StyleSheet.absoluteFill, { backgroundColor: a, opacity: 0.85, right: "40%" }]} />
      <View style={{ flex: 1, justifyContent: "flex-end", padding: spacing.md }}>
        <Text style={styles.tag}>PLACEHOLDER</Text>
        <Text style={styles.coverTitle} numberOfLines={2}>{name}</Text>
      </View>
    </View>
  );
}

/** Restaurants for the city: cuisine chips, veg / cost for two / available tonight, and the list. */
export function RestaurantsHome({ citySlug, cityName }: { citySlug: string; cityName: string }) {
  const [cuisines, setCuisines] = useState<Cuisine[]>([]);
  const [cuisine, setCuisine] = useState<string | undefined>();
  const [veg, setVeg] = useState(false);
  const [cost, setCost] = useState<number | undefined>();
  const [tonight, setTonight] = useState(false);
  const [list, setList] = useState<CityRestaurant[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setError(null);
    setList(null);
    try {
      const { data, error: err } = await api.GET("/api/v1/cities/{slug}/restaurants", {
        params: {
          path: { slug: citySlug },
          query: { cuisine, veg: veg ? "1" : undefined, cost_max: cost ? cost * 100 : undefined, tonight: tonight ? "1" : undefined },
        },
      });
      if (!data) throw err;
      setList(data.restaurants);
      setCuisines(data.cuisines);
    } catch (e) {
      setError(apiErrorMessage(e, "Couldn't load restaurants"));
      setList([]);
    }
  }, [citySlug, cuisine, veg, cost, tonight]);

  useEffect(() => {
    load();
  }, [load]);

  const names = Object.fromEntries(cuisines.map((c) => [c.slug, c.name]));
  return (
    <View>
      <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm, marginTop: spacing.lg }}>
        <Chip label="All cuisines" active={!cuisine} onPress={() => setCuisine(undefined)} />
        {cuisines.map((c) => (
          <Chip key={c.slug} label={c.name} active={cuisine === c.slug} onPress={() => setCuisine(c.slug)} />
        ))}
      </ScrollView>
      <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm, marginTop: spacing.sm }}>
        <Chip label="Available tonight" active={tonight} onPress={() => setTonight((v) => !v)} />
        <Chip label="Pure veg" active={veg} onPress={() => setVeg((v) => !v)} />
        {COSTS.map((c) => (
          <Chip key={c} label={`Under ₹${c} for two`} active={cost === c} onPress={() => setCost(cost === c ? undefined : c)} />
        ))}
      </ScrollView>

      {error && <ErrorText>{error}</ErrorText>}
      {list === null ? (
        <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} />
      ) : list.length === 0 ? (
        <EmptyState
          icon={<Ionicons name="restaurant-outline" size={40} color={colors.primary} />}
          title={`No restaurants match in ${cityName}`}
          body="Try fewer filters, or run the seed script on the API for demo restaurants."
        />
      ) : (
        <View style={{ marginTop: spacing.lg, gap: spacing.lg, marginBottom: spacing.xl }}>
          {list.map((r) => (
            <Pressable
              key={r.id}
              accessibilityRole="button"
              onPress={() => router.push({ pathname: "/restaurant/[slug]", params: { slug: r.slug } })}
            >
              <RestaurantCover slug={r.slug} name={r.name} uri={r.photos[0]} />
              <View style={{ flexDirection: "row", justifyContent: "space-between", marginTop: spacing.xs }}>
                <Text style={[type.body, { fontWeight: "600", flexShrink: 1 }]} numberOfLines={1}>{r.name}</Text>
                {r.veg_only && <Text style={{ color: colors.success, fontSize: 12 }}>Pure veg</Text>}
              </View>
              <Text style={type.caption} numberOfLines={1}>{r.cuisines.map((c) => names[c] ?? c).join(", ")} · {r.venue_name}</Text>
              <Text style={type.caption}>
                {formatPaise(r.cost_for_two_paise)} for two ·{" "}
                {r.reservation_mode === "free" ? "Free reservation" : `Deposit ${formatPaise(r.deposit_per_cover_paise)}/guest`}
              </Text>
              {!!r.next_offer && <Text style={{ color: colors.accent, fontWeight: "600", marginTop: 2 }}>{r.next_offer}</Text>}
            </Pressable>
          ))}
        </View>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  cover: { width: "100%", borderRadius: radius.card, overflow: "hidden" },
  tag: { color: "rgba(255,255,255,0.6)", fontSize: 9, letterSpacing: 1.5, fontWeight: "600" },
  coverTitle: { color: "#fff", fontWeight: "700", fontSize: 20, marginTop: 2 },
});
