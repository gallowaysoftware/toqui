import type { Itinerary, ItineraryItem } from "@gen/toqui/v1/trip_pb";
import { itemClock } from "@/lib/itineraryTime";
import { tripLengthDays } from "@/lib/tripDates";

export type TripDay = {
  dayNumber: number;
  /** ISO date; null when the trip has no usable start date and the plan gave none, or the day falls past year 9999. */
  date: string | null;
  /** What the plan calls the day; null when it has only the server's "Day N". */
  summary: string | null;
  travel: boolean;
  items: ItineraryItem[];
};

export type DayBlock =
  | { kind: "day"; day: TripDay }
  /** A run of days with nothing planned, shown as one slot. */
  | { kind: "open"; days: TripDay[] };

const DAY_MS = 86_400_000;
// A trip is days or weeks; a bad date pair must not ask the page for thousands of rows.
// Days the plan puts something on are listed however far out they are.
const MAX_DAYS = 120;
const ISO_DATE = /^\d{4}-\d{2}-\d{2}$/;
const SERVER_DEFAULT_SUMMARY = /^Day \d+$/;
const TRAVEL_TYPES = ["flight", "transport", "train", "ferry"];

// Null past year 9999: a stored day number can be anything up to 2^31, and a date that far out cannot be written.
function addDays(iso: string, days: number): string | null {
  const at = new Date(Date.parse(`${iso}T00:00:00Z`) + days * DAY_MS);
  return at.getUTCFullYear() <= 9999 ? at.toISOString().slice(0, 10) : null;
}

/**
 * A day's items as they are stored, with the timed ones put in the order of
 * the clock among the places they hold, so an untimed item stays where the
 * plan has it. Booked items go by their instants, since two can be on clocks
 * of different places.
 */
function inOrder(items: ItineraryItem[]): ItineraryItem[] {
  const stored = [...items].sort((a, b) => a.orderInDay - b.orderInDay);
  const clocks = new Map(stored.map((item) => [item, itemClock(item)?.time]));
  const timed = stored.filter((item) => clocks.get(item));
  const ordered = timed
    .filter((item) => !item.localStartTime)
    .sort((a, b) => Number(a.startTime!.seconds) - Number(b.startTime!.seconds));
  for (const item of timed.filter((item) => item.localStartTime)) {
    const start = clocks.get(item)!;
    const later = ordered.findIndex((other) => clocks.get(other)! > start);
    ordered.splice(later < 0 ? ordered.length : later, 0, item);
  }
  return stored.map((item) => (clocks.get(item) ? ordered.shift()! : item));
}

/**
 * Every day of the trip, planned or not, in order. The plan numbers its days
 * from 1; day 0, and any number below it, holds what has no day yet and comes
 * back as `unscheduled`.
 */
export function tripDays(
  trip: { startDate: string; endDate: string },
  itinerary: Itinerary | undefined,
): { days: TripDay[]; unscheduled: ItineraryItem[] } {
  const planned = new Map(
    (itinerary?.days ?? []).map((day) => [day.dayNumber, day]),
  );
  const lastPlanned = Math.max(0, ...planned.keys());
  const count = Math.min(
    Math.max(tripLengthDays(trip) ?? 0, lastPlanned),
    MAX_DAYS,
  );
  const beyond = [...planned.keys()]
    .filter((n) => n > count)
    .sort((a, b) => a - b);
  const dayNumbers = [
    ...Array.from({ length: count }, (_, i) => i + 1),
    ...beyond,
  ];
  const start = ISO_DATE.test(trip.startDate) ? trip.startDate : null;

  const days: TripDay[] = [];
  for (const dayNumber of dayNumbers) {
    const day = planned.get(dayNumber);
    const items = inOrder(day?.items ?? []);
    const summary =
      day?.summary && !SERVER_DEFAULT_SUMMARY.test(day.summary)
        ? day.summary
        : null;
    days.push({
      dayNumber,
      date: start
        ? addDays(start, dayNumber - 1)
        : day && ISO_DATE.test(day.date)
          ? day.date
          : null,
      summary,
      travel: items.some((item) =>
        TRAVEL_TYPES.some((type) => item.type.toLowerCase().includes(type)),
      ),
      items,
    });
  }
  const unscheduled = (itinerary?.days ?? [])
    .filter((day) => day.dayNumber < 1)
    .flatMap((day) => day.items);
  return { days, unscheduled };
}

/** The days as the timeline shows them: consecutive empty days become one open slot. */
export function dayBlocks(days: TripDay[]): DayBlock[] {
  const blocks: DayBlock[] = [];
  for (const day of days) {
    const last = blocks[blocks.length - 1];
    if (day.items.length > 0) blocks.push({ kind: "day", day });
    else if (last?.kind === "open") last.days.push(day);
    else blocks.push({ kind: "open", days: [day] });
  }
  return blocks;
}
