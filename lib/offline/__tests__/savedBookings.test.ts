import { describe, it, expect } from "vitest";
import { BookingType } from "@gen/toqui/v1/booking_pb";
import { savedBookings } from "../savedBookings";

describe("savedBookings", () => {
  it("is null when nothing is saved", () => {
    expect(savedBookings(null)).toBeNull();
    expect(savedBookings(undefined)).toBeNull();
  });

  it("is empty for a saved trip with no bookings, which the server sends without the field", () => {
    expect(savedBookings({ bundle_version: "v1", trip: { id: "t" } })).toEqual(
      [],
    );
  });

  // The fields and names of bundleBooking in backend/internal/handlers/bundle.go.
  it("reads the bundle as the server writes it", () => {
    const bundle = {
      bookings: [
        {
          id: "b-1",
          type: "hotel",
          title: "Hyatt Regency",
          provider: "Hyatt",
          confirmation_code: "40023B",
          start_time: "2027-03-20T21:00:00Z",
        },
        {
          id: "b-2",
          type: "car_rental",
          title: "Hertz",
          added_by_other: true,
        },
        { id: "b-3", type: "constructor", title: "Odd" },
      ],
    };
    expect(savedBookings(bundle)).toEqual([
      {
        id: "b-1",
        type: BookingType.HOTEL,
        title: "Hyatt Regency",
        provider: "Hyatt",
        confirmationCode: "40023B",
        startTime: undefined,
        timezone: "",
        localStart: "",
        localEnd: "",
        address: "",
        bookingDetails: { case: undefined },
        addedByOther: false,
      },
      {
        id: "b-2",
        type: BookingType.CAR_RENTAL,
        title: "Hertz",
        provider: "",
        confirmationCode: "",
        startTime: undefined,
        timezone: "",
        localStart: "",
        localEnd: "",
        address: "",
        bookingDetails: { case: undefined },
        addedByOther: true,
      },
      {
        id: "b-3",
        type: BookingType.OTHER,
        title: "Odd",
        provider: "",
        confirmationCode: "",
        startTime: undefined,
        timezone: "",
        localStart: "",
        localEnd: "",
        address: "",
        bookingDetails: { case: undefined },
        addedByOther: false,
      },
    ]);
  });

  it("skips what is not a booking", () => {
    expect(
      savedBookings({
        bookings: [null, "x", { title: "no id" }, { id: "ok" }],
      }),
    ).toEqual([
      {
        id: "ok",
        type: BookingType.OTHER,
        title: "",
        provider: "",
        confirmationCode: "",
        startTime: undefined,
        timezone: "",
        localStart: "",
        localEnd: "",
        address: "",
        bookingDetails: { case: undefined },
        addedByOther: false,
      },
    ]);
  });

  it("keeps what of the details it can read, and passes over what it cannot", () => {
    const [flight, broken] = savedBookings({
      bookings: [
        {
          id: "f",
          type: "flight",
          local_start: "2026-06-03T17:30",
          details_json: JSON.stringify({
            seat: "12A",
            passengers: [{ name: "Eleni" }],
            legs: [{ flight_number: "A3 354", departure_airport: "ATH" }],
            made_up: 1,
          }),
        },
        { id: "x", type: "train", details_json: "{" },
      ],
    })!;
    expect(flight).toMatchObject({
      localStart: "2026-06-03T17:30",
      bookingDetails: {
        case: "flightDetails",
        value: { seat: "12A", passengers: [], legs: [{ flightNumber: "A3 354", departureAirport: "ATH" }] },
      },
    });
    expect(broken!.bookingDetails).toEqual({ case: undefined });
  });
});
