import { router, Stack } from "expo-router";
import * as Notifications from "expo-notifications";
import * as SplashScreen from "expo-splash-screen";
import { StatusBar } from "expo-status-bar";
import { useEffect } from "react";
import { SafeAreaProvider } from "react-native-safe-area-context";
import { bookingIdFrom } from "@/lib/push";
import { AppStateProvider, useAppState } from "@/state/app-state";
import { colors } from "@/theme/theme";

SplashScreen.preventAutoHideAsync().catch(() => undefined);

const headerOpts = {
  headerShown: true,
  title: "",
  headerTintColor: colors.primary,
  headerStyle: { backgroundColor: colors.surface },
  headerTitleStyle: { color: colors.ink },
  headerBackTitle: "Back",
};

// Flow: onboarding → city picker → phone OTP login → tabs.
// Stack.Protected screens are only reachable while their guard is true, and
// Expo Router redirects automatically when the state changes.
function RootNavigator() {
  const { ready, onboarded, city, user } = useAppState();

  useEffect(() => {
    if (ready) SplashScreen.hideAsync().catch(() => undefined);
  }, [ready]);

  // Tapping a booking notification opens that ticket (also when it launched the app).
  const signedIn = ready && onboarded && !!city && !!user;
  useEffect(() => {
    if (!signedIn) return;
    const open = (id?: string) => id && router.push({ pathname: "/booking/[id]", params: { id } });
    open(bookingIdFrom(Notifications.getLastNotificationResponse()));
    const sub = Notifications.addNotificationResponseReceivedListener((r) => open(bookingIdFrom(r)));
    return () => sub.remove();
  }, [signedIn]);
  if (!ready) return null;

  return (
    <Stack screenOptions={{ headerShown: false, contentStyle: { backgroundColor: colors.bg } }}>
      <Stack.Protected guard={!onboarded}>
        <Stack.Screen name="onboarding" />
      </Stack.Protected>
      <Stack.Protected guard={onboarded && !city}>
        <Stack.Screen name="city" />
      </Stack.Protected>
      <Stack.Protected guard={onboarded && !!city && !user}>
        <Stack.Screen name="(auth)" />
      </Stack.Protected>
      <Stack.Protected guard={onboarded && !!city && !!user}>
        <Stack.Screen name="(tabs)" />
        <Stack.Screen name="movie/[slug]" options={headerOpts} />
        <Stack.Screen name="show/[id]" options={headerOpts} />
        <Stack.Screen name="event/[slug]" options={headerOpts} />
        <Stack.Screen name="session/[id]" options={headerOpts} />
        <Stack.Screen name="restaurant/[slug]" options={headerOpts} />
        <Stack.Screen name="booking/[id]" options={headerOpts} />
        <Stack.Screen name="bus/index" options={headerOpts} />
        <Stack.Screen name="bus/[tripId]" options={headerOpts} />
        <Stack.Screen name="flights/index" options={headerOpts} />
        <Stack.Screen name="flights/[offerId]" options={headerOpts} />
      </Stack.Protected>
    </Stack>
  );
}

export default function RootLayout() {
  return (
    <SafeAreaProvider>
      <AppStateProvider>
        <StatusBar style="dark" />
        <RootNavigator />
      </AppStateProvider>
    </SafeAreaProvider>
  );
}
