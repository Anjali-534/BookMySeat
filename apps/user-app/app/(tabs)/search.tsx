import { Ionicons } from "@expo/vector-icons";
import { router } from "expo-router";
import * as SecureStore from "expo-secure-store";
import { useEffect, useRef, useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from "react-native";
import { apiErrorMessage, formatDateOnly, formatPaise, formatShowDate, type SearchResults } from "@bookmyseat/types";
import { EmptyState, ErrorText, Screen } from "@/components/ui";
import { api } from "@/lib/api";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

// Recent searches stay on this device (SecureStore, a few short strings); nothing is synced.
const RECENT_KEY = "recent_searches_v1";
const RECENT_MAX = 8;
const DEBOUNCE_MS = 250;

async function readRecent(): Promise<string[]> {
  try {
    const v = JSON.parse((await SecureStore.getItemAsync(RECENT_KEY)) ?? "[]");
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string").slice(0, RECENT_MAX) : [];
  } catch {
    return [];
  }
}

/** Search movies, events and restaurants in the current city, grouped by vertical. */
export default function Search() {
  const { city } = useAppState();
  const [q, setQ] = useState("");
  const [res, setRes] = useState<SearchResults | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [recent, setRecent] = useState<string[]>([]);
  const seq = useRef(0);

  useEffect(() => {
    readRecent().then(setRecent);
  }, []);

  useEffect(() => {
    const term = q.trim();
    if (!city || term.length < 2) {
      setRes(null);
      setError(null);
      return;
    }
    const n = ++seq.current;
    const t = setTimeout(async () => {
      setLoading(true);
      const { data, error: err } = await api
        .GET("/api/v1/search", { params: { query: { city: city.slug, q: term, limit: 8 } } })
        .catch(() => ({ data: undefined, error: undefined }));
      if (n !== seq.current) return;
      setLoading(false);
      setRes(data ?? null);
      setError(data ? null : apiErrorMessage(err, "Search failed. Check your connection."));
    }, DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [q, city]);

  function remember() {
    const term = q.trim();
    if (term.length < 2) return;
    const next = [term, ...recent.filter((r) => r.toLowerCase() !== term.toLowerCase())].slice(0, RECENT_MAX);
    setRecent(next);
    SecureStore.setItemAsync(RECENT_KEY, JSON.stringify(next)).catch(() => undefined);
  }

  function clearRecent() {
    setRecent([]);
    SecureStore.deleteItemAsync(RECENT_KEY).catch(() => undefined);
  }

  function go(push: () => void) {
    remember();
    push();
  }

  return (
    <Screen>
      <Text style={[type.title, { marginTop: spacing.lg }]}>Search</Text>
      <View style={styles.box}>
        <Ionicons name="search" size={18} color={colors.muted} />
        <TextInput
          value={q}
          onChangeText={setQ}
          onSubmitEditing={remember}
          placeholder={`Movies, events, restaurants in ${city?.name ?? "your city"}`}
          placeholderTextColor={colors.muted}
          autoCorrect={false}
          returnKeyType="search"
          maxLength={64}
          style={{ flex: 1, fontSize: 16, color: colors.ink, paddingVertical: spacing.sm }}
        />
        {q.length > 0 && (
          <Pressable onPress={() => setQ("")} accessibilityLabel="Clear search">
            <Ionicons name="close-circle" size={18} color={colors.muted} />
          </Pressable>
        )}
      </View>

      <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={{ paddingBottom: spacing.xxl }}>
        {q.trim().length < 2 ? (
          recent.length > 0 ? (
            <View style={{ marginTop: spacing.lg }}>
              <View style={{ flexDirection: "row", justifyContent: "space-between" }}>
                <Text style={type.caption}>Recent searches</Text>
                <Pressable onPress={clearRecent}>
                  <Text style={{ color: colors.primary, fontSize: 13 }}>Clear</Text>
                </Pressable>
              </View>
              <View style={{ flexDirection: "row", flexWrap: "wrap", gap: spacing.sm, marginTop: spacing.sm }}>
                {recent.map((r) => (
                  <Pressable key={r} onPress={() => setQ(r)} style={styles.recent}>
                    <Text style={{ color: colors.ink, fontSize: 13 }}>{r}</Text>
                  </Pressable>
                ))}
              </View>
            </View>
          ) : (
            <EmptyState
              icon={<Ionicons name="search-outline" size={40} color={colors.primary} />}
              title="Find something to do"
              body="Search movies, events and restaurants. Small typos are fine."
            />
          )
        ) : error ? (
          <ErrorText>{error}</ErrorText>
        ) : !res ? (
          loading ? <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} /> : null
        ) : res.total === 0 ? (
          <EmptyState title="No matches" body={`Nothing in ${city?.name ?? "this city"} matches “${q.trim()}”.`} />
        ) : (
          <>
            {res.movies.length > 0 && (
              <Group title="Movies">
                {res.movies.map((m) => (
                  <Item
                    key={m.id}
                    title={m.title}
                    badge={m.coming_soon ? "Coming soon" : undefined}
                    sub={[m.coming_soon ? `Releases ${formatDateOnly(m.release_date)}` : null, m.certificate, m.languages.join(", ")].filter(Boolean).join(" · ")}
                    onPress={() => go(() => router.push({ pathname: "/movie/[slug]", params: { slug: m.slug } }))}
                  />
                ))}
              </Group>
            )}
            {res.events.length > 0 && (
              <Group title="Events">
                {res.events.map((e) => (
                  <Item
                    key={e.id}
                    title={e.title}
                    sub={[e.category, e.next_session_at ? formatShowDate(e.next_session_at) : null].filter(Boolean).join(" · ")}
                    onPress={() => go(() => router.push({ pathname: "/event/[slug]", params: { slug: e.slug } }))}
                  />
                ))}
              </Group>
            )}
            {res.restaurants.length > 0 && (
              <Group title="Restaurants">
                {res.restaurants.map((r) => (
                  <Item
                    key={r.id}
                    title={r.title}
                    sub={`${r.venue_name} · ${formatPaise(r.cost_for_two_paise)} for two${r.veg_only ? " · Pure veg" : ""}`}
                    onPress={() => go(() => router.push({ pathname: "/restaurant/[slug]", params: { slug: r.slug } }))}
                  />
                ))}
              </Group>
            )}
          </>
        )}
      </ScrollView>
    </Screen>
  );
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <View style={{ marginTop: spacing.lg }}>
      <Text style={[type.caption, { textTransform: "uppercase", letterSpacing: 1 }]}>{title}</Text>
      <View style={styles.group}>{children}</View>
    </View>
  );
}

function Item({ title, sub, badge, onPress }: { title: string; sub: string; badge?: string; onPress: () => void }) {
  return (
    <Pressable onPress={onPress} accessibilityRole="button" style={({ pressed }) => [styles.item, pressed && { backgroundColor: colors.bg }]}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: spacing.sm }}>
        <Text style={[type.body, { fontWeight: "600", flexShrink: 1 }]} numberOfLines={1}>{title}</Text>
        {!!badge && <Text style={styles.badge}>{badge}</Text>}
      </View>
      {!!sub && <Text style={type.caption} numberOfLines={1}>{sub}</Text>}
    </Pressable>
  );
}

const styles = StyleSheet.create({
  box: {
    flexDirection: "row", alignItems: "center", gap: spacing.sm, marginTop: spacing.md, paddingHorizontal: spacing.md,
    backgroundColor: colors.surface, borderRadius: radius.card, borderWidth: 1, borderColor: colors.line,
  },
  recent: { paddingHorizontal: spacing.md, paddingVertical: 6, borderRadius: radius.pill, borderWidth: 1, borderColor: colors.line, backgroundColor: colors.surface },
  group: { marginTop: spacing.sm, backgroundColor: colors.surface, borderRadius: radius.card, borderWidth: 1, borderColor: colors.line, overflow: "hidden" },
  badge: {
    fontSize: 11, fontWeight: "600", color: colors.muted, borderWidth: 1, borderColor: colors.line,
    borderRadius: radius.pill, paddingHorizontal: 8, paddingVertical: 2, overflow: "hidden",
  },
  item: { paddingHorizontal: spacing.md, paddingVertical: spacing.md, borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line },
});
