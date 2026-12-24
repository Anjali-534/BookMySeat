import { router, Stack, useLocalSearchParams } from "expo-router";
import { useEffect, useState } from "react";
import { ActivityIndicator, Linking, Pressable, ScrollView, Text, View } from "react-native";
import {
  ageLabel,
  apiErrorMessage,
  formatDuration,
  formatPaise,
  formatShowDate,
  formatShowTime,
  type PublicEvent,
  type PublicSession,
} from "@bookmyseat/types";
import { Poster } from "@/components/Poster";
import { ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function EventScreen() {
  const { slug } = useLocalSearchParams<{ slug: string }>();
  const { city } = useAppState();
  const [event, setEvent] = useState<PublicEvent | null>(null);
  const [sessions, setSessions] = useState<PublicSession[]>([]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!slug) return;
    api
      .GET("/api/v1/events/{slug}", { params: { path: { slug }, query: { city: city?.slug } } })
      .then(({ data, error: err }) => {
        if (!data) throw err;
        setEvent(data.event);
        setSessions(data.sessions);
      })
      .catch((e) => setError(apiErrorMessage(e, "Couldn't load this event")));
  }, [slug, city?.slug]);

  if (error) return <ErrorText>{error}</ErrorText>;
  if (!event) return <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />;

  return (
    <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg, paddingBottom: spacing.xxl }}>
      <Stack.Screen options={{ title: event.title }} />
      <View style={{ flexDirection: "row", gap: spacing.lg }}>
        <Poster slug={event.slug} title={event.title} uri={event.poster_url} width={110} />
        <View style={{ flex: 1 }}>
          <Text style={type.caption}>{event.category_name}</Text>
          <Text style={type.heading}>{event.title}</Text>
          <Text style={type.caption}>{[event.language, ageLabel(event.age_limit), formatDuration(event.duration_min)].filter(Boolean).join(" · ")}</Text>
        </View>
      </View>
      {!!event.description && <Text style={[type.body, { marginTop: spacing.lg }]}>{event.description}</Text>}
      {event.lineup.length > 0 && (
        <Text style={[type.caption, { marginTop: spacing.md }]}>
          Lineup: {event.lineup.map((l) => (l.role ? `${l.name} (${l.role})` : l.name)).join(", ")}
        </Text>
      )}

      <Text style={[type.heading, { marginTop: spacing.xl }]}>Dates</Text>
      {sessions.length === 0 && <Text style={[type.caption, { marginTop: spacing.sm }]}>No upcoming dates in {city?.name ?? "your city"}.</Text>}
      {sessions.map((s) => (
        <Pressable
          key={s.id}
          disabled={s.remaining <= 0}
          onPress={() => router.push({ pathname: "/session/[id]", params: { id: s.id } })}
          accessibilityRole="button"
          style={{
            marginTop: spacing.md, padding: spacing.lg, borderRadius: radius.card, borderWidth: 1, borderColor: colors.line,
            backgroundColor: colors.surface, opacity: s.remaining <= 0 ? 0.6 : 1,
          }}
        >
          <Text style={[type.body, { fontWeight: "600" }]}>
            {formatShowDate(s.starts_at)}, {formatShowTime(s.starts_at)}
          </Text>
          <Text style={type.caption}>{[s.venue_name, s.screen_name].filter(Boolean).join(", ")}</Text>
          <Text style={type.caption}>
            {s.seating_mode === "seated" ? "Reserved seating" : "General admission"}
            {s.remaining <= 0 ? " · Sold out" : s.min_price_paise > 0 ? ` · from ${formatPaise(s.min_price_paise)}` : ""}
          </Text>
          <Text style={[type.caption, { color: colors.primary, marginTop: spacing.xs }]} onPress={() => Linking.openURL(s.map_url)}>
            Open in Maps
          </Text>
        </Pressable>
      ))}

      {!!event.terms && (
        <>
          <Text style={[type.heading, { marginTop: spacing.xl }]}>Terms</Text>
          <Text style={[type.caption, { marginTop: spacing.sm }]}>{event.terms}</Text>
        </>
      )}
    </ScrollView>
  );
}
