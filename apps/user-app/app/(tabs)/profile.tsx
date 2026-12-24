import Constants from "expo-constants";
import { Alert, StyleSheet, Text, View } from "react-native";
import { brand } from "@bookmyseat/brand";
import { Button, Screen } from "@/components/ui";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function Profile() {
  const { user, city, changeCity, signOut } = useAppState();
  return (
    <Screen>
      <Text style={[type.title, { marginTop: spacing.lg }]}>Profile</Text>
      <View style={styles.card}>
        <Row label="Mobile" value={user?.phone ?? "-"} />
        <Row label="Name" value={user?.name ?? "Not set"} />
        <Row label="City" value={city?.name ?? "-"} last />
      </View>
      <View style={{ gap: spacing.sm, marginTop: spacing.xl }}>
        <Button variant="ghost" title="Change city" onPress={changeCity} />
        <Button
          title="Log out"
          onPress={() =>
            Alert.alert("Log out?", undefined, [
              { text: "Cancel", style: "cancel" },
              { text: "Log out", style: "destructive", onPress: signOut },
            ])
          }
        />
      </View>
      <Text style={[type.caption, { textAlign: "center", marginTop: spacing.xl }]}>
        {brand.name} v{Constants.expoConfig?.version}
      </Text>
    </Screen>
  );
}

function Row({ label, value, last }: { label: string; value: string; last?: boolean }) {
  return (
    <View style={[styles.row, !last && { borderBottomWidth: StyleSheet.hairlineWidth, borderBottomColor: colors.line }]}>
      <Text style={type.caption}>{label}</Text>
      <Text style={type.body}>{value}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  card: {
    marginTop: spacing.xl, backgroundColor: colors.surface, borderRadius: radius.card,
    borderWidth: StyleSheet.hairlineWidth, borderColor: colors.line, paddingHorizontal: spacing.lg,
  },
  row: { flexDirection: "row", justifyContent: "space-between", paddingVertical: spacing.lg },
});
