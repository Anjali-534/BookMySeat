import { Image, StyleSheet, Text, View, type ViewStyle } from "react-native";
import { posterColors } from "@bookmyseat/types";
import { radius, spacing } from "@/theme/theme";

/**
 * Movie poster. Without a poster_url (all demo movies) it draws a placeholder
 * from the slug's colours and the title. No real artwork is used.
 */
export function Poster({ slug, title, uri, width, style }: { slug: string; title: string; uri?: string | null; width: number; style?: ViewStyle }) {
  const size = { width, height: Math.round(width * 1.5) };
  if (uri) {
    return <Image source={{ uri }} accessibilityLabel={`${title} poster`} style={[styles.base, size, style as object]} />;
  }
  const [a, b] = posterColors(slug);
  return (
    <View accessibilityRole="image" accessibilityLabel={`${title} (placeholder poster)`} style={[styles.base, size, { backgroundColor: b }, style]}>
      <View style={[StyleSheet.absoluteFill, { backgroundColor: a, opacity: 0.85, bottom: "45%" }]} />
      <View style={styles.text}>
        <Text style={styles.tag}>PLACEHOLDER</Text>
        <Text style={[styles.title, { fontSize: width > 140 ? 20 : 15 }]} numberOfLines={3}>{title}</Text>
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  base: { borderRadius: radius.card, overflow: "hidden" },
  text: { flex: 1, justifyContent: "flex-end", padding: spacing.md },
  tag: { color: "rgba(255,255,255,0.6)", fontSize: 9, letterSpacing: 1.5, fontWeight: "600" },
  title: { color: "#fff", fontWeight: "700", marginTop: 2 },
});
