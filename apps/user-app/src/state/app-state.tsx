import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import type { Session, User } from "@bookmyseat/types";
import { api, setSessionExpiredHandler } from "@/lib/api";
import { registerForPush, unregisterPush } from "@/lib/push";
import { storage, type StoredCity } from "@/lib/storage";

type AppState = {
  ready: boolean;
  onboarded: boolean;
  city: StoredCity | null;
  user: User | null;
  completeOnboarding: () => Promise<void>;
  chooseCity: (c: StoredCity) => Promise<void>;
  changeCity: () => Promise<void>;
  signIn: (s: Session, u: User) => Promise<void>;
  signOut: () => Promise<void>;
};

const Ctx = createContext<AppState | null>(null);

export function AppStateProvider({ children }: { children: ReactNode }) {
  const [ready, setReady] = useState(false);
  const [onboarded, setOnboarded] = useState(false);
  const [city, setCity] = useState<StoredCity | null>(null);
  const [user, setUser] = useState<User | null>(null);

  useEffect(() => {
    (async () => {
      const [o, c, u, t] = await Promise.all([
        storage.getOnboarded(), storage.getCity(), storage.getUser(), storage.getTokens(),
      ]);
      setOnboarded(o);
      setCity(c);
      setUser(t.refresh ? u : null);
      setReady(true);
    })();
  }, []);

  // Register this device for booking notifications whenever someone is signed in.
  const userId = user?.id;
  useEffect(() => {
    if (userId) registerForPush().catch(() => undefined);
  }, [userId]);

  useEffect(() => {
    setSessionExpiredHandler(() => setUser(null));
    return () => setSessionExpiredHandler(null);
  }, []);

  const completeOnboarding = useCallback(async () => {
    await storage.setOnboarded();
    setOnboarded(true);
  }, []);

  const chooseCity = useCallback(async (c: StoredCity) => {
    await storage.setCity(c);
    setCity(c);
    // Keep the server profile's home city in step when logged in (best effort).
    const { refresh } = await storage.getTokens();
    if (refresh) api.PATCH("/api/v1/me", { body: { home_city_id: c.id } }).catch(() => undefined);
  }, []);

  const changeCity = useCallback(async () => {
    await storage.clearCity();
    setCity(null);
  }, []);

  const signIn = useCallback(async (s: Session, u: User) => {
    await storage.setSession(s);
    await storage.setUser(u);
    setUser(u);
    const c = await storage.getCity();
    if (c && u.home_city_id !== c.id) {
      api.PATCH("/api/v1/me", { body: { home_city_id: c.id } }).catch(() => undefined);
    }
  }, []);

  const signOut = useCallback(async () => {
    await unregisterPush(); // before the session is gone (needs auth)
    const { refresh } = await storage.getTokens();
    if (refresh) {
      api.POST("/api/v1/auth/logout", { body: { refresh_token: refresh } }).catch(() => undefined);
    }
    await storage.clearSession();
    setUser(null);
  }, []);

  const value = useMemo<AppState>(
    () => ({ ready, onboarded, city, user, completeOnboarding, chooseCity, changeCity, signIn, signOut }),
    [ready, onboarded, city, user, completeOnboarding, chooseCity, changeCity, signIn, signOut],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useAppState() {
  const v = useContext(Ctx);
  if (!v) throw new Error("useAppState outside AppStateProvider");
  return v;
}
