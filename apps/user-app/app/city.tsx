import { Ionicons } from "@expo/vector-icons";
import { useCallback, useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, StyleSheet, Text, View } from "react-native";
import { apiErrorMessage, type City } from "@bookmyseat/types";
import { Button, ErrorText, Screen } from "@/components/ui";
import { api, API_URL } from "@/lib/api";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function CityPicker() {
  const { chooseCity } = useAppState();
  const [cities, setCities] = useState<City[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setError(null);
    setCities(null);
    if (!API_URL) {
      setError("EXPO_PUBLIC_API_URL is not set. See apps/user-app/.env.example.");
      setCities([]);
      return;
    }
    try {
      const { data, error: err } = await api.GET("/api/v1/cities");
      if (!data) throw err;
      setCities(data.cities);
    } catch (e) {
      setError(apiErrorMessage(e, `Can't reach the server at ${API_URL}`));
      setCities([]);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <Screen>
      <Text style={[type.title, { marginTop: spacing.xl }]}>Pick your city</Text>
      <Text style={[type.caption, { marginTop: spacing.xs }]}>We&apos;ll show movies and events near you.</Text>
      {cities === null ? (
        <ActivityIndicator style={{ marginTop: spacing.xxl }} color={colors.primary} />
      ) : (
        <FlatList
          style={{ marginTop: spacing.xl }}
          data={cities}
          keyExtractor={(c) => c.id}
          ItemSeparatorComponent={() => <View style={{ height: spacing.sm }} />}
          renderItem={({ item }) => (
            <Pressable
              accessibilityRole="button"
              onPress={() => chooseCity({ id: item.id, slug: item.slug, name: item.name })}
              style={({ pressed }) => [styles.row, pressed && { borderColor: colors.primary }]}
            >
              <Ionicons name="location-outline" size={20} color={colors.primary} />
              <View style={{ flex: 1 }}>
                <Text style={type.heading}>{item.name}</Text>
                <Text style={type.caption}>{item.state}</Text>
              </View>
              <Ionicons name="chevron-forward" size={18} color={colors.muted} />
            </Pressable>
          )}
          ListFooterComponent={
            error ? (
              <View style={{ gap: spacing.md }}>
                <ErrorText>{error}</ErrorText>
                <Button title="Try again" onPress={load} />
              </View>
            ) : undefined
          }
        />
      )}
    </Screen>
  );
}

const styles = StyleSheet.create({
  row: {
    flexDirection: "row", alignItems: "center", gap: spacing.md, padding: spacing.lg,
    backgroundColor: colors.surface, borderRadius: radius.card, borderWidth: 1, borderColor: colors.line,
  },
});
