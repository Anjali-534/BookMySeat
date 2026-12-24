import { router, useLocalSearchParams } from "expo-router";
import { useEffect, useState } from "react";
import { StyleSheet, Text, TextInput, View } from "react-native";
import { apiErrorMessage } from "@bookmyseat/types";
import { Button, ErrorText, Screen } from "@/components/ui";
import { api } from "@/lib/api";
import { useAppState } from "@/state/app-state";
import { colors, radius, spacing, type } from "@/theme/theme";

export default function OtpScreen() {
  const { phone = "", wait = "30" } = useLocalSearchParams<{ phone: string; wait: string }>();
  const { signIn } = useAppState();
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [resendIn, setResendIn] = useState(Number(wait) || 30);

  useEffect(() => {
    if (resendIn <= 0) return;
    const t = setTimeout(() => setResendIn((s) => s - 1), 1000);
    return () => clearTimeout(t);
  }, [resendIn]);

  async function verify(value = code) {
    if (!/^\d{6}$/.test(value)) return;
    setError(null);
    setBusy(true);
    try {
      const { data, error: err } = await api.POST("/api/v1/auth/otp/verify", { body: { phone, code: value } });
      if (data) {
        await signIn(data.session, data.user); // root guard switches to the tabs
        return;
      }
      const left = (err as any)?.error?.details?.attempts_left as number | undefined;
      setError(left !== undefined ? `Incorrect OTP. ${left} attempt${left === 1 ? "" : "s"} left.` : apiErrorMessage(err));
      setCode("");
    } catch {
      setError("Network error. Check your connection.");
    } finally {
      setBusy(false);
    }
  }

  async function resend() {
    setError(null);
    const { data, error: err } = await api.POST("/api/v1/auth/otp/send", { body: { phone } }).catch(() => ({ data: undefined, error: undefined }));
    if (data) setResendIn(data.resend_after_seconds);
    else setError(apiErrorMessage(err, "Couldn't resend OTP"));
  }

  return (
    <Screen>
      <Text style={[type.title, { marginTop: spacing.xl }]}>Enter OTP</Text>
      <Text style={[type.caption, { marginTop: spacing.xs }]}>
        Sent to +91 {phone}.{" "}
        <Text style={{ color: colors.primary }} onPress={() => router.back()}>Change</Text>
      </Text>
      <TextInput
        value={code}
        onChangeText={(t) => {
          const v = t.replace(/\D/g, "").slice(0, 6);
          setCode(v);
          if (v.length === 6) verify(v);
        }}
        keyboardType="number-pad"
        autoComplete="sms-otp"
        textContentType="oneTimeCode"
        maxLength={6}
        autoFocus
        style={styles.otp}
        accessibilityLabel="6-digit OTP"
      />
      {error && <ErrorText>{error}</ErrorText>}
      <View style={{ marginTop: spacing.xl, gap: spacing.sm }}>
        <Button title="Verify" onPress={() => verify()} disabled={code.length !== 6} loading={busy} />
        <Button
          variant="ghost"
          title={resendIn > 0 ? `Resend OTP in ${resendIn}s` : "Resend OTP"}
          onPress={resend}
          disabled={resendIn > 0}
        />
      </View>
    </Screen>
  );
}

const styles = StyleSheet.create({
  otp: {
    marginTop: spacing.xl, height: 56, borderWidth: 1, borderColor: colors.line, borderRadius: radius.btn,
    backgroundColor: colors.surface, fontSize: 24, letterSpacing: 12, textAlign: "center", color: colors.ink,
  },
});
