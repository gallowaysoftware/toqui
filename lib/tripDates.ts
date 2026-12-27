type Dated = { startDate: string; endDate: string };

const DAY_MS = 86_400_000;

// Trip dates are calendar days with no zone, so they are compared as UTC midnights.
function dayOf(iso: string): number | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  return match
    ? Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
    : null;
}

/** Today's calendar date where the viewer is, as YYYY-MM-DD. */
export function localToday(now: Date = new Date()): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

/** Days in the trip counting both ends, or null when it has no start date. */
export function tripLengthDays(trip: Dated): number | null {
  const start = dayOf(trip.startDate);
  if (start === null) return null;
  const end = dayOf(trip.endDate) ?? start;
  return Math.max(1, Math.round((end - start) / DAY_MS) + 1);
}

export type TripPhase =
  | { kind: "undated" }
  | { kind: "ahead"; days: number }
  | { kind: "underway"; day: number; total: number }
  | { kind: "past" };

export function tripPhase(trip: Dated, today: string): TripPhase {
  const start = dayOf(trip.startDate);
  const now = dayOf(today);
  if (start === null || now === null) return { kind: "undated" };
  const end = dayOf(trip.endDate) ?? start;
  if (now < start)
    return { kind: "ahead", days: Math.round((start - now) / DAY_MS) };
  if (now > end) return { kind: "past" };
  return {
    kind: "underway",
    day: Math.round((now - start) / DAY_MS) + 1,
    total: Math.round((end - start) / DAY_MS) + 1,
  };
}

/** Trips still ahead or under way, soonest first; then undated ones; then past ones, latest first. */
export function orderTrips<T extends Dated>(trips: T[], today: string): T[] {
  const rank = (trip: T) => {
    const kind = tripPhase(trip, today).kind;
    return kind === "undated" ? 1 : kind === "past" ? 2 : 0;
  };
  return [...trips].sort((a, b) => {
    const byRank = rank(a) - rank(b);
    if (byRank !== 0) return byRank;
    const byDate = a.startDate.localeCompare(b.startDate);
    return rank(a) === 2 ? -byDate : byDate;
  });
}

/** The trip to put first: the one under way, else the next to start. */
export function nextTrip<T extends Dated>(trips: T[], today: string): T | null {
  const first = orderTrips(trips, today)[0];
  if (!first) return null;
  const kind = tripPhase(first, today).kind;
  return kind === "ahead" || kind === "underway" ? first : null;
}

/** A trip date for display, e.g. "Sat 20 Mar" or "28 Mar 2027", in the given language. */
export function formatTripDay(
  iso: string,
  locale: string | undefined,
  parts: { weekday?: boolean; year?: boolean } = {},
): string {
  const day = dayOf(iso);
  if (day === null) return "";
  return new Date(day).toLocaleDateString(locale, {
    weekday: parts.weekday ? "short" : undefined,
    day: "numeric",
    month: "short",
    year: parts.year ? "numeric" : undefined,
    timeZone: "UTC",
  });
}

/** The trip under way, of several the one that started last. */
export function companionTrip<T extends Dated>(
  trips: T[],
  today: string,
): T | undefined {
  return trips
    .filter((trip) => tripPhase(trip, today).kind === "underway")
    .sort((a, b) => b.startDate.localeCompare(a.startDate))[0];
}
