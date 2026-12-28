import type { TFunction } from "i18next";
import {
  BookingType,
  type Booking,
  type FlightLeg,
} from "@gen/toqui/v1/booking_pb";
import { formatPrice } from "@/lib/money";
import { formatTripDay } from "@/lib/tripDates";

/** A booking as the server lists it, or as much of one as a saved offline copy has. */
export type ShownBooking = Pick<
  Booking,
  | "id"
  | "type"
  | "title"
  | "provider"
  | "confirmationCode"
  | "startTime"
  | "timezone"
> &
  Partial<Omit<Booking, "$typeName" | "$unknown">>;

export type Fact = { key: string; label: string; value: string };

const LOCAL = /^(\d{4}-\d{2}-\d{2})(?:T(\d{2}:\d{2}))?$/;

/** The date and the time of day of a local time as the server writes it. */
export function splitLocal(local: string | undefined): {
  date: string;
  time: string;
} {
  const [, date = "", time = ""] = LOCAL.exec(local ?? "") ?? [];
  return { date, time };
}

/** "Sat, Mar 20, 2027 · 14:10", in whatever form a leg or a booking gives its time. */
export function formatLocal(
  local: string | undefined,
  locale: string | undefined,
): string {
  const { date, time } = splitLocal(
    (local ?? "").trim().replace(" ", "T").slice(0, 16),
  );
  if (!date) return "";
  return [formatTripDay(date, locale, { weekday: true, year: true }), time]
    .filter(Boolean)
    .join(" · ");
}

/** What the start and the end of this kind of booking are called. */
export function timeLabels(type: BookingType): { start: string; end: string } {
  switch (type) {
    case BookingType.HOTEL:
    case BookingType.VACATION_RENTAL:
      return { start: "bookings.checkIn", end: "bookings.checkOut" };
    case BookingType.CAR_RENTAL:
      return { start: "bookings.pickUp", end: "bookings.dropOff" };
    case BookingType.FLIGHT:
    case BookingType.TRAIN:
    case BookingType.BUS:
    case BookingType.FERRY:
    case BookingType.CRUISE:
      return { start: "bookings.departs", end: "bookings.arrives" };
    case BookingType.TRANSFER:
      return { start: "bookings.pickUp", end: "bookings.ends" };
    default:
      return { start: "bookings.starts", end: "bookings.ends" };
  }
}

export function flightLegs(booking: ShownBooking): FlightLeg[] {
  const details = booking.bookingDetails;
  return details?.case === "flightDetails" ? details.value.legs : [];
}

type Row = readonly [key: string, value: string | number | undefined];

const asFacts = (rows: Row[], t: TFunction): Fact[] =>
  rows.flatMap(([key, value]) => {
    const text = value ? String(value).trim() : "";
    return text ? [{ key, label: t(`bookings.fact.${key}`), value: text }] : [];
  });

/** What is known of one flight of several: the booking's own seat, class and terminals are the first one's. */
export function legFacts(
  booking: ShownBooking,
  index: number,
  t: TFunction,
): Fact[] {
  const details = booking.bookingDetails;
  if (details?.case !== "flightDetails" || details.value.legs.length < 2) {
    return [];
  }
  const d = details.value;
  const cabin = d.legs[index]?.cabin;
  return asFacts(
    index === 0
      ? [
          ["departureTerminal", d.departureTerminal],
          ["arrivalTerminal", d.arrivalTerminal],
          ["seat", d.seat],
          ["class", cabin || d.cabinClass],
        ]
      : [["class", cabin]],
    t,
  );
}

function detailRows(booking: ShownBooking): Row[] {
  const details = booking.bookingDetails;
  switch (details?.case) {
    case "flightDetails": {
      const d = details.value;
      const several = d.legs.length > 1;
      return [
        [
          "flight",
          d.legs.length > 0
            ? ""
            : [d.airline, d.flightNumber].filter(Boolean).join(" "),
        ],
        ["from", d.legs.length > 0 ? "" : d.departureAirport],
        ["to", d.legs.length > 0 ? "" : d.arrivalAirport],
        ["departureTerminal", several ? "" : d.departureTerminal],
        ["arrivalTerminal", several ? "" : d.arrivalTerminal],
        ["seat", several ? "" : d.seat],
        ["class", several ? "" : d.cabinClass],
        ["passengers", d.passengers.join(", ")],
      ];
    }
    case "hotelDetails":
      return [
        ["room", details.value.roomType],
        ["guests", details.value.numGuests],
      ];
    case "carRentalDetails": {
      const d = details.value;
      return [
        ["pickUpAt", d.pickupLocation],
        ["dropOffAt", d.dropoffLocation],
        ["car", d.carType],
        ["driver", d.driverName],
      ];
    }
    case "trainDetails": {
      const d = details.value;
      return [
        ["train", d.trainNumber],
        ["from", d.departureStation],
        ["to", d.arrivalStation],
        ["coach", d.carNumber],
        ["seat", d.seat],
        ["class", d.class],
      ];
    }
    case "tourDetails": {
      const d = details.value;
      return [
        ["meetingPoint", d.meetingPoint],
        ["duration", d.duration],
        ["guide", d.guideName],
        ["guests", d.numParticipants],
        [
          "stops",
          d.stops
            .map((stop) => stop.name)
            .filter(Boolean)
            .join(", "),
        ],
      ];
    }
    case "activityDetails": {
      const d = details.value;
      return [
        ["where", d.location],
        ["duration", d.duration],
        ["guide", d.guideName],
        ["guests", d.numGuests],
        ["notes", d.notes],
      ];
    }
    case "restaurantDetails":
      return [
        ["party", details.value.partySize],
        ["cuisine", details.value.cuisine],
        ["notes", details.value.notes],
      ];
    case "ferryDetails": {
      const d = details.value;
      return [
        ["vessel", d.vesselName],
        ["from", d.departurePort],
        ["to", d.arrivalPort],
        ["cabin", d.cabinType],
        ["deck", d.deck],
        ["passengers", d.numPassengers],
      ];
    }
    case "busDetails": {
      const d = details.value;
      return [
        ["route", d.routeNumber],
        ["from", d.departureStation],
        ["to", d.arrivalStation],
        ["platform", d.platform],
        ["seat", d.seat],
        ["class", d.class],
      ];
    }
    case "cruiseDetails": {
      const d = details.value;
      return [
        ["vessel", d.shipName],
        ["from", d.departurePort],
        ["to", d.arrivalPort],
        ["cabin", [d.cabinNumber, d.cabinType].filter(Boolean).join(" · ")],
        ["deck", d.deck],
        ["passengers", d.numPassengers],
        ["stops", d.portsOfCall.join(", ")],
      ];
    }
    case "transferDetails": {
      const d = details.value;
      return [
        ["pickUpAt", d.pickupLocation],
        ["dropOffAt", d.dropoffLocation],
        ["vehicle", d.vehicleType],
        ["driver", d.driverName],
        ["flight", d.flightNumber],
        ["passengers", d.numPassengers],
      ];
    }
    default:
      return [];
  }
}

/** What there is to say of a booking besides its times, code, address and phone, in reading order. */
export function bookingFacts(
  booking: ShownBooking,
  t: TFunction,
  locale: string | undefined,
): Fact[] {
  const rows = detailRows(booking);
  const has = (...keys: string[]) =>
    rows.some(([key, value]) => keys.includes(key) && !!value);
  const heading = (booking.title || booking.provider).toLowerCase();
  const provider = booking.provider.trim();
  return asFacts(
    [
      ["provider", heading === provider.toLowerCase() ? "" : provider],
      [
        "from",
        has("from", "pickUpAt") || flightLegs(booking).length > 0
          ? ""
          : booking.departureLocation,
      ],
      [
        "to",
        has("to", "dropOffAt") || flightLegs(booking).length > 0
          ? ""
          : booking.arrivalLocation,
      ],
      ...rows,
      ["guests", has("guests", "party", "passengers") ? "" : booking.numGuests],
      [
        "price",
        booking.priceCents
          ? formatPrice(booking.priceCents, booking.currency ?? "", locale)
          : "",
      ],
    ],
    t,
  );
}

export function phoneOf(booking: ShownBooking): string {
  const details = booking.bookingDetails;
  return details?.case === "hotelDetails" ? details.value.phone.trim() : "";
}

export function addressOf(booking: ShownBooking): string {
  const details = booking.bookingDetails;
  return (
    booking.address ||
    (details?.case === "hotelDetails" ? details.value.address : "")
  ).trim();
}
