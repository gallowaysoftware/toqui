import { authFetch } from "@/lib/authFetch";
import { getConfig } from "@/lib/config";
import { saveTextFile } from "@/lib/export/saveTextFile";
import type { Trip, Itinerary } from "@gen/toqui/v1/trip_pb";

export type CalendarExport = "saved" | "empty";

/**
 * Whether the server's export can have anything in it: it dates an item by its
 * own start time, or by its day on a trip that has a start date.
 */
export function hasCalendarDays(trip: Trip, itinerary: Itinerary): boolean {
  return itinerary.days.some((day) =>
    day.items.some(
      (item) => !!item.startTime || (!!trip.startDate && day.dayNumber >= 1),
    ),
  );
}

export function calendarFilename(title: string): string {
  return `${title.replace(/[^a-zA-Z0-9]/g, "_")}_itinerary.ics`;
}

export async function downloadTripCalendar(
  trip: Pick<Trip, "id" | "title">,
  accessToken: string | null,
  refreshTokens: () => Promise<string | null>,
): Promise<CalendarExport> {
  const url = `${getConfig().apiUrl}/api/trips/${encodeURIComponent(trip.id)}/export/ical`;
  let res = await authFetch(url, accessToken);
  if (res.status === 401) {
    const fresh = await refreshTokens();
    if (fresh) res = await authFetch(url, fresh);
  }
  if (!res.ok) {
    throw new Error(`calendar export failed: ${res.status}`);
  }
  const ics = await res.text();
  // iOS answers null, not a string, for a body it cannot read as UTF-8.
  if (typeof ics !== "string") {
    throw new Error("calendar export failed: unreadable");
  }
  // A calendar with no events imports as nothing, which looks like a broken file.
  if (!/^BEGIN:VEVENT$/m.test(ics)) return "empty";
  await saveTextFile(
    calendarFilename(trip.title),
    "text/calendar",
    ics,
    "com.apple.ical.ics",
  );
  return "saved";
}
