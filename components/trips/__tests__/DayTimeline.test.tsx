import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create } from "@bufbuild/protobuf";
import { ItineraryItemSchema } from "@gen/toqui/v1/trip_pb";
import { i18n } from "@/lib/i18n";
import type { DayBlock, TripDay } from "@/lib/tripDays";

const state = { wide: false };
vi.mock("@/lib/hooks/useIsWide", () => ({ useIsWide: () => state.wide }));
vi.mock("lucide-react-native", () => {
  const Icon = () => null;
  return {
    Camera: Icon,
    Hotel: Icon,
    MapPin: Icon,
    Plane: Icon,
    Sparkles: Icon,
    Ticket: Icon,
    Utensils: Icon,
  };
});

import { DayTimeline, daysLabel } from "@/components/trips/DayTimeline";

const t = i18n.t.bind(i18n);

function item(id: string, title: string, startsAt?: string, timezone = "") {
  return create(ItineraryItemSchema, {
    id,
    title,
    type: "activity",
    description: `About ${title}`,
    timezone,
    startTime: startsAt
      ? { seconds: BigInt(Date.parse(startsAt) / 1000), nanos: 0 }
      : undefined,
  });
}

function day(
  dayNumber: number,
  date: string | null,
  extra: Partial<TripDay> = {},
): TripDay {
  return { dayNumber, date, summary: null, travel: false, items: [], ...extra };
}

const flightDay = day(1, "2027-03-20", {
  travel: true,
  items: [
    item(
      "out",
      "Air Canada to Mexico City",
      "2027-03-20T08:00:00Z",
      "America/Halifax",
    ),
  ],
});
const openRun = [
  day(5, "2027-03-24"),
  day(6, "2027-03-25"),
  day(7, "2027-03-26"),
  day(8, "2027-03-27"),
];
const blocks: DayBlock[] = [
  { kind: "day", day: flightDay },
  { kind: "open", days: [day(2, "2027-03-21")] },
  {
    kind: "day",
    day: day(3, "2027-03-22", {
      summary: "Xochimilco",
      items: [item("tour", "Chinampas tour")],
    }),
  },
  { kind: "open", days: openRun },
];

beforeEach(() => {
  state.wide = false;
});

describe("DayTimeline", () => {
  it("shows an item's time where it happens, with the zone, and its note", () => {
    render(createElement(DayTimeline, { blocks, onAskIdeas: () => {} }));
    expect(screen.getByText("Air Canada to Mexico City")).toBeTruthy();
    expect(screen.getByText("05:00")).toBeTruthy();
    expect(screen.getByText("ADT")).toBeTruthy();
    expect(screen.getByText("About Air Canada to Mexico City")).toBeTruthy();
  });

  it("shows a planned item's times on a day with nothing booked", () => {
    const tea = Object.assign(item("tea", "Tea ceremony"), {
      localStartTime: "15:00",
      localEndTime: "16:30",
    });
    render(
      createElement(DayTimeline, {
        blocks: [{ kind: "day", day: day(3, null, { items: [tea] }) }],
      }),
    );
    expect(screen.getByText("15:00")).toBeTruthy();
    expect(screen.getByText("– 16:30")).toBeTruthy();
  });

  it("heads each day with its date, its number and what kind of day it is", () => {
    render(createElement(DayTimeline, { blocks, onAskIdeas: () => {} }));
    expect(
      screen.getByRole("heading", { name: daysLabel([flightDay], t, "en") }),
    ).toBeTruthy();
    expect(screen.getByText("Day 1 · Travel day")).toBeTruthy();
    expect(screen.getByText("Day 3 · Xochimilco")).toBeTruthy();
  });

  it("offers one slot for a run of open days and says how many", () => {
    render(createElement(DayTimeline, { blocks, onAskIdeas: () => {} }));
    expect(screen.getAllByTestId("open-days")).toHaveLength(2);
    expect(screen.getByText("Nothing planned yet")).toBeTruthy();
    expect(screen.getByText("4 open days")).toBeTruthy();
    expect(screen.getByText("Days 5 to 8")).toBeTruthy();
  });

  it("only says a slot is open where the reader cannot plan", () => {
    render(createElement(DayTimeline, { blocks }));
    expect(screen.getAllByTestId("open-days")).toHaveLength(2);
    expect(screen.getByText("4 open days")).toBeTruthy();
    expect(screen.queryByText("Ask for ideas")).toBeNull();
  });

  it("asks for ideas for the days of the slot that was pressed", () => {
    const onAskIdeas = vi.fn();
    render(createElement(DayTimeline, { blocks, onAskIdeas }));
    fireEvent.click(
      screen.getByRole("button", { name: /^Ask for ideas for Wed.* to Sat/ }),
    );
    expect(onAskIdeas).toHaveBeenCalledWith(openRun);
  });

  it("names each slot's button for the days it covers", () => {
    render(createElement(DayTimeline, { blocks, onAskIdeas: () => {} }));
    const names = screen
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label"));
    expect(new Set(names).size).toBe(2);
    expect(names.every((name) => name?.startsWith("Ask for ideas for "))).toBe(
      true,
    );
  });

  it("drops the time column on a day where nothing has a time", () => {
    render(
      createElement(DayTimeline, { blocks: [blocks[2]], onAskIdeas: () => {} }),
    );
    expect(screen.getByText("Chinampas tour")).toBeTruthy();
    expect(screen.queryByText(/^\d{2}:\d{2}$/)).toBeNull();
  });
});

describe("daysLabel", () => {
  it("names one day, a run of days, and days of a trip with no dates", () => {
    expect(daysLabel([flightDay], t, "en-GB")).toBe("Sat 20 Mar");
    expect(daysLabel(openRun, t, "en-GB")).toBe("Wed 24 Mar to Sat 27 Mar");
    expect(daysLabel([day(2, null)], t, "en-GB")).toBe("Day 2");
    expect(daysLabel([day(2, null), day(3, null)], t, "en-GB")).toBe(
      "Day 2 to Day 3",
    );
  });
});
