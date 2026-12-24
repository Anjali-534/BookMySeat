import { Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import { categoryName, DEFAULT_CATEGORY_COLOURS, type LayoutCategory, type MapSeat } from "@bookmyseat/types";
import { colors, spacing, type } from "@/theme/theme";

const SEAT = 26;

type Props = {
  seats: MapSeat[];
  selected: string[];
  categories: LayoutCategory[];
  onToggle: (s: MapSeat) => void;
  stageLabel: string;
};

/** Seat map with the layout's own category colours (movies and seated events). */
export function SeatGrid({ seats, selected, categories, onToggle, stageLabel }: Props) {
  const colourOf = new Map(categories.map((c) => [c.id, c.colour]));
  const tintOf = (cat: string) => colourOf.get(cat) ?? DEFAULT_CATEGORY_COLOURS[cat] ?? colors.muted;
  const rows: { label: string; seats: MapSeat[] }[] = [];
  for (const s of seats) {
    const last = rows[rows.length - 1];
    if (last && last.label === s.row_label) last.seats.push(s);
    else rows.push({ label: s.row_label, seats: [s] });
  }
  const cols = Math.max(...seats.map((s) => s.col_index)) + 1;

  return (
    <View>
      <View style={styles.screenBar} />
      <Text style={[type.caption, { textAlign: "center", fontSize: 10, letterSpacing: 1.5 }]}>{stageLabel.toUpperCase()}</Text>
      <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ paddingVertical: spacing.lg }}>
        <View>
          {rows.map((r) => (
            <View key={r.label} style={{ flexDirection: "row", alignItems: "center", marginBottom: 6 }}>
              <Text style={{ width: 18, color: colors.muted, fontSize: 11 }}>{r.label}</Text>
              <View style={{ width: cols * (SEAT + 4), height: SEAT }}>
                {r.seats.map((s) => {
                  const mine = selected.includes(s.seat_id);
                  const taken = s.status !== "available";
                  const tint = tintOf(s.category);
                  return (
                    <Pressable
                      key={s.seat_id}
                      onPress={() => onToggle(s)}
                      disabled={taken}
                      accessibilityRole="button"
                      accessibilityState={{ selected: mine, disabled: taken }}
                      accessibilityLabel={`${s.row_label}${s.seat_number} ${categoryName(s.category, categories)}${taken ? " unavailable" : ""}`}
                      style={[
                        styles.seat,
                        { left: s.col_index * (SEAT + 4), borderColor: taken ? colors.line : mine ? colors.primary : tint },
                        mine && { backgroundColor: colors.primary },
                        taken && { backgroundColor: colors.line },
                      ]}
                    >
                      <Text style={{ fontSize: 9, color: mine ? colors.primaryFg : taken ? colors.muted : tint }}>{s.seat_number}</Text>
                    </Pressable>
                  );
                })}
              </View>
            </View>
          ))}
        </View>
      </ScrollView>
      <View style={{ flexDirection: "row", flexWrap: "wrap", gap: spacing.md }}>
        {categories.map((c) => (
          <View key={c.id} style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
            <View style={{ width: 10, height: 10, borderRadius: 3, borderWidth: 2, borderColor: tintOf(c.id) }} />
            <Text style={type.caption}>{c.name}</Text>
          </View>
        ))}
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  screenBar: { height: 5, borderRadius: 3, backgroundColor: colors.line, marginHorizontal: "15%", marginTop: spacing.xl, marginBottom: spacing.xs },
  seat: { position: "absolute", width: SEAT, height: SEAT, borderRadius: 6, borderWidth: 1, alignItems: "center", justifyContent: "center" },
});
