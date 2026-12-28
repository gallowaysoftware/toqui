import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import type { ListedBooking } from "@/components/trips/BookingList";
import {
  ActivityDetailsSchema,
  BookingType,
  BusDetailsSchema,
  CarRentalDetailsSchema,
  CruiseDetailsSchema,
  FerryDetailsSchema,
  FlightDetailsSchema,
  HotelDetailsSchema,
  RestaurantDetailsSchema,
  TourDetailsSchema,
  TrainDetailsSchema,
  TransferDetailsSchema,
  type Booking,
} from "@gen/toqui/v1/booking_pb";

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

const read = { ignoreUnknownFields: true };
const DETAILS: Record<string, (json: JsonValue) => Booking["bookingDetails"]> =
  {
    flight: (json) => ({
      case: "flightDetails",
      value: fromJson(FlightDetailsSchema, json, read),
    }),
    hotel: (json) => ({
      case: "hotelDetails",
      value: fromJson(HotelDetailsSchema, json, read),
    }),
    vacation_rental: (json) => ({
      case: "hotelDetails",
      value: fromJson(HotelDetailsSchema, json, read),
    }),
    car_rental: (json) => ({
      case: "carRentalDetails",
      value: fromJson(CarRentalDetailsSchema, json, read),
    }),
    train: (json) => ({
      case: "trainDetails",
      value: fromJson(TrainDetailsSchema, json, read),
    }),
    tour: (json) => ({
      case: "tourDetails",
      value: fromJson(TourDetailsSchema, json, read),
    }),
    activity: (json) => ({
      case: "activityDetails",
      value: fromJson(ActivityDetailsSchema, json, read),
    }),
    restaurant: (json) => ({
      case: "restaurantDetails",
      value: fromJson(RestaurantDetailsSchema, json, read),
    }),
    ferry: (json) => ({
      case: "ferryDetails",
      value: fromJson(FerryDetailsSchema, json, read),
    }),
    bus: (json) => ({
      case: "busDetails",
      value: fromJson(BusDetailsSchema, json, read),
    }),
    cruise: (json) => ({
      case: "cruiseDetails",
      value: fromJson(CruiseDetailsSchema, json, read),
    }),
    transfer: (json) => ({
      case: "transferDetails",
      value: fromJson(TransferDetailsSchema, json, read),
    }),
  };

/** What the parser wrote of a booking, field by field: one it gave in another shape is left out, not all of them. */
function savedDetails(kind: string, json: string): Booking["bookingDetails"] {
  const none = { case: undefined };
  const of = DETAILS[kind];
  let fields: unknown;
  try {
    fields = JSON.parse(json);
  } catch {
    return none;
  }
  if (!of || !fields || typeof fields !== "object" || Array.isArray(fields))
    return none;
  const readable = Object.entries(fields).filter(([key, value]) => {
    try {
      of({ [key]: value as JsonValue });
      return true;
    } catch {
      return false;
    }
  });
  return of(Object.fromEntries(readable) as JsonValue);
}

const text = (value: unknown) => (typeof value === "string" ? value : "");

/**
 * The bookings in a trip's saved offline copy, or null when there is no copy.
 *
 * The copy is the server's bundle as it arrived (snake_case, the kind as a
 * word, fields left out when empty, no `bookings` at all for a trip without
 * any), so nothing here is trusted to be present. Its times are those of the
 * place (`local_start`); a copy saved before the bundle had them has an instant
 * with no zone, and then rows carry no start rather than a day that may be the
 * wrong one. It holds confirmation codes: `readSavedTrip` checks whose copy it
 * is before calling this.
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
      localStart: text(row.local_start),
      localEnd: text(row.local_end),
      address: text(row.address),
      bookingDetails: savedDetails(text(row.type), text(row.details_json)),
      addedByOther: row.added_by_other === true,
    }));
}
