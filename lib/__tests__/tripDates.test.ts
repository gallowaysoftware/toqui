import { describe, it, expect } from "vitest";
import {
  companionTrip,
  formatTripDay,
  localToday,
  nextTrip,
  orderTrips,
  tripLengthDays,
  tripPhase,
} from "@/lib/tripDates";

const trip = (id: string, startDate: string, endDate = "") => ({
  id,
  startDate,
  endDate,
});
const ids = (list: { id: string }[]) => list.map((t) => t.id);

describe("localToday", () => {
  it("writes the date on the viewer's clock as a padded YYYY-MM-DD", () => {
    expect(localToday(new Date(2026, 11, 5, 23, 30))).toBe("2026-12-05");
  });
});

describe("tripLengthDays", () => {
  it("counts both ends", () => {
    expect(tripLengthDays(trip("a", "2027-03-20", "2027-03-28"))).toBe(9);
    expect(
      tripLengthDays(trip("a", "2027-03-20T00:00:00Z", "2027-03-20")),
    ).toBe(1);
  });

  it("is one day with no end date and unknown with no start", () => {
    expect(tripLengthDays(trip("a", "2027-03-20"))).toBe(1);
    expect(tripLengthDays(trip("a", ""))).toBeNull();
  });
});

describe("tripPhase", () => {
  const mexico = trip("m", "2027-03-20", "2027-03-28");

  it("counts the days until a trip starts", () => {
    expect(tripPhase(mexico, "2026-12-21")).toEqual({
      kind: "ahead",
      days: 89,
    });
    expect(tripPhase(mexico, "2027-03-19")).toEqual({ kind: "ahead", days: 1 });
  });

  it("names the day of a trip under way, first and last included", () => {
    expect(tripPhase(mexico, "2027-03-20")).toEqual({
      kind: "underway",
      day: 1,
      total: 9,
    });
    expect(tripPhase(mexico, "2027-03-28")).toEqual({
      kind: "underway",
      day: 9,
      total: 9,
    });
  });

  it("is past the day after the last, and undated with no start", () => {
    expect(tripPhase(mexico, "2027-03-29")).toEqual({ kind: "past" });
    expect(tripPhase(trip("x", ""), "2027-03-29")).toEqual({ kind: "undated" });
  });
});

describe("orderTrips", () => {
  it("puts trips still ahead first, soonest first, then undated, then past ones latest first", () => {
    const ordered = orderTrips(
      [
        trip("past-old", "2024-05-01", "2024-05-08"),
        trip("someday", ""),
        trip("later", "2027-05-10", "2027-05-12"),
        trip("past-recent", "2026-08-01", "2026-08-10"),
        trip("next", "2027-03-20", "2027-03-28"),
      ],
      "2026-12-21",
    );
    expect(ids(ordered)).toEqual([
      "next",
      "later",
      "someday",
      "past-recent",
      "past-old",
    ]);
  });

  it("counts a trip as ahead until its last day is over", () => {
    const list = [
      trip("under-way", "2026-12-15", "2026-12-21"),
      trip("next", "2027-03-20", "2027-03-28"),
    ];
    expect(ids(orderTrips(list, "2026-12-21"))).toEqual(["under-way", "next"]);
    expect(ids(orderTrips(list, "2026-12-22"))).toEqual(["next", "under-way"]);
  });

  it("goes by the start date when a trip has no end date", () => {
    const list = [trip("gone", "2026-01-05"), trip("coming", "2027-01-05")];
    expect(ids(orderTrips(list, "2026-12-21"))).toEqual(["coming", "gone"]);
  });
});

describe("nextTrip", () => {
  it("is the trip under way, else the next to start", () => {
    const list = [
      trip("later", "2027-05-10", "2027-05-12"),
      trip("now", "2026-12-20", "2026-12-23"),
    ];
    expect(nextTrip(list, "2026-12-21")?.id).toBe("now");
    expect(nextTrip(list, "2026-12-24")?.id).toBe("later");
  });

  it("is nothing when every trip is over or undated", () => {
    expect(
      nextTrip(
        [trip("gone", "2024-01-01", "2024-01-05"), trip("someday", "")],
        "2026-12-21",
      ),
    ).toBeNull();
    expect(nextTrip([], "2026-12-21")).toBeNull();
  });
});

describe("formatTripDay", () => {
  it("writes the calendar date as given, in the language asked for", () => {
    expect(formatTripDay("2027-03-20", "en-GB")).toBe("20 Mar");
    expect(formatTripDay("2027-03-20", "en-GB", { weekday: true })).toBe(
      "Sat 20 Mar",
    );
    expect(formatTripDay("2027-03-28T00:00:00Z", "en-GB", { year: true })).toBe(
      "28 Mar 2027",
    );
  });

  it("is empty for a missing date", () => {
    expect(formatTripDay("", "en-GB")).toBe("");
  });
});

describe("companionTrip", () => {
  const list = [
    trip("year", "2026-01-01", "2026-12-31"),
    trip("kyoto", "2026-12-25", "2026-12-31"),
    trip("next", "2027-03-20", "2027-03-28"),
  ];

  it("is the one under way that started last", () => {
    expect(companionTrip(list, "2026-12-27")?.id).toBe("kyoto");
  });

  it("is none where no trip is under way", () => {
    expect(companionTrip(list, "2027-01-02")).toBeUndefined();
  });
});
