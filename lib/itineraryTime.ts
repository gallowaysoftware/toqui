import type { ItineraryItem } from "@gen/toqui/v1/trip_pb";

const clock: Intl.DateTimeFormatOptions = { hour: "2-digit", minute: "2-digit" };

/**
 * An item's start time on the clock of the place it happens, so a 14:10
 * departure reads 14:10 wherever the viewer is. The zone is named only when
 * that clock differs from the viewer's own. Falls back to the viewer's zone
 * when the item carries none.
 */
export function formatItemStartTime(item: Pick<ItineraryItem, "startTime" | "timezone">): string | null {
  if (!item.startTime) return null;
  const start = new Date(Number(item.startTime.seconds) * 1000);
  const viewer = start.toLocaleTimeString([], clock);
  if (!item.timezone) return viewer;
  let place: string;
  try {
    place = start.toLocaleTimeString([], { ...clock, timeZone: item.timezone });
  } catch {
    // A runtime whose tz data lacks this zone throws RangeError.
    return viewer;
  }
  if (place === viewer) return place;
  try {
    return start.toLocaleTimeString([], { ...clock, timeZone: item.timezone, timeZoneName: "short" });
  } catch {
    return place;
  }
}
