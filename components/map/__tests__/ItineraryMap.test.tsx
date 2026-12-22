import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import React from "react";
import "@/lib/i18n";

// Mock theme provider
vi.mock("@/lib/theme", () => ({
  useTheme: () => ({
    colors: {
      surface: "#ffffff",
      surfaceSecondary: "#f9fafb",
      surfaceTertiary: "#f3f4f6",
      border: "#e5e7eb",
      borderStrong: "#d1d5db",
      textPrimary: "#111827",
      textSecondary: "#4b5563",
      textTertiary: "#5f6673",
      accent: "#e8654a",
    },
    isDark: false,
    mode: "light" as const,
    setMode: () => {},
  }),
}));

type Rendered = {
  markers: { title: string; color: string; coordinate: [number, number] }[];
  bounds: { sw: [number, number]; ne: [number, number] } | null;
  height: number;
};
const rendered: { last: Rendered | null } = { last: null };
vi.mock("../ItineraryMapNative", () => ({
  default: (props: Rendered) => {
    rendered.last = props;
    return <div>Map view ({props.markers.length} locations)</div>;
  },
}));

import { ItineraryMap, mapMarkers } from "../ItineraryMap";
import { getDayColor } from "../colors";

// Helpers
function makeLocation(lat: number, lng: number) {
  return { latitude: lat, longitude: lng };
}

function makeItem(overrides: Partial<{
  id: string;
  orderInDay: number;
  type: string;
  title: string;
  description: string;
  location: { latitude: number; longitude: number };
  startTime: { seconds: bigint | number };
  endTime: { seconds: bigint | number };
  metadata: Record<string, string>;
}> = {}) {
  return {
    id: overrides.id ?? crypto.randomUUID(),
    orderInDay: overrides.orderInDay ?? 1,
    type: overrides.type ?? "activity",
    title: overrides.title ?? "Test Item",
    description: overrides.description ?? "",
    location: overrides.location,
    startTime: overrides.startTime,
    endTime: overrides.endTime,
    metadata: overrides.metadata ?? {},
    $typeName: "toqui.v1.ItineraryItem" as const,
    $unknown: undefined,
  };
}

function makeDay(overrides: Partial<{
  id: string;
  dayNumber: number;
  date: string;
  summary: string;
  items: ReturnType<typeof makeItem>[];
}> = {}) {
  return {
    id: overrides.id ?? crypto.randomUUID(),
    dayNumber: overrides.dayNumber ?? 1,
    date: overrides.date ?? "",
    summary: overrides.summary ?? "",
    items: overrides.items ?? [],
    $typeName: "toqui.v1.ItineraryDay" as const,
    $unknown: undefined,
  };
}

function makeItinerary(days: ReturnType<typeof makeDay>[] = []) {
  return {
    tripId: "trip-1",
    days,
    $typeName: "toqui.v1.Itinerary" as const,
    $unknown: undefined,
  } as any;
}

describe("ItineraryMap", () => {
  describe("empty state", () => {
    it("shows empty message when itinerary has 0 days", () => {
      render(<ItineraryMap itinerary={makeItinerary([])} />);
      expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    });

    it("shows empty message when days have no items", () => {
      const itinerary = makeItinerary([
        makeDay({ dayNumber: 1, items: [] }),
        makeDay({ dayNumber: 2, items: [] }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    });

    it("shows empty message when all items lack locations", () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [makeItem({ title: "No location item" })],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    });

    it("shows empty message when all locations are (0, 0)", () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [
            makeItem({ title: "Zero loc", location: makeLocation(0, 0) }),
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    });

    it("filters out items with latitude=0 but valid longitude", () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [
            makeItem({ title: "Lat zero", location: makeLocation(0, 45.0) }),
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      // latitude=0 is treated as "no location" by the filter
      expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    });

    it("filters out items with longitude=0 but valid latitude", () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [
            makeItem({ title: "Lng zero", location: makeLocation(48.8, 0) }),
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(screen.getByText("Nothing to put on the map yet.")).toBeTruthy();
    });
  });

  describe("with places to show", () => {
    it("hands the renderer every item that has a position", async () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [
            makeItem({ title: "Eiffel Tower", location: makeLocation(48.8584, 2.2945) }),
            makeItem({ title: "Louvre", location: makeLocation(48.8606, 2.3376) }),
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(await screen.findByText("Map view (2 locations)")).toBeTruthy();
    });

    it("counts only items with non-zero lat/lng in the marker count", async () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [
            makeItem({ title: "Has loc", location: makeLocation(48.8584, 2.2945) }),
            makeItem({ title: "No loc" }), // no location
            makeItem({ title: "Zero loc", location: makeLocation(0, 0) }), // filtered
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(await screen.findByText("Map view (1 locations)")).toBeTruthy();
    });

    it("aggregates markers across multiple days", async () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [
            makeItem({ title: "A", location: makeLocation(48.0, 2.0) }),
          ],
        }),
        makeDay({
          dayNumber: 2,
          items: [
            makeItem({ title: "B", location: makeLocation(49.0, 3.0) }),
            makeItem({ title: "C", location: makeLocation(50.0, 4.0) }),
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(await screen.findByText("Map view (3 locations)")).toBeTruthy();
    });
  });

  describe("custom height prop", () => {
    it("applies custom height to the placeholder", () => {
      const itinerary = makeItinerary([]);
      const { container } = render(
        <ItineraryMap itinerary={itinerary} height={500} />
      );
      // react-native-web renders height as an inline style
      const placeholder = container.firstElementChild as HTMLElement;
      expect(placeholder).toBeTruthy();
      // The style should contain height: 500px
      const style = placeholder.getAttribute("style") ?? "";
      expect(style).toContain("500px");
    });

    it("uses default height of 300 when not specified", () => {
      const itinerary = makeItinerary([]);
      const { container } = render(<ItineraryMap itinerary={itinerary} />);
      const placeholder = container.firstElementChild as HTMLElement;
      const style = placeholder.getAttribute("style") ?? "";
      expect(style).toContain("300px");
    });
  });

  describe("marker extraction logic", () => {

    it("uses getDayColor from colors module (day-based coloring)", async () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 5,
          items: [
            makeItem({ title: "Day5 item", location: makeLocation(48.0, 2.0) }),
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} height={420} />);
      expect(await screen.findByText("Map view (1 locations)")).toBeTruthy();
      expect(rendered.last?.markers[0]).toMatchObject({
        title: "Day5 item",
        color: getDayColor(5),
        coordinate: [2.0, 48.0],
      });
      expect(rendered.last?.height).toBe(420);
    });

    it("handles a mix of items with and without locations in the same day", async () => {
      const itinerary = makeItinerary([
        makeDay({
          dayNumber: 1,
          items: [
            makeItem({ title: "Located", location: makeLocation(48.8, 2.3) }),
            makeItem({ title: "No location" }),
            makeItem({ title: "Also located", location: makeLocation(49.0, 3.0) }),
            makeItem({ title: "Zero", location: makeLocation(0, 0) }),
          ],
        }),
      ]);
      render(<ItineraryMap itinerary={itinerary} />);
      expect(await screen.findByText("Map view (2 locations)")).toBeTruthy();
    });
  });
});

describe("ItineraryMap bounds edge cases", () => {
  it("handles single marker (bounds sw === ne)", async () => {
    const itinerary = makeItinerary([
      makeDay({
        dayNumber: 1,
        items: [
          makeItem({ title: "Only point", location: makeLocation(48.8, 2.3) }),
        ],
      }),
    ]);
    render(<ItineraryMap itinerary={itinerary} />);
    expect(await screen.findByText("Map view (1 locations)")).toBeTruthy();
    expect(rendered.last?.bounds).toEqual({ sw: [2.3, 48.8], ne: [2.3, 48.8] });
  });

  it("handles markers at extreme coordinates", async () => {
    const itinerary = makeItinerary([
      makeDay({
        dayNumber: 1,
        items: [
          makeItem({ title: "North pole-ish", location: makeLocation(89.9, -179.9) }),
          makeItem({ title: "South pole-ish", location: makeLocation(-89.9, 179.9) }),
        ],
      }),
    ]);
    render(<ItineraryMap itinerary={itinerary} />);
    expect(await screen.findByText("Map view (2 locations)")).toBeTruthy();
    expect(rendered.last?.bounds).toEqual({
      sw: [-179.9, -89.9],
      ne: [179.9, 89.9],
    });
  });

  it("handles negative coordinates (Southern/Western hemispheres)", async () => {
    const itinerary = makeItinerary([
      makeDay({
        dayNumber: 1,
        items: [
          makeItem({ title: "Buenos Aires", location: makeLocation(-34.6, -58.4) }),
          makeItem({ title: "Sydney", location: makeLocation(-33.9, 151.2) }),
        ],
      }),
    ]);
    render(<ItineraryMap itinerary={itinerary} />);
    expect(await screen.findByText("Map view (2 locations)")).toBeTruthy();
    expect(rendered.last?.bounds).toEqual({
      sw: [-58.4, -34.6],
      ne: [151.2, -33.9],
    });
  });
});

describe("mapMarkers", () => {
  it("has nothing to show for an offline copy that is not in the API's shape", () => {
    expect(mapMarkers([{ day_number: 1, items: [] }] as never)).toEqual([]);
  });
});
