import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ItinerarySchema,
  TripSchema,
  TripStatus,
  type Itinerary,
  type Trip,
} from "@gen/toqui/v1/trip_pb";
import type { ListedBooking } from "@/components/trips/BookingList";
import type { ChatMessage } from "@/lib/hooks/useChat";
import { savedBookings } from "./savedBookings";

export interface SavedTrip {
  trip: Trip;
  itinerary: Itinerary;
  bookings: ListedBooking[];
  messages: ChatMessage[];
}

type Row = Record<string, unknown>;

const isRow = (value: unknown): value is Row =>
  !!value && typeof value === "object" && !Array.isArray(value);
const rows = (value: unknown): Row[] =>
  Array.isArray(value) ? value.filter(isRow) : [];
const text = (value: unknown) => (typeof value === "string" ? value : "");
const count = (value: unknown) =>
  typeof value === "number" && Number.isFinite(value) ? value : 0;
const texts = (value: unknown) =>
  Array.isArray(value)
    ? value.filter((entry): entry is string => typeof entry === "string")
    : [];

// The names the server stores a trip's status under.
const STATUSES = new Map<string, TripStatus>([
  ["planning", TripStatus.PLANNING],
  ["active", TripStatus.ACTIVE],
  ["completed", TripStatus.COMPLETED],
]);

function instant(value: unknown) {
  const at = typeof value === "string" ? Date.parse(value) : Number.NaN;
  return Number.isNaN(at) ? undefined : timestampFromDate(new Date(at));
}

function cents(value: unknown) {
  return typeof value === "number" && Number.isSafeInteger(value)
    ? BigInt(value)
    : undefined;
}

function savedItem(item: Row) {
  const latitude = count(item.latitude);
  const longitude = count(item.longitude);
  return {
    id: text(item.id),
    orderInDay: count(item.order_in_day),
    type: text(item.type),
    title: text(item.title),
    description: text(item.description),
    // The server leaves both out for a place it has not found.
    location: latitude || longitude ? { latitude, longitude } : undefined,
    startTime: instant(item.start_time),
    endTime: instant(item.end_time),
    timezone: text(item.timezone),
    localStartTime: text(item.local_start_time) || undefined,
    localEndTime: text(item.local_end_time) || undefined,
    estimatedCostCents: cents(item.estimated_cost_cents),
    costCurrency: text(item.cost_currency),
    bookingId: text(item.booking_id),
  };
}

/**
 * A trip's saved offline copy in the shapes the screens use, or null when
 * there is none for this person.
 *
 * What is stored is the server's bundle as it arrived (snake_case, the plan as
 * a bare list of days, fields left out when empty) plus `savedBy`. It holds the
 * trip's bookings and one person's chat, so a copy saved under another sign-in reads as
 * no copy at all; every reader goes through here and none can skip that.
 * `backend/internal/handlers/testdata/bundle.json` is what the server writes:
 * its test and this file's both read it.
 */
export function readSavedTrip(
  stored: unknown,
  userId: string | null | undefined,
): SavedTrip | null {
  if (!userId || !isRow(stored) || stored.savedBy !== userId) return null;
  const trip = stored.trip;
  if (!isRow(trip) || typeof trip.id !== "string") return null;

  const country = text(trip.destination_country);
  const countries = texts(trip.destination_countries);
  return {
    trip: create(TripSchema, {
      id: trip.id,
      title: text(trip.title),
      description: text(trip.description),
      status: STATUSES.get(text(trip.status)) ?? TripStatus.UNSPECIFIED,
      startDate: text(trip.start_date),
      endDate: text(trip.end_date),
      themes: texts(trip.themes),
      destinationCountry: country,
      destinationCountries:
        countries.length > 0 ? countries : country ? [country] : [],
      budgetCents: cents(trip.budget_cents),
      currency: text(trip.currency),
    }),
    itinerary: create(ItinerarySchema, {
      tripId: trip.id,
      days: rows(stored.itinerary).map((day) => ({
        dayNumber: count(day.day_number),
        date: text(day.date),
        summary: text(day.summary),
        items: rows(day.items)
          .filter((item) => typeof item.id === "string")
          .map(savedItem),
      })),
    }),
    bookings: savedBookings(stored) ?? [],
    messages: rows(stored.chat_messages).flatMap((message) => {
      const { id, role, content } = message;
      if (typeof id !== "string" || typeof content !== "string") return [];
      return role === "user" || role === "assistant"
        ? [{ id, role, content }]
        : [];
    }),
  };
}
