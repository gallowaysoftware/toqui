import { BookingType } from "@gen/toqui/v1/booking_pb";
import type { Booking } from "@gen/toqui/v1/booking_pb";

type Leg = {
  from: string;
  to: string;
  departs: number | null;
  arrives: number | null;
  flight: string;
  dateOnly: boolean;
};
/** One booking's legs with its changes of planes folded away: where it leaves from and where it ends up. */
type Journey = {
  from: string;
  to: string;
  /** Null until placed: a journey with no time of its own takes its place from its neighbours. */
  departs: number | null;
  timed: boolean;
  /** The first leg's own departure and the last leg's arrival, on the airport's clock. */
  clock: number | null;
  dateOnly: boolean;
  arrives: number | null;
  flights: string[];
  via: string[];
};

const DAY_MS = 86_400_000;
// A change of planes is a wait of up to a day at the airport just landed at.
const CONNECTION_MAX_MS = DAY_MS;
// Capitalised three-letter words that turn up beside an airport's name and are not its code.
const NOT_CODES = new Set(["THE", "NEW", "USA", "VIA", "AND"]);

/**
 * The airport code in a booking's text: "Charlottetown YYG", "MEX Ciudad de
 * Mexico", "New York (JFK)". With several candidates the last wins, since the
 * code usually follows the name. Plain place names have none.
 */
export function airportCode(text: string): string | null {
  const inBrackets = /\(([A-Z]{3})\)/.exec(text)?.[1];
  if (inBrackets) return inBrackets;
  const candidates = (text.match(/\b[A-Z]{3}\b/g) ?? []).filter(
    (word) => !NOT_CODES.has(word),
  );
  return candidates[candidates.length - 1] ?? null;
}

// Leg times are clock times at the airport, sometimes with an offset attached
// that the server already disregards. Read the clock and nothing else.
function wallClock(text: string): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2}))?/.exec(
    text.trim(),
  );
  if (!m) return null;
  return Date.UTC(
    Number(m[1]),
    Number(m[2]) - 1,
    Number(m[3]),
    Number(m[4] ?? 0),
    Number(m[5] ?? 0),
  );
}

const isDateOnly = (text: string) => /^\d{4}-\d{2}-\d{2}$/.test(text.trim());

function legsOf(booking: Booking): Leg[] {
  const details =
    booking.bookingDetails.case === "flightDetails"
      ? booking.bookingDetails.value
      : null;
  const raw =
    details && details.legs.length > 0
      ? details.legs.map((leg) => ({
          from: leg.departureAirport,
          to: leg.arrivalAirport,
          departs: wallClock(leg.departureTime),
          arrives: wallClock(leg.arrivalTime),
          flight: leg.flightNumber || leg.airline || booking.provider,
          dateOnly: isDateOnly(leg.departureTime),
        }))
      : [
          {
            from: details?.departureAirport || booking.departureLocation,
            to: details?.arrivalAirport || booking.arrivalLocation,
            departs: null,
            arrives: null,
            flight:
              details?.flightNumber || details?.airline || booking.provider,
            dateOnly: false,
          },
        ];
  const legs: Leg[] = [];
  for (const leg of raw) {
    const from = airportCode(leg.from);
    const to = airportCode(leg.to);
    if (from && to) legs.push({ ...leg, from, to });
  }
  return legs;
}

function isConnection(leg: Leg, next: Leg | undefined): boolean {
  if (
    !next ||
    next.from !== leg.to ||
    leg.arrives === null ||
    next.departs === null
  )
    return false;
  // Straight back where it came from is a return, however short the stay.
  if (next.to === leg.from) return false;
  // Both clock times are local to the same airport, so their difference is the wait.
  const wait = next.departs - leg.arrives;
  return wait >= 0 && wait <= CONNECTION_MAX_MS;
}

// Legs stay in the order the booking lists them, and so do its journeys: the
// clock times are in different zones, so sorting one ticket by them can put an
// arrival before its departure.
function journeysOf(booking: Booking): Journey[] {
  if (booking.type !== BookingType.FLIGHT) return [];
  const legs = legsOf(booking);
  const bookingStart = booking.startTime
    ? Number(booking.startTime.seconds) * 1000
    : null;
  const journeys: Journey[] = [];
  let open: Journey | null = null;
  legs.forEach((leg, i) => {
    if (!open) {
      const departs =
        leg.departs ?? (journeys.length === 0 ? bookingStart : null);
      open = {
        from: leg.from,
        to: leg.to,
        departs,
        timed: departs !== null,
        clock: leg.departs,
        dateOnly: leg.dateOnly,
        arrives: null,
        flights: [],
        via: [],
      };
    } else {
      open.via.push(leg.from);
    }
    open.to = leg.to;
    open.arrives = leg.arrives;
    if (leg.flight && !open.flights.includes(leg.flight))
      open.flights.push(leg.flight);
    if (!isConnection(leg, legs[i + 1])) {
      journeys.push(open);
      open = null;
    }
  });

  let floor = journeys.find((j) => j.departs !== null)?.departs ?? null;
  for (const journey of journeys) {
    if (floor === null) break;
    journey.departs = Math.max(journey.departs ?? floor, floor);
    floor = journey.departs;
  }
  return journeys;
}

/**
 * The airports a trip's flights stop at, in order, with changes of planes left
 * out: YYG to MEX via Toronto, on to CUN, and home reads YYG, MEX, CUN, YYG.
 *
 * A route is one line, so when people on the trip fly separately it follows
 * whoever leaves first on each stretch. Of the flights that do not start where
 * the route is, three kinds are left out: one that arrives where the route
 * already is (another traveller joining); one that leaves alongside the flight
 * just taken (travellers parting); and, while the route is at its first stop
 * or where a flight of the first two kinds began, one from an earlier stop to
 * any stop or such a starting point (another traveller going home).
 *
 * Nothing tells a second traveller from one who covered a stretch overland, so
 * any of the three can also hide a lone traveller's flight from a place
 * reached by land, the flight home included.
 *
 * The reader's own flights make the route whenever they have any.
 *
 * Journeys on different bookings are ordered by local clock time, which can
 * misplace two that leave within hours of each other in different zones. A
 * booking with no times at all follows the journey listed before it.
 */
function walk(bookings: Booking[]): { stops: string[]; flown: Journey[] } {
  let previous = 0;
  const own = bookings.filter((b) => !b.addedByOther).flatMap(journeysOf);
  const all = own.length > 0 ? own : bookings.flatMap(journeysOf);
  const placed = all.map((journey) => {
    previous = journey.departs ?? previous;
    return { ...journey, departs: previous };
  });

  const seen = new Set<string>();
  const journeys = placed
    .filter((j) => {
      // Only a timed journey can be told from another on the same pair of airports.
      if (!j.timed) return true;
      const key = `${j.from}|${j.to}|${j.departs}`;
      if (seen.has(key)) return false;
      seen.add(key);
      return true;
    })
    .sort((a, b) => a.departs - b.departs);

  const stops: string[] = [];
  const flown: Journey[] = [];
  const otherHomes = new Set<string>();
  let taken: (typeof journeys)[number] | null = null;
  for (const journey of journeys) {
    const here = stops[stops.length - 1];
    if (taken !== null && journey.from !== here) {
      const known = (code: string) =>
        stops.includes(code) || otherHomes.has(code);
      const joins = journey.to === here;
      const alongside =
        journey.from === taken.from && journey.departs - taken.departs < DAY_MS;
      const atHome = here === stops[0] || otherHomes.has(here);
      const goesHome =
        atHome && stops.includes(journey.from) && known(journey.to);
      if (joins || alongside) otherHomes.add(journey.from);
      if (joins || alongside || goesHome) continue;
    }
    if (journey.from !== here) stops.push(journey.from);
    if (journey.to !== journey.from) stops.push(journey.to);
    flown.push(journey);
    taken = journey;
  }
  return { stops, flown };
}

export function routeStops(bookings: Booking[]): string[] {
  return walk(bookings).stops;
}

export type RouteStop = {
  code: string;
  /** Clock times at this airport as UTC milliseconds; null when the booking gave none. */
  arrives: number | null;
  departs: number | null;
  /** The booking gave the day it departs and no time, so `departs` is midnight. */
  departsDateOnly?: true;
  /** Nights between arriving and leaving, when both are known. */
  nights: number | null;
  /** The flight on to the next stop; null at the end of the route and before a stretch not flown. */
  onward: { flights: string[]; via: string[] } | null;
};

/** The stops of `routeStops`, with when the route reaches and leaves each and the flight between them. */
export function routeTimeline(bookings: Booking[]): RouteStop[] {
  const stops: RouteStop[] = [];
  for (const journey of walk(bookings).flown) {
    let here = stops[stops.length - 1];
    if (!here || here.code !== journey.from) {
      here = {
        code: journey.from,
        arrives: null,
        departs: null,
        nights: null,
        onward: null,
      };
      stops.push(here);
    }
    if (journey.to === journey.from) continue;
    here.departs = journey.clock;
    if (journey.dateOnly) here.departsDateOnly = true;
    here.onward = { flights: journey.flights, via: journey.via };
    stops.push({
      code: journey.to,
      arrives: journey.arrives,
      departs: null,
      nights: null,
      onward: null,
    });
  }
  for (const stop of stops) {
    if (stop.arrives === null || stop.departs === null) continue;
    const nights =
      Math.floor(stop.departs / DAY_MS) - Math.floor(stop.arrives / DAY_MS);
    stop.nights = nights >= 0 ? nights : null;
  }
  return stops;
}
