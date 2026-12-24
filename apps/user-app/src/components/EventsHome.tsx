import { Ionicons } from "@expo/vector-icons";
import { router } from "expo-router";
import { useCallback, useEffect, useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, Text, View } from "react-native";
import { apiErrorMessage, formatPaise, formatShowDate, formatShowTime, type CityEvent, type EventCategory } from "@bookmyseat/types";
import { Poster } from "@/components/Poster";
import { EmptyState, ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

type When = "all" | "today" | "weekend" | "date";

/** Next 7 days as YYYY-MM-DD in IST. */
function nextDays(n: number): string[] {
  const out: string[] = [];
  const fmt = new Intl.DateTimeFormat("en-CA", { timeZone: "Asia/Kolkata", year: "numeric", month: "2-digit", day: "2-digit" });
  for (let i = 0; i < n; i++) out.push(fmt.format(new Date(Date.now() + i * 86_400_000)));
  return out;
}

export function Chip({ label, active, onPress }: { label: string; active: boolean; onPress: () => void }) {
  return (
    <Pressable
      onPress={onPress}
      accessibilityRole="button"
      accessibilityState={{ selected: active }}
      style={{
        paddingHorizontal: spacing.md, paddingVertical: 6, borderRadius: radius.pill, borderWidth: 1,
        borderColor: active ? colors.ink : colors.line, backgroundColor: active ? colors.ink : colors.surface,
      }}
    >
      <Text style={{ color: active ? colors.surface : colors.ink, fontSize: 13 }}>{label}</Text>
    </Pressable>
  );
}

/** Events for the city: category chips, Today / This weekend / a date, and the list. */
export function EventsHome({ citySlug, cityName }: { citySlug: string; cityName: string }) {
  const [cats, setCats] = useState<EventCategory[]>([]);
  const [category, setCategory] = useState<string | undefined>();
  const [when, setWhen] = useState<When>("all");
  const [date, setDate] = useState<string | undefined>();
  const [events, setEvents] = useState<CityEvent[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setError(null);
    setEvents(null);
    try {
      const { data, error: err } = await api.GET("/api/v1/cities/{slug}/events", {
        params: { path: { slug: citySlug }, query: { category, when: when === "all" ? undefined : when, date: when === "date" ? date : undefined } },
      });
      if (!data) throw err;
      setEvents(data.events);
      setCats(data.categories);
    } catch (e) {
      setError(apiErrorMessage(e, "Couldn't load events"));
      setEvents([]);
    }
  }, [citySlug, category, when, date]);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <View>
      <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm, marginTop: spacing.lg }}>
        <Chip label="All" active={!category} onPress={() => setCategory(undefined)} />
        {cats.map((c) => (
          <Chip key={c.slug} label={c.name} active={category === c.slug} onPress={() => setCategory(c.slug)} />
        ))}
      </ScrollView>
      <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: spacing.sm, marginTop: spacing.sm }}>
        <Chip label="Any day" active={when === "all"} onPress={() => setWhen("all")} />
        <Chip label="Today" active={when === "today"} onPress={() => setWhen("today")} />
        <Chip label="This weekend" active={when === "weekend"} onPress={() => setWhen("weekend")} />
        {nextDays(7).slice(1).map((d) => (
          <Chip key={d} label={formatShowDate(`${d}T12:00:00+05:30`)} active={when === "date" && date === d} onPress={() => { setWhen("date"); setDate(d); }} />
        ))}
      </ScrollView>

      {error && <ErrorText>{error}</ErrorText>}
      {events === null ? (
        <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} />
      ) : events.length === 0 ? (
        <EmptyState
          icon={<Ionicons name="musical-notes-outline" size={40} color={colors.primary} />}
          title={`No events in ${cityName} for this filter`}
          body="Try another day or category, or run the seed script on the API for demo events."
        />
      ) : (
        <View style={{ flexDirection: "row", flexWrap: "wrap", justifyContent: "space-between", marginTop: spacing.md }}>
          {events.map((e) => (
            <Pressable
              key={e.id}
              onPress={() => router.push({ pathname: "/event/[slug]", params: { slug: e.slug } })}
              accessibilityRole="button"
              style={{ width: "48%", marginBottom: spacing.lg }}
            >
              <Poster slug={e.slug} title={e.title} uri={e.poster_url} width={160} style={{ width: "100%", height: undefined, aspectRatio: 2 / 3 }} />
              <Text style={[type.body, { fontWeight: "600", marginTop: spacing.xs }]} numberOfLines={1}>{e.title}</Text>
              <Text style={type.caption} numberOfLines={1}>
                {formatShowDate(e.next_session_at)}, {formatShowTime(e.next_session_at)}
              </Text>
              <Text style={type.caption} numberOfLines={1}>{e.venue_name}</Text>
              {e.min_price_paise > 0 && <Text style={[type.caption, { color: colors.ink }]}>From {formatPaise(e.min_price_paise)}</Text>}
            </Pressable>
          ))}
        </View>
      )}
    </View>
  );
}
