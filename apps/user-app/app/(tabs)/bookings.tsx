import { Ionicons } from "@expo/vector-icons";
import { router, useFocusEffect } from "expo-router";
import { useCallback, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, RefreshControl, Text, View } from "react-native";
import { BOOKING_STATUS_LABELS, formatPaise, formatShowDate, formatShowTime, type BookingSummary } from "@bookmyseat/types";
import { EmptyState, Screen } from "@/components/ui";
import { api } from "@/lib/api";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function Bookings() {
  const [items, setItems] = useState<BookingSummary[] | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  const load = useCallback(async () => {
    const { data } = await api.GET("/api/v1/bookings").catch(() => ({ data: undefined }));
    setItems((data?.bookings ?? []).filter((b) => b.status !== "pending_payment"));
  }, []);

  useFocusEffect(
    useCallback(() => {
      load();
    }, [load]),
  );

  return (
    <Screen>
      <Text style={[type.title, { marginTop: spacing.lg }]}>My Bookings</Text>
      {items === null ? (
        <ActivityIndicator style={{ marginTop: spacing.xl }} color={colors.primary} />
      ) : (
        <FlatList
          data={items}
          keyExtractor={(b) => b.id}
          style={{ marginTop: spacing.lg }}
          refreshControl={<RefreshControl refreshing={refreshing} onRefresh={async () => { setRefreshing(true); await load(); setRefreshing(false); }} />}
          ItemSeparatorComponent={() => <View style={{ height: spacing.sm }} />}
          ListEmptyComponent={
            <EmptyState icon={<Ionicons name="ticket-outline" size={40} color={colors.primary} />} title="No bookings yet" body="Your tickets will appear here." />
          }
          renderItem={({ item: b }) => (
            <Pressable
              onPress={() => router.push({ pathname: "/booking/[id]", params: { id: b.id } })}
              accessibilityRole="button"
              style={{ backgroundColor: colors.surface, borderRadius: radius.card, borderWidth: 1, borderColor: colors.line, padding: spacing.lg }}
            >
              <View style={{ flexDirection: "row", justifyContent: "space-between" }}>
                <Text style={[type.heading, { flex: 1 }]} numberOfLines={1}>{b.title}</Text>
                <Text style={[type.caption, { color: b.status === "confirmed" ? colors.success : colors.muted }]}>{BOOKING_STATUS_LABELS[b.status]}</Text>
              </View>
              <Text style={type.caption}>{formatShowDate(b.starts_at)}, {formatShowTime(b.starts_at)} · {b.venue_name}</Text>
              <Text style={type.caption}>
                {b.vertical === "event" ? "Event" : b.vertical === "restaurant" ? "Table" : "Movie"} · {b.seats} · {formatPaise(b.total_paise)}
              </Text>
            </Pressable>
          )}
        />
      )}
    </Screen>
  );
}
