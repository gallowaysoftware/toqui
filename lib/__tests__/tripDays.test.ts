import { readFileSync } from "node:fs";
import { describe, it, expect } from "vitest";
import { create } from "@bufbuild/protobuf";
import {
  ItineraryDaySchema,
  ItineraryItemSchema,
  ItinerarySchema,
} from "@gen/toqui/v1/trip_pb";
import { dayBlocks, tripDays } from "@/lib/tripDays";

function item(id: string, type: string, startsAt?: string, orderInDay = 0) {
  return create(ItineraryItemSchema, {
    id,
    type,
    title: id,
    orderInDay,
    startTime: startsAt
      ? { seconds: BigInt(Date.parse(startsAt) / 1000), nanos: 0 }
      : undefined,
  });
}

function plan(
  days: {
    dayNumber: number;
    summary?: string;
    date?: string;
    items: ReturnType<typeof item>[];
  }[],
) {
  return create(ItinerarySchema, {
    days: days.map((day) =>
      create(ItineraryDaySchema, {
        dayNumber: day.dayNumber,
        summary: day.summary ?? `Day ${day.dayNumber}`,
        date: day.date ?? "",
        items: day.items,
      }),
    ),
  });
}

const mexico = { startDate: "2027-03-20", endDate: "2027-03-28" };

describe("tripDays", () => {
  it("lists every day of the trip, dated from its start, planned or not", () => {
    const { days } = tripDays(
      mexico,
      plan([{ dayNumber: 3, items: [item("tour", "activity")] }]),
    );
    expect(days).toHaveLength(9);
    expect(days.map((d) => d.date)).toEqual([
      "2027-03-20",
      "2027-03-21",
      "2027-03-22",
      "2027-03-23",
      "2027-03-24",
      "2027-03-25",
      "2027-03-26",
      "2027-03-27",
      "2027-03-28",
    ]);
    expect(days[2].items.map((i) => i.id)).toEqual(["tour"]);
    expect(days[0].items).toEqual([]);
  });

  it("crosses a month end and a leap day", () => {
    const { days } = tripDays(
      { startDate: "2028-02-28", endDate: "2028-03-01" },
      undefined,
    );
    expect(days.map((d) => d.date)).toEqual([
      "2028-02-28",
      "2028-02-29",
      "2028-03-01",
    ]);
  });

  it("orders a day by the clock before the plan's own order", () => {
    const { days } = tripDays(
      mexico,
      plan([
        {
          dayNumber: 4,
          items: [
            item("hotel", "hotel", "2027-03-23T20:00:00Z"),
            item("flight", "flight", "2027-03-23T13:50:00Z"),
            item("untimed-b", "activity", undefined, 2),
            item("untimed-a", "activity", undefined, 1),
          ],
        },
      ]),
    );
    expect(days[3].items.map((i) => i.id)).toEqual([
      "flight",
      "hotel",
      "untimed-a",
      "untimed-b",
    ]);
  });

  it("orders the timed items by the clock and leaves untimed ones where they are", () => {
    const planned = (id: string, orderInDay: number, localStartTime?: string) =>
      Object.assign(item(id, "activity", undefined, orderInDay), {
        localStartTime,
      });
    // 19:00Z is 13:00 in Mexico City.
    const tour = Object.assign(
      item("tour", "activity", "2027-03-23T19:00:00Z", 4),
      { timezone: "America/Mexico_City" },
    );
    const { days } = tripDays(
      mexico,
      plan([
        {
          dayNumber: 4,
          items: [
            planned("breakfast", 1),
            planned("tea", 2, "15:00"),
            planned("stroll", 3),
            tour,
            planned("museum", 5, "09:30"),
            planned("nap", 6),
          ],
        },
      ]),
    );
    expect(days[3].items.map((i) => i.id)).toEqual([
      "breakfast",
      "museum",
      "stroll",
      "tour",
      "tea",
      "nap",
    ]);
  });

  // The server stores a day in the order this file expects (TestInClockOrder).
  const cases: {
    name: string;
    items: {
      title: string;
      order: number | null;
      start?: string;
      zone?: string;
      local?: string;
    }[];
    shown: string[];
  }[] = JSON.parse(
    readFileSync("backend/internal/trip/testdata/day_order.json", "utf8"),
  );
  it.each(cases)("orders a day as the server does: $name", (day) => {
    const items = day.items.map((i) => ({
      ...item(i.title, "activity", i.start, i.order ?? 0),
      timezone: i.zone ?? "",
      localStartTime: i.local ?? "",
    }));
    const { days } = tripDays(mexico, plan([{ dayNumber: 1, items }]));
    expect(days[0].items.map((i) => i.id)).toEqual(day.shown);
  });

  it("marks a day with a flight as a travel day and drops the server's default summary", () => {
    const { days } = tripDays(
      mexico,
      plan([
        { dayNumber: 1, items: [item("out", "flight")] },
        {
          dayNumber: 2,
          summary: "Centro Histórico",
          items: [item("walk", "activity")],
        },
      ]),
    );
    expect(days[0]).toMatchObject({ travel: true, summary: null });
    expect(days[1]).toMatchObject({
      travel: false,
      summary: "Centro Histórico",
    });
  });

  it("keeps planned days past the trip's end, and plans with no trip dates", () => {
    const overrun = tripDays(
      { startDate: "2027-03-20", endDate: "2027-03-21" },
      plan([{ dayNumber: 4, items: [item("late", "activity")] }]),
    );
    expect(overrun.days.map((d) => d.date)).toEqual([
      "2027-03-20",
      "2027-03-21",
      "2027-03-22",
      "2027-03-23",
    ]);

    const undated = tripDays(
      { startDate: "", endDate: "" },
      plan([
        { dayNumber: 1, date: "2027-05-10", items: [item("a", "activity")] },
        { dayNumber: 2, date: "May 11", items: [item("b", "activity")] },
      ]),
    );
    expect(undated.days.map((d) => d.date)).toEqual(["2027-05-10", null]);
  });

  it("hands back what has no day yet", () => {
    const { days, unscheduled } = tripDays(
      mexico,
      plan([
        {
          dayNumber: 0,
          summary: "Unscheduled",
          items: [item("someday", "activity")],
        },
      ]),
    );
    expect(days).toHaveLength(9);
    expect(unscheduled.map((i) => i.id)).toEqual(["someday"]);
  });

  it("treats a day number below 1 as not on a day yet", () => {
    const { days, unscheduled } = tripDays(
      mexico,
      plan([
        { dayNumber: -1, items: [item("lost", "activity")] },
        {
          dayNumber: 0,
          summary: "Unscheduled",
          items: [item("someday", "activity")],
        },
      ]),
    );
    expect(days.every((d) => d.items.length === 0)).toBe(true);
    expect(unscheduled.map((i) => i.id).sort()).toEqual(["lost", "someday"]);
  });

  it("lists a day numbered absurdly far out without a date instead of failing", () => {
    for (const dayNumber of [2_913_000, 2_147_483_647]) {
      const { days } = tripDays(
        mexico,
        plan([{ dayNumber, items: [item("far", "activity")] }]),
      );
      expect(days).toHaveLength(121);
      expect(days[120]).toMatchObject({ dayNumber, date: null });
      expect(days[120].items.map((i) => i.id)).toEqual(["far"]);
    }
  });

  it("dates days up to the last day of year 9999 and no further", () => {
    const dateOf = (dayNumber: number) =>
      tripDays(mexico, plan([{ dayNumber, items: [item("far", "activity")] }]))
        .days[120].date;
    expect(dateOf(2_912_000)).toBe("9999-12-31");
    expect(dateOf(2_912_001)).toBeNull();
  });

  it("has no days for a trip with no dates and no plan", () => {
    expect(tripDays({ startDate: "", endDate: "" }, undefined)).toEqual({
      days: [],
      unscheduled: [],
    });
  });

  it("stops at a sane length when the dates are years apart, without losing what is planned", () => {
    const decade = { startDate: "2027-01-01", endDate: "2037-01-01" };
    expect(tripDays(decade, undefined).days).toHaveLength(120);
    const { days } = tripDays(
      decade,
      plan([{ dayNumber: 130, items: [item("far", "activity")] }]),
    );
    expect(days).toHaveLength(121);
    expect(days[120]).toMatchObject({ dayNumber: 130, date: "2027-05-10" });
    expect(days[120].items.map((i) => i.id)).toEqual(["far"]);
  });
});

describe("dayBlocks", () => {
  it("folds consecutive empty days into one open slot", () => {
    const { days } = tripDays(
      mexico,
      plan([
        { dayNumber: 1, items: [item("out", "flight")] },
        { dayNumber: 3, items: [item("tour", "activity")] },
        { dayNumber: 4, items: [item("hop", "flight")] },
        { dayNumber: 9, items: [item("home", "flight")] },
      ]),
    );
    const blocks = dayBlocks(days);
    expect(
      blocks.map((b) =>
        b.kind === "day"
          ? `day ${b.day.dayNumber}`
          : `open ${b.days.map((d) => d.dayNumber).join(",")}`,
      ),
    ).toEqual(["day 1", "open 2", "day 3", "day 4", "open 5,6,7,8", "day 9"]);
  });

  it("is one open slot for a trip with nothing planned", () => {
    const blocks = dayBlocks(tripDays(mexico, undefined).days);
    expect(blocks).toHaveLength(1);
    expect(blocks[0]).toMatchObject({ kind: "open" });
  });
});
