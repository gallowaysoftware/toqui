import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create } from "@bufbuild/protobuf";
import "@/lib/i18n";
import {
  BookingSchema,
  BookingType,
  FlightDetailsSchema,
} from "@gen/toqui/v1/booking_pb";

vi.mock("lucide-react-native", () => {
  const Icon = () => null;
  return Object.fromEntries(
    [
      "Car",
      "Hotel",
      "MoreHorizontal",
      "Plane",
      "Bus",
      "CarTaxiFront",
      "House",
      "Ship",
      "ChevronRight",
      "Ticket",
      "Train",
      "Utensils",
    ].map((name) => [name, Icon]),
  );
});

import { BookingList, bookingDay } from "@/components/trips/BookingList";

const at = (iso: string) =>
  ({ seconds: BigInt(Math.floor(Date.parse(iso) / 1000)), nanos: 0 }) as never;
const booking = (init: Parameters<typeof create<typeof BookingSchema>>[1]) =>
  create(BookingSchema, init);

const hotel = booking({
  id: "h",
  type: BookingType.HOTEL,
  title: "Hyatt Regency Mexico City",
  confirmationCode: " 40023B ",
  startTime: at("2027-03-20T21:00:00Z"),
  timezone: "America/Mexico_City",
});
const flight = booking({
  id: "f",
  type: BookingType.FLIGHT,
  provider: "Air Canada",
  startTime: at("2027-03-20T08:00:00Z"),
  timezone: "America/Halifax",
});
const someday = booking({ id: "s", type: 99 as BookingType });

const rows = () =>
  screen.getAllByTestId("booking-row").map((row) => row.textContent);

describe("BookingList", () => {
  it("goes by the clock of the place where the server gives it, with the time of day it has", () => {
    const local = (id: string, type: BookingType, localStart: string) =>
      booking({ id, type, title: id, localStart });
    render(
      createElement(BookingList, {
        bookings: [
          local("ferry", BookingType.FERRY, "2027-03-21T07:45"),
          local("cabin", BookingType.VACATION_RENTAL, "2027-03-20"),
        ],
      }),
    );
    expect(rows()).toEqual([
      "cabinVacation rental · Sat, Mar 20",
      "ferryFerry · Sun, Mar 21 · 07:45",
    ]);
    expect(screen.queryByRole("link")).toBeNull();
    // Read out as unavailable otherwise.
    expect(document.querySelector("[aria-disabled]")).toBeNull();
  });

  it("lists bookings in the order they happen, undated ones last, with kind, day and code", () => {
    render(createElement(BookingList, { bookings: [someday, hotel, flight] }));
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    expect(rows()).toEqual([
      "Air CanadaFlight · Sat, Mar 20",
      "Hyatt Regency Mexico CityHotel · Sat, Mar 2040023B",
      "Untitled bookingOther",
    ]);
  });

  it("puts a flight with a date and no time on its day", () => {
    const dateOnly = (id: string, departureTime: string) =>
      booking({
        id,
        type: BookingType.FLIGHT,
        title: id,
        bookingDetails: {
          case: "flightDetails",
          value: create(FlightDetailsSchema, { legs: [{ departureTime }] }),
        },
      });
    // Already the 20th in UTC.
    const eveBefore = booking({
      id: "d",
      type: BookingType.RESTAURANT,
      title: "Dinner",
      startTime: at("2027-03-20T01:00:00Z"),
      timezone: "America/Toronto",
    });
    render(
      createElement(BookingList, {
        bookings: [
          someday,
          dateOnly("Unread", "soon"),
          dateOnly("Home", "2027-03-27"),
          hotel,
          dateOnly("Out", "2027-03-20"),
          eveBefore,
        ],
      }),
    );
    expect(rows()).toEqual([
      "DinnerRestaurant · Fri, Mar 19",
      "OutFlight · Sat, Mar 20",
      "Hyatt Regency Mexico CityHotel · Sat, Mar 2040023B",
      "HomeFlight · Sat, Mar 27",
      "Untitled bookingOther",
      "UnreadFlight",
    ]);
  });

  it("puts a control on each row when given one, with the code once", () => {
    render(
      createElement(BookingList, {
        bookings: [hotel, flight],
        action: (b) =>
          createElement("button", { type: "button" }, `Delete ${b.id}`),
      }),
    );
    expect(rows()).toEqual([
      "Air CanadaFlight · Sat, Mar 20Delete f",
      "Hyatt Regency Mexico CityHotel · Sat, Mar 2040023BDelete h",
    ]);
  });

  it("puts the code under the title beside a control, and at the row's end without one", () => {
    const column = () =>
      screen.getByText("Hyatt Regency Mexico City").parentElement!;
    const { unmount } = render(
      createElement(BookingList, { bookings: [hotel] }),
    );
    expect(column()).not.toContainElement(screen.getByText("40023B"));
    unmount();

    render(
      createElement(BookingList, {
        bookings: [hotel],
        action: () => createElement("button", { type: "button" }, "x"),
      }),
    );
    expect(column()).toContainElement(screen.getByText("40023B"));
  });

  it("shows only the first few when given a limit", () => {
    render(
      createElement(BookingList, {
        bookings: [someday, hotel, flight],
        limit: 2,
      }),
    );
    expect(rows()).toHaveLength(2);
    expect(rows()[1]).toContain("Hyatt");
  });
});

describe("bookingDay", () => {
  it("is the day where the booking happens, not where the viewer is", () => {
    // 03:30 UTC on the 21st is still the evening of the 20th in Mexico City.
    const late = {
      startTime: at("2027-03-21T03:30:00Z"),
      timezone: "America/Mexico_City",
    };
    expect(bookingDay(late, "en")).toBe("Sat, Mar 20");
    expect(bookingDay({ ...late, timezone: "Asia/Tokyo" }, "en")).toBe(
      "Sun, Mar 21",
    );
  });

  it("falls back to the viewer's day for a zone the runtime does not know, and is nothing without a start", () => {
    // Either end of the viewer's day: one of them is another day in UTC unless the viewer is on UTC.
    for (const [hour, minute] of [
      [0, 30],
      [23, 30],
    ]) {
      const start = new Date(2027, 2, 20, hour, minute);
      expect(
        bookingDay(
          { startTime: at(start.toISOString()), timezone: "Not/AZone" },
          "en",
        ),
      ).toBe("Sat, Mar 20");
    }
    expect(bookingDay({ startTime: undefined, timezone: "" }, "en")).toBeNull();
  });
});
