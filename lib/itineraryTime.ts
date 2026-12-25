import type { ItineraryItem } from "@gen/toqui/v1/trip_pb";

const clock: Intl.DateTimeFormatOptions = { hour: "2-digit", minute: "2-digit" };

type ItemTimes = Pick<ItineraryItem, "startTime" | "timezone" | "localStartTime" | "localEndTime">;

const CLOCK_TIME = /^([01]\d|2[0-3]):[0-5]\d$/;

/** A planned item's own times, as a clock reads at the place; null when it has none. */
function plannedTimes(item: ItemTimes): { start: string; end?: string } | null {
  const { localStartTime: start, localEndTime: end } = item;
  if (!start || !CLOCK_TIME.test(start)) return null;
  return { start, end: end && CLOCK_TIME.test(end) ? end : undefined };
}

export function hasTime(item: ItemTimes): boolean {
  return !!item.startTime || plannedTimes(item) !== null;
}

/**
 * When an item is, in the reader's way of writing times. A planned item's
 * times are written as they are. A booked item's start is on the clock of the
 * place it happens, so a 14:10 departure reads 14:10 wherever the viewer is;
 * the zone is named only when that clock differs from the viewer's own, and
 * the viewer's zone stands in when the item carries none.
 */
export function formatItemTime(item: ItemTimes): string | null {
  const planned = plannedTimes(item);
  if (planned) {
    // Any date does; UTC on both sides keeps the clock as it was given.
    const write = (time: string) =>
      new Date(`2000-01-01T${time}:00Z`).toLocaleTimeString([], { ...clock, timeZone: "UTC" });
    return planned.end ? `${write(planned.start)} – ${write(planned.end)}` : write(planned.start);
  }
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

// Whether a locale has a short name for a zone depends on where the locale is
// from: en-US knows "CST" and calls Lisbon "GMT+0", en-GB the reverse. The
// device's own locale is left out: the app is in English, and French or Arabic
// would give "UTC−6" or "غرينتش-٦" beside English text.
const ZONE_NAME_LOCALES = ["en-US", "en-GB", "en-AU"];
const OFFSET_NAME = /^(GMT|UTC)([+-]|$)/;

function zoneAbbreviation(at: Date, timeZone: string): string | null {
  let fallback: string | null = null;
  for (const locale of ZONE_NAME_LOCALES) {
    const name = new Intl.DateTimeFormat(locale, { timeZone, timeZoneName: "short" })
      .formatToParts(at)
      .find((part) => part.type === "timeZoneName")?.value;
    if (name && !OFFSET_NAME.test(name)) return name;
    fallback ??= name ?? null;
  }
  return fallback;
}

/**
 * An item's time as a timetable shows it, 24-hour. A planned item has the
 * times it was given, and no zone: they are the place's by definition. A
 * booked one has its start on the clock of the place it happens, and that
 * place's zone abbreviation when the item names a zone; without one the time
 * is on the viewer's clock and no zone is claimed.
 */
export function itemClock(
  item: ItemTimes,
): { time: string; end?: string; zone: string | null } | null {
  const planned = plannedTimes(item);
  if (planned) return { time: planned.start, end: planned.end, zone: null };
  if (!item.startTime) return null;
  const start = new Date(Number(item.startTime.seconds) * 1000);
  if (item.timezone) {
    try {
      const parts = new Intl.DateTimeFormat("en-GB", {
        hour: "2-digit",
        minute: "2-digit",
        hourCycle: "h23",
        timeZone: item.timezone,
      }).formatToParts(start);
      const part = (type: string) => parts.find((p) => p.type === type)?.value ?? "";
      return { time: `${part("hour")}:${part("minute")}`, zone: zoneAbbreviation(start, item.timezone) };
    } catch {
      // A runtime whose tz data lacks this zone throws RangeError.
    }
  }
  const pad = (n: number) => String(n).padStart(2, "0");
  return { time: `${pad(start.getHours())}:${pad(start.getMinutes())}`, zone: null };
}
