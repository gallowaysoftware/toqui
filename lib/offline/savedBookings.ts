import type { ListedBooking } from "@/components/trips/BookingList";
import { BookingType } from "@gen/toqui/v1/booking_pb";

// The names the server stores a booking's kind under.
const KINDS = new Map<string, BookingType>([
  ["flight", BookingType.FLIGHT],
  ["hotel", BookingType.HOTEL],
  ["car_rental", BookingType.CAR_RENTAL],
  ["train", BookingType.TRAIN],
  ["activity", BookingType.ACTIVITY],
  ["restaurant", BookingType.RESTAURANT],
  ["tour", BookingType.TOUR],
  ["other", BookingType.OTHER],
  ["ferry", BookingType.FERRY],
  ["bus", BookingType.BUS],
  ["cruise", BookingType.CRUISE],
  ["transfer", BookingType.TRANSFER],
  ["vacation_rental", BookingType.VACATION_RENTAL],
]);

const text = (value: unknown) => (typeof value === "string" ? value : "");

/**
 * The bookings in a trip's saved offline copy, or null when there is no copy.
 *
 * The copy is the server's bundle as it arrived (snake_case, the kind as a
 * word, fields left out when empty, no `bookings` at all for a trip without
 * any), so nothing here is trusted to be present. A booking in the bundle has
 * no time zone: rows carry no start rather than a day that may be the wrong
 * one. It holds confirmation codes: `readSavedTrip` checks whose copy it is
 * before calling this.
 */
export function savedBookings(bundle: unknown): ListedBooking[] | null {
  if (!bundle || typeof bundle !== "object") return null;
  const rows = (bundle as { bookings?: unknown }).bookings;
  if (!Array.isArray(rows)) return [];
  return rows
    .filter(
      (row): row is Record<string, unknown> => !!row && typeof row === "object",
    )
    .filter((row) => typeof row.id === "string")
    .map((row) => ({
      id: row.id as string,
      type: KINDS.get(text(row.type)) ?? BookingType.OTHER,
      title: text(row.title),
      provider: text(row.provider),
      confirmationCode: text(row.confirmation_code),
      startTime: undefined,
      timezone: "",
      addedByOther: row.added_by_other === true,
    }));
}
