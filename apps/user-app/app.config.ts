import { existsSync } from "node:fs";
import type { ConfigContext, ExpoConfig } from "expo/config";
// Brand strings come from the single shared file.
import brand from "../../packages/brand/brand.json";

export default ({ config }: ConfigContext): ExpoConfig => ({
  ...config,
  name: brand.name,
  // Keep the slug stable: EAS links builds to it.
  slug: "bookmyseat",
  scheme: brand.mobile.scheme,
  version: "0.1.0",
  orientation: "portrait",
  userInterfaceStyle: "light",
  ios: {
    bundleIdentifier: brand.mobile.iosBundleId,
    supportsTablet: false,
  },
  android: {
    package: brand.mobile.androidPackage,
    // Firebase config for Android push (FCM). Optional: without it the app builds,
    // but Android devices get no push token. See README "Push notifications".
    ...(existsSync("./google-services.json") ? { googleServicesFile: "./google-services.json" } : {}),
  },
  plugins: [
    "expo-router",
    "expo-secure-store",
    ["expo-notifications", { color: "#5b3df5" }],
    ["expo-calendar", { calendarPermission: "Lets you add your movie bookings to your calendar." }],
  ],
  experiments: { typedRoutes: true },
  extra: {
    // Set EAS_PROJECT_ID after `eas init` (see README). Not a secret.
    eas: process.env.EAS_PROJECT_ID ? { projectId: process.env.EAS_PROJECT_ID } : undefined,
  },
});
