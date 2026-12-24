import { Stack } from "expo-router";
import { colors } from "@/theme/theme";

// Entering the (auth) group always starts at the phone screen.
export const unstable_settings = { initialRouteName: "login" };

export default function AuthLayout() {
  return (
    <Stack screenOptions={{ headerShown: false, contentStyle: { backgroundColor: colors.bg } }}>
      <Stack.Screen name="login" />
      <Stack.Screen name="otp" />
    </Stack>
  );
}
