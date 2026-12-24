import { router } from "expo-router";
import { useState } from "react";
import { KeyboardAvoidingView, Platform, StyleSheet, Text, TextInput, View } from "react-native";
import { apiErrorCode, apiErrorMessage } from "@bookmyseat/types";
import { Button, ErrorText, Screen } from "@/components/ui";
import { api } from "@/lib/api";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function PhoneScreen() {
  const { city, changeCity } = useAppState();
  const [phone, setPhone] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const valid = /^[6-9]\d{9}$/.test(phone);

  async function send() {
    setError(null);
    setBusy(true);
    try {
      const { data, error: err } = await api.POST("/api/v1/auth/otp/send", { body: { phone } });
      // A cooldown means an OTP was already sent: go to the code screen anyway.
      if (data || apiErrorCode(err) === "otp_cooldown") {
        const wait = String(data?.resend_after_seconds ?? (err as any)?.error?.details?.retry_after_seconds ?? 30);
        router.push({ pathname: "/otp", params: { phone, wait } });
        return;
      }
      setError(apiErrorMessage(err));
    } catch {
      setError("Network error. Check your connection.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Screen>
      <KeyboardAvoidingView behavior={Platform.OS === "ios" ? "padding" : undefined} style={{ flex: 1 }}>
        <Text style={[type.title, { marginTop: spacing.xl }]}>Log in</Text>
        <Text style={[type.caption, { marginTop: spacing.xs }]}>
          Booking in {city?.name}.{" "}
          <Text style={{ color: colors.primary }} onPress={changeCity}>Change city</Text>
        </Text>

        <Text style={[type.body, { marginTop: spacing.xl, fontWeight: "500" }]}>Mobile number</Text>
        <View style={styles.inputRow}>
          <Text style={styles.prefix}>+91</Text>
          <TextInput
            value={phone}
            onChangeText={(t) => setPhone(t.replace(/\D/g, "").slice(0, 10))}
            keyboardType="number-pad"
            autoComplete="tel"
            textContentType="telephoneNumber"
            maxLength={10}
            placeholder="98765 43210"
            placeholderTextColor={colors.muted}
            style={styles.input}
            autoFocus
            accessibilityLabel="10-digit mobile number"
          />
        </View>
        {error && <ErrorText>{error}</ErrorText>}
        <View style={{ marginTop: spacing.xl }}>
          <Button title="Get OTP" onPress={send} disabled={!valid} loading={busy} />
        </View>
      </KeyboardAvoidingView>
    </Screen>
  );
}

const styles = StyleSheet.create({
  inputRow: {
    marginTop: spacing.sm, flexDirection: "row", alignItems: "center", backgroundColor: colors.surface,
    borderWidth: 1, borderColor: colors.line, borderRadius: radius.btn, overflow: "hidden",
  },
  prefix: { paddingHorizontal: spacing.md, color: colors.muted, fontSize: 16, borderRightWidth: 1, borderRightColor: colors.line, paddingVertical: 14 },
  input: { flex: 1, paddingHorizontal: spacing.md, fontSize: 18, color: colors.ink, height: 50 },
});
