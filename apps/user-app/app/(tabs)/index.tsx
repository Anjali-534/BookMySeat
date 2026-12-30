import { Ionicons } from "@expo/vector-icons";
import { router } from "expo-router";
import { useCallback, useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, RefreshControl, ScrollView, Text, View } from "react-native";
import { brand } from "@bookmyseat/brand";
import { apiErrorMessage, formatDateOnly, HOME_VERTICALS, verticalReady, type Features, type Movie } from "@bookmyseat/types";
import { Chip, EventsHome } from "@/components/EventsHome";
import { Poster } from "@/components/Poster";
import { RestaurantsHome } from "@/components/RestaurantsHome";
import { EmptyState, ErrorText, Screen } from "@/components/ui";
import { api } from "@/lib/api";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function Home() {
  const { city, user, changeCity } = useAppState();
  const [now, setNow] = useState<Movie[] | null>(null);
  const [soon, setSoon] = useState<Movie[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [vertical, setVertical] = useState<"movies" | "events" | "restaurants">("movies");
  const [features, setFeatures] = useState<Features | null>(null);

  // Bus / Flights tabs are behind feature flags (off by default in production).
  useEffect(() => {
    api.GET("/api/v1/features").then(({ data }) => setFeatures(data ?? null)).catch(() => setFeatures(null));
  }, []);

  const load = useCallback(async () => {
    if (!city) return;
    setError(null);
    try {
      const { data, error: err } = await api.GET("/api/v1/cities/{slug}/movies", { params: { path: { slug: city.slug } } });
      if (!data) throw err;
      setNow(data.now_showing);
      setSoon(data.coming_soon);
    } catch (e) {
      setError(apiErrorMessage(e, "Can't reach the server"));
      setNow((n) => n ?? []);
    }
  }, [city]);

  useEffect(() => {
    load();
  }, [load]);

  const open = (m: Movie) => router.push({ pathname: "/movie/[slug]", params: { slug: m.slug } });

  return (
    <Screen>
      <ScrollView
        showsVerticalScrollIndicator={false}
        refreshControl={<RefreshControl refreshing={refreshing} onRefresh={async () => { setRefreshing(true); await load(); setRefreshing(false); }} />}
      >
        <View style={{ flexDirection: "row", justifyContent: "space-between", alignItems: "center", marginTop: spacing.lg }}>
          <View>
            <Text style={type.caption}>{user?.name ? `Hi ${user.name}` : "Welcome"}</Text>
            <Text style={type.heading}>{brand.name}</Text>
          </View>
          <Pressable
            onPress={changeCity}
            accessibilityRole="button"
            accessibilityLabel={`City: ${city?.name}. Tap to change`}
            style={{
              flexDirection: "row", alignItems: "center", gap: 4, paddingHorizontal: spacing.md, paddingVertical: 6,
              borderRadius: radius.pill, backgroundColor: colors.surface, borderWidth: 1, borderColor: colors.line,
            }}
          >
            <Ionicons name="location" size={14} color={colors.primary} />
            <Text style={{ color: colors.ink, fontWeight: "500" }}>{city?.name}</Text>
            <Ionicons name="chevron-down" size={14} color={colors.muted} />
          </Pressable>
        </View>

        <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm, marginTop: spacing.lg }} accessibilityRole="tablist">
          {HOME_VERTICALS.map((v) =>
            v.ready ? (
              <Chip key={v.key} label={v.label} active={vertical === v.key} onPress={() => setVertical(v.key)} />
            ) : (v.key === "bus" || v.key === "flights") && verticalReady(v, features) ? (
              <Chip key={v.key} label={v.label} active={false} onPress={() => router.push(v.key === "bus" ? "/bus" : "/flights")} />
            ) : (
              <View
                key={v.key}
                accessibilityState={{ disabled: true }}
                accessibilityLabel={`${v.label}, coming soon`}
                style={{ paddingHorizontal: spacing.md, paddingVertical: 6, borderRadius: radius.pill, borderWidth: 1, borderColor: colors.line, opacity: 0.5 }}
              >
                <Text style={{ color: colors.muted, fontSize: 13 }}>{v.label} · Coming soon</Text>
              </View>
            ),
          )}
        </ScrollView>

        {vertical === "restaurants" && city ? (
          <RestaurantsHome key={city.slug} citySlug={city.slug} cityName={city.name} />
        ) : vertical === "events" && city ? (
          <EventsHome key={city.slug} citySlug={city.slug} cityName={city.name} />
        ) : (
        <>
        {error && <ErrorText>{error}</ErrorText>}
        <Text style={[type.heading, { marginTop: spacing.xl }]}>Now showing</Text>
        {now === null ? (
          <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} />
        ) : now.length === 0 ? (
          <EmptyState
            icon={<Ionicons name="film-outline" size={40} color={colors.primary} />}
            title={`No shows in ${city?.name ?? "your city"} yet`}
            body="Run the seed script on the API for demo shows."
          />
        ) : (
          <View style={{ flexDirection: "row", flexWrap: "wrap", justifyContent: "space-between", marginTop: spacing.md }}>
            {now.map((m) => (
              <Pressable key={m.id} onPress={() => open(m)} accessibilityRole="button" style={{ width: "48%", marginBottom: spacing.lg }}>
                <Poster slug={m.slug} title={m.title} uri={m.poster_url} width={160} style={{ width: "100%", height: undefined, aspectRatio: 2 / 3 }} />
                <Text style={[type.body, { fontWeight: "600", marginTop: spacing.xs }]} numberOfLines={1}>{m.title}</Text>
                <Text style={type.caption} numberOfLines={1}>{m.certificate} · {m.genres.slice(0, 2).join(", ")}</Text>
              </Pressable>
            ))}
          </View>
        )}

        {soon.length > 0 && (
          <>
            <Text style={[type.heading, { marginTop: spacing.md }]}>Coming soon</Text>
            <FlatList
              horizontal
              data={soon}
              keyExtractor={(m) => m.id}
              showsHorizontalScrollIndicator={false}
              style={{ marginTop: spacing.md, marginBottom: spacing.xl }}
              ItemSeparatorComponent={() => <View style={{ width: spacing.md }} />}
              renderItem={({ item }) => (
                <Pressable onPress={() => open(item)} style={{ width: 120 }}>
                  <Poster slug={item.slug} title={item.title} uri={item.poster_url} width={120} />
                  <Text style={type.caption} numberOfLines={1}>{formatDateOnly(item.release_date)}</Text>
                </Pressable>
              )}
            />
          </>
        )}
        </>
        )}
      </ScrollView>
    </Screen>
  );
}
