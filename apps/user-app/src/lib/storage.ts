import * as SecureStore from "expo-secure-store";
import type { City, Session, User } from "@bookmyseat/types";

// Everything is kept in SecureStore (Keystore / Keychain). Values are small,
// and tokens must never sit in plain AsyncStorage.
const K = {
  onboarded: "onboarded_v1",
  city: "city_v1",
  access: "session_access",
  refresh: "session_refresh",
  user: "session_user",
};

export type StoredCity = Pick<City, "id" | "slug" | "name">;

async function getJSON<T>(key: string): Promise<T | null> {
  const v = await SecureStore.getItemAsync(key);
  if (!v) return null;
  try {
    return JSON.parse(v) as T;
  } catch {
    return null;
  }
}

export const storage = {
  getOnboarded: async () => (await SecureStore.getItemAsync(K.onboarded)) === "1",
  setOnboarded: () => SecureStore.setItemAsync(K.onboarded, "1"),

  getCity: () => getJSON<StoredCity>(K.city),
  setCity: (c: StoredCity) => SecureStore.setItemAsync(K.city, JSON.stringify(c)),
  clearCity: () => SecureStore.deleteItemAsync(K.city),

  getTokens: async () => ({
    access: await SecureStore.getItemAsync(K.access),
    refresh: await SecureStore.getItemAsync(K.refresh),
  }),
  setSession: async (s: Session) => {
    await SecureStore.setItemAsync(K.access, s.access_token);
    await SecureStore.setItemAsync(K.refresh, s.refresh_token);
  },
  getUser: () => getJSON<User>(K.user),
  setUser: (u: User) => SecureStore.setItemAsync(K.user, JSON.stringify(u)),
  clearSession: async () => {
    await SecureStore.deleteItemAsync(K.access);
    await SecureStore.deleteItemAsync(K.refresh);
    await SecureStore.deleteItemAsync(K.user);
  },
};
