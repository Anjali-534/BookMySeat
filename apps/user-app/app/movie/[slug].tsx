import { router, Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, Text, View } from "react-native";
import {
  apiErrorMessage,
  formatDateOnly,
  formatDuration,
  formatPaise,
  formatShowTime,
  isComingSoon,
  type Movie,
  type VenueShows,
} from "@bookmyseat/types";
import { Poster } from "@/components/Poster";
import { ErrorText } from "@/components/ui";
import { api } from "@/lib/api";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function MovieScreen() {
  const { slug } = useLocalSearchParams<{ slug: string }>();
  const { city } = useAppState();
  const [movie, setMovie] = useState<Movie | null>(null);
  const [dates, setDates] = useState<string[]>([]);
  const [date, setDate] = useState<string | undefined>();
  const [venues, setVenues] = useState<VenueShows[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async (d?: string) => {
    if (!city || !slug) return;
    setVenues(null);
    setError(null);
    try {
      const { data, error: err } = await api.GET("/api/v1/movies/{slug}/shows", {
        params: { path: { slug }, query: { city: city.slug, date: d } },
      });
      if (!data) throw err;
      setMovie(data.movie);
      setDates(data.dates);
      setDate(data.date);
      setVenues(data.venues);
    } catch (e) {
      setError(apiErrorMessage(e, "Couldn't load showtimes"));
      setVenues([]);
    }
  }, [city, slug]);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <ScrollView style={{ flex: 1, backgroundColor: colors.bg }} contentContainerStyle={{ padding: spacing.lg, paddingBottom: spacing.xxl }}>
      <Stack.Screen options={{ title: movie?.title ?? "" }} />
      {movie && (
        <View style={{ flexDirection: "row", gap: spacing.lg }}>
          <Poster slug={movie.slug} title={movie.title} uri={movie.poster_url} width={110} />
          <View style={{ flex: 1 }}>
            <Text style={type.title}>{movie.title}</Text>
            <Text style={[type.caption, { marginTop: spacing.xs }]}>
              {movie.certificate} · {formatDuration(movie.duration_min)} · {movie.genres.join(", ")}
            </Text>
            <Text style={type.caption}>{movie.languages.join(", ")}</Text>
            {isComingSoon(movie.release_date) && (
              <Text style={[type.caption, { marginTop: spacing.xs, fontWeight: "600", color: colors.primary }]}>
                Coming soon · Releases {formatDateOnly(movie.release_date)}
              </Text>
            )}
          </View>
        </View>
      )}
      {movie?.synopsis ? <Text style={[type.body, { marginTop: spacing.lg, lineHeight: 21 }]}>{movie.synopsis}</Text> : null}
      {error && <ErrorText>{error}</ErrorText>}

      <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ marginTop: spacing.xl }} contentContainerStyle={{ gap: spacing.sm }}>
        {dates.map((d) => {
          const on = d === date;
          return (
            <Pressable
              key={d}
              onPress={() => load(d)}
              accessibilityRole="button"
              accessibilityState={{ selected: on }}
              style={{
                paddingHorizontal: spacing.md, paddingVertical: spacing.sm, borderRadius: radius.btn, borderWidth: 1,
                borderColor: on ? colors.primary : colors.line, backgroundColor: on ? colors.primary : colors.surface,
              }}
            >
              <Text style={{ color: on ? colors.primaryFg : colors.ink, fontWeight: "500" }}>{formatDateOnly(d)}</Text>
            </Pressable>
          );
        })}
      </ScrollView>

      {venues === null ? (
        <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} />
      ) : venues.length === 0 ? (
        <Text style={[type.caption, { marginTop: spacing.lg }]}>
          {movie && isComingSoon(movie.release_date) && dates.length === 0
            ? `Coming soon. Bookings open once cinemas in ${city?.name ?? "your city"} list shows.`
            : `No shows in ${city?.name} on this date.`}
        </Text>
      ) : (
        venues.map((v) => (
          <View key={v.venue_id} style={{ marginTop: spacing.lg, padding: spacing.lg, backgroundColor: colors.surface, borderRadius: radius.card, borderWidth: 1, borderColor: colors.line }}>
            <Text style={type.heading}>{v.name}</Text>
            <Text style={type.caption}>{v.address}</Text>
            <View style={{ flexDirection: "row", flexWrap: "wrap", gap: spacing.sm, marginTop: spacing.md }}>
              {v.shows.map((s) => {
                const soldOut = s.seats_available === 0;
                const tint = soldOut ? colors.muted : s.seats_available / s.seat_count < 0.2 ? colors.warning : colors.success;
                return (
                  <Pressable
                    key={s.id}
                    disabled={soldOut}
                    onPress={() => router.push({ pathname: "/show/[id]", params: { id: s.id } })}
                    accessibilityRole="button"
                    accessibilityLabel={`${formatShowTime(s.starts_at)} ${s.language} ${s.format}${soldOut ? ", sold out" : ""}`}
                    style={{ borderWidth: 1, borderColor: tint, borderRadius: radius.btn, paddingVertical: spacing.sm, paddingHorizontal: spacing.md, opacity: soldOut ? 0.5 : 1 }}
                  >
                    <Text style={{ color: tint, fontWeight: "600", textAlign: "center" }}>{formatShowTime(s.starts_at)}</Text>
                    <Text style={{ color: colors.muted, fontSize: 11, textAlign: "center" }}>
                      {s.format} · {formatPaise(s.min_price_paise)}+
                    </Text>
                  </Pressable>
                );
              })}
            </View>
          </View>
        ))
      )}
    </ScrollView>
  );
}
