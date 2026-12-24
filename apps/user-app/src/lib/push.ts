import Constants from "expo-constants";
import * as Device from "expo-device";
import * as Notifications from "expo-notifications";
import * as SecureStore from "expo-secure-store";
import { Platform } from "react-native";
import { api } from "@/lib/api";

const TOKEN_KEY = "push_token_v1";

// Show booking notifications even while the app is open.
Notifications.setNotificationHandler({
  handleNotification: async () => ({
    shouldShowBanner: true,
    shouldShowList: true,
    shouldPlaySound: true,
    shouldSetBadge: false,
  }),
});

export type PushStatus = "registered" | "denied" | "unsupported" | "no_project" | "error";

/**
 * Gets this device's Expo push token and registers it with the API
 * (POST /api/v1/me/devices). Safe to call on every launch.
 *
 * Remote push needs a real device, and on Android a development build:
 * Expo Go (SDK 53+) no longer delivers remote notifications on Android, and
 * getExpoPushTokenAsync needs the EAS project id (set EAS_PROJECT_ID).
 */
export async function registerForPush(): Promise<PushStatus> {
  try {
    if (!Device.isDevice) return "unsupported";
    if (Platform.OS === "android") {
      await Notifications.setNotificationChannelAsync("default", {
        name: "Bookings",
        importance: Notifications.AndroidImportance.HIGH,
      });
    }
    let { status } = await Notifications.getPermissionsAsync();
    if (status !== "granted") ({ status } = await Notifications.requestPermissionsAsync());
    if (status !== "granted") return "denied";

    const projectId =
      (Constants.expoConfig?.extra?.eas as { projectId?: string } | undefined)?.projectId ?? Constants.easConfig?.projectId;
    if (!projectId) return "no_project";
    const { data: token } = await Notifications.getExpoPushTokenAsync({ projectId });
    const { response } = await api.POST("/api/v1/me/devices", {
      body: {
        platform: Platform.OS === "ios" ? "ios" : "android",
        expo_push_token: token,
        app_version: Constants.expoConfig?.version,
      },
    });
    if (!response.ok) return "error";
    await SecureStore.setItemAsync(TOKEN_KEY, token);
    return "registered";
  } catch {
    // Expo Go on Android, no Play Services, offline…: the app works without push.
    return "unsupported";
  }
}

/** Stops pushes to this device for the signed-in user (call before logout). */
export async function unregisterPush(): Promise<void> {
  try {
    const token = await SecureStore.getItemAsync(TOKEN_KEY);
    if (!token) return;
    await api.DELETE("/api/v1/me/devices", { body: { expo_push_token: token } });
    await SecureStore.deleteItemAsync(TOKEN_KEY);
  } catch {
    /* best effort */
  }
}

/** Booking id carried by a tapped notification, if any. */
export function bookingIdFrom(r: Notifications.NotificationResponse | null): string | undefined {
  const id = r?.notification.request.content.data?.booking_id;
  return typeof id === "string" ? id : undefined;
}
