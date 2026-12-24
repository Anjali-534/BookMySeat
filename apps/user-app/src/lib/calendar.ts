import * as Calendar from "expo-calendar/legacy";
import { Alert } from "react-native";
import type { Booking } from "@bookmyseat/types";

/**
 * Opens the system "add event" screen pre-filled with the show. The user
 * picks the calendar and confirms, so no calendar permission is requested.
 * (The legacy API: the new object API in expo-calendar is stubbed in Expo Go.)
 */
export async function addToCalendar(b: Booking): Promise<void> {
  const s = b.show;
  try {
    await Calendar.createEventInCalendarAsync({
      title: b.vertical === "event" ? s.title : `${s.title} (${s.format})`,
      startDate: new Date(s.starts_at),
      endDate: new Date(s.ends_at),
      location: `${s.venue_name}, ${s.venue_address}`,
      notes: `${[s.hall_name, b.seats.map((x) => x.label).join(", ")].filter(Boolean).join(" · ")} · Booking ${b.code}`,
      alarms: [{ relativeOffset: -60 }],
    });
  } catch {
    Alert.alert("Couldn't open your calendar", "Add it manually: " + new Date(s.starts_at).toLocaleString("en-IN"));
  }
}
