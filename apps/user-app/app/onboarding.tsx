import { Ionicons } from "@expo/vector-icons";
import { useState } from "react";
import { StyleSheet, Text, View } from "react-native";
import { brand } from "@bookmyseat/brand";
import { Button, Screen } from "@/components/ui";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

const SLIDES = [
  { icon: "film-outline", title: "Movies near you", body: "Showtimes, seat maps and instant tickets for theatres in your city." },
  { icon: "ticket-outline", title: "Events & tables", body: "Concerts, comedy and restaurant reservations, all in one app." },
  { icon: "bus-outline", title: "Travel too", body: "Bus and flight tickets are on the way." },
] as const;

export default function Onboarding() {
  const { completeOnboarding } = useAppState();
  const [i, setI] = useState(0);
  const slide = SLIDES[i]!;
  const last = i === SLIDES.length - 1;
  return (
    <Screen style={styles.root}>
      <Text style={styles.brand}>{brand.name}</Text>
      <View style={styles.center}>
        <View style={styles.iconWrap}>
          <Ionicons name={slide.icon} size={56} color={colors.primary} />
        </View>
        <Text style={[type.title, styles.text]}>{slide.title}</Text>
        <Text style={[type.body, styles.text, { color: colors.muted }]}>{slide.body}</Text>
        <View style={styles.dots}>
          {SLIDES.map((_, d) => (
            <View key={d} style={[styles.dot, d === i && styles.dotOn]} />
          ))}
        </View>
      </View>
      <View style={{ gap: spacing.sm, paddingBottom: spacing.xl }}>
        <Button title={last ? "Get started" : "Next"} onPress={() => (last ? completeOnboarding() : setI(i + 1))} />
        {!last && <Button variant="ghost" title="Skip" onPress={completeOnboarding} />}
      </View>
    </Screen>
  );
}

const styles = StyleSheet.create({
  root: { justifyContent: "space-between" },
  brand: { marginTop: spacing.lg, fontSize: 18, fontWeight: "700", color: colors.ink },
  center: { alignItems: "center", paddingHorizontal: spacing.lg },
  iconWrap: {
    width: 112, height: 112, borderRadius: radius.pill, backgroundColor: "#ece8ff",
    alignItems: "center", justifyContent: "center", marginBottom: spacing.xl,
  },
  text: { textAlign: "center", marginTop: spacing.sm },
  dots: { flexDirection: "row", gap: 6, marginTop: spacing.xl },
  dot: { width: 8, height: 8, borderRadius: 4, backgroundColor: colors.line },
  dotOn: { width: 20, backgroundColor: colors.primary },
});
