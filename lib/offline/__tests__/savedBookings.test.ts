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
        addedByOther: false,
      },
    ]);
  });
});
