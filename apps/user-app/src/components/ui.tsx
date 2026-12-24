import { ActivityIndicator, Pressable, StyleSheet, Text, View, type ViewStyle } from "react-native";
import { SafeAreaView } from "react-native-safe-area-context";
import type { ReactNode } from "react";
import { colors, radius, spacing, type } from "@/theme/theme";

export function Screen({ children, style }: { children: ReactNode; style?: ViewStyle }) {
  return (
    <SafeAreaView style={[styles.screen, style]} edges={["top", "left", "right"]}>
      {children}
    </SafeAreaView>
  );
}

export function Button({
  title, onPress, disabled, loading, variant = "primary",
}: {
  title: string;
  onPress: () => void;
  disabled?: boolean;
  loading?: boolean;
  variant?: "primary" | "ghost";
}) {
  const isPrimary = variant === "primary";
  return (
    <Pressable
      accessibilityRole="button"
      onPress={onPress}
      disabled={disabled || loading}
      style={({ pressed }) => [
        styles.btn,
        isPrimary ? { backgroundColor: pressed ? colors.primaryPressed : colors.primary } : styles.ghost,
        (disabled || loading) && { opacity: 0.6 },
      ]}
    >
      {loading ? (
        <ActivityIndicator color={isPrimary ? colors.primaryFg : colors.primary} />
      ) : (
        <Text style={[styles.btnText, { color: isPrimary ? colors.primaryFg : colors.primary }]}>{title}</Text>
      )}
    </Pressable>
  );
}

export function EmptyState({ icon, title, body }: { icon?: ReactNode; title: string; body: string }) {
  return (
    <View style={styles.empty}>
      {icon}
      <Text style={[type.heading, { marginTop: spacing.md }]}>{title}</Text>
      <Text style={[type.caption, { marginTop: spacing.xs, textAlign: "center" }]}>{body}</Text>
    </View>
  );
}

export function ErrorText({ children }: { children: ReactNode }) {
  return <Text style={{ color: colors.danger, marginTop: spacing.sm }}>{children}</Text>;
}

const styles = StyleSheet.create({
  screen: { flex: 1, backgroundColor: colors.bg, paddingHorizontal: spacing.lg },
  btn: { height: 50, borderRadius: radius.btn, alignItems: "center", justifyContent: "center", paddingHorizontal: spacing.lg },
  ghost: { backgroundColor: "transparent" },
  btnText: { fontSize: 16, fontWeight: "600" },
  empty: {
    marginTop: spacing.xl, padding: spacing.xxl, alignItems: "center", backgroundColor: colors.surface,
    borderRadius: radius.card, borderWidth: StyleSheet.hairlineWidth, borderColor: colors.line,
  },
});
