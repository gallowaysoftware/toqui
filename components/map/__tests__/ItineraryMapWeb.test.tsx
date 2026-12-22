import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render } from "@testing-library/react";
import { createElement } from "react";
import L from "leaflet";
import "@/lib/i18n";

const theme = { isDark: false };
vi.mock("@/lib/theme", () => ({
  useTheme: () => ({
    colors: {
      border: "#dce2e0",
      surface: theme.isDark ? "#14201f" : "#fdfdfc",
      surfaceTertiary: theme.isDark ? "#1c2a29" : "#e9edeb",
    },
    isDark: theme.isDark,
  }),
}));

import ItineraryMapWeb from "../ItineraryMapNative.web";

const markers = [
  {
    id: "a",
    coordinate: [-99.17, 19.43] as [number, number],
    title: "Hyatt Regency",
    color: "#3b82f6",
  },
  {
    id: "b",
    coordinate: [-87.12, 20.58] as [number, number],
    title: '<img src=x onerror="window.hacked = true">',
    color: "#f59e0b",
  },
];
const bounds = {
  sw: [-99.17, 19.43] as [number, number],
  ne: [-87.12, 20.58] as [number, number],
};
const show = () =>
  render(createElement(ItineraryMapWeb, { markers, bounds, height: 300 }));

beforeEach(() => {
  theme.isDark = false;
});
const realMobile = L.Browser.mobile;
afterEach(() => {
  vi.restoreAllMocks();
  (L.Browser as { mobile: boolean }).mobile = realMobile;
});

describe("ItineraryMapWeb", () => {
  it("draws a marker for each place over OpenStreetMap tiles, with their credit", () => {
    const { container } = show();
    expect(container.querySelector(".leaflet-container")).toBeTruthy();
    expect(container.querySelectorAll("path.leaflet-interactive")).toHaveLength(
      2,
    );
    const credit = container.querySelector(".leaflet-control-attribution");
    expect(credit?.textContent).toContain("OpenStreetMap");
    expect(
      credit
        ?.querySelector('a[href="https://www.openstreetmap.org/copyright"]')
        ?.getAttribute("rel"),
    ).toBe("noopener noreferrer");
  });

  it("names a place by its title as text, never as markup", () => {
    const { container } = show();
    const marker = container.querySelectorAll("path.leaflet-interactive")[1];
    marker.dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
    const tip = document.querySelector(".leaflet-tooltip");
    expect(tip?.textContent).toBe('<img src=x onerror="window.hacked = true">');
    expect(tip?.querySelector("img")).toBeNull();
  });

  it("turns the tiles dark with the theme and leaves the markers their colours", () => {
    theme.isDark = true;
    const { container } = show();
    const tiles = container.querySelector<HTMLElement>(".leaflet-tile-pane");
    expect(tiles?.style.filter).toContain("invert(1)");
    expect(
      container.querySelector<HTMLElement>(".leaflet-overlay-pane")?.style
        .filter,
    ).toBe("");
    expect(
      container.querySelector("path.leaflet-interactive")?.getAttribute("fill"),
    ).toBe("#3b82f6");
  });

  it("takes its map down when it leaves the page", () => {
    const { container, unmount } = show();
    const host = container.querySelector(".leaflet-container")!;
    expect(host.querySelector(".leaflet-pane")).toBeTruthy();
    unmount();
    expect(host.querySelector(".leaflet-pane")).toBeNull();
  });

  it("puts each place at its latitude and longitude, and frames them all", () => {
    const circle = vi.spyOn(L, "circleMarker");
    const fit = vi.spyOn(L.Map.prototype, "fitBounds");
    show();
    expect(circle.mock.calls.map(([at]) => at)).toEqual([
      [19.43, -99.17],
      [20.58, -87.12],
    ]);
    expect(circle.mock.calls[0][1]).toMatchObject({ fillColor: "#3b82f6" });
    expect(fit).toHaveBeenCalledWith(
      [
        [19.43, -99.17],
        [20.58, -87.12],
      ],
      { padding: [32, 32], maxZoom: 14 },
    );
  });

  it("leaves the wheel to the page, and is named for what it shows", () => {
    const make = vi.spyOn(L, "map");
    const { container } = show();
    expect(make.mock.calls[0][1]).toMatchObject({ scrollWheelZoom: false });
    expect(
      container.querySelector(".leaflet-container")?.getAttribute("aria-label"),
    ).toBe("Map with 2 places");
    expect(
      container.querySelector(".leaflet-container")?.getAttribute("role"),
    ).toBe("group");
    expect(
      container.querySelector(".leaflet-control-attribution")?.textContent,
    ).not.toContain("Leaflet");
  });

  it("keeps one map across renders and a change of theme, restyling it in place", () => {
    const make = vi.spyOn(L, "map");
    const { container, rerender } = show();
    const ring = () =>
      container
        .querySelector("path.leaflet-interactive")
        ?.getAttribute("stroke");
    expect(ring()).toBe("#fdfdfc");
    theme.isDark = true;
    rerender(createElement(ItineraryMapWeb, { markers, bounds, height: 300 }));
    expect(make).toHaveBeenCalledTimes(1);
    expect(ring()).toBe("#14201f");
    const host = container.querySelector<HTMLElement>(".leaflet-container");
    expect(host?.style.background).toBe("rgb(28, 42, 41)");
    expect(
      container.querySelector<HTMLElement>(".leaflet-tile-pane")?.style.filter,
    ).toContain("invert(1)");
    expect(
      container.querySelector<HTMLElement>(".leaflet-control-container")?.style
        .filter,
    ).toContain("invert(1)");

    // A refetched plan rebuilds the map; the new one must come up in the same theme.
    rerender(
      createElement(ItineraryMapWeb, {
        markers: [...markers],
        bounds,
        height: 300,
      }),
    );
    expect(make).toHaveBeenCalledTimes(2);
    expect(ring()).toBe("#14201f");
    expect(
      container.querySelector<HTMLElement>(".leaflet-tile-pane")?.style.filter,
    ).toContain("invert(1)");
  });

  it("leaves one finger to the page on a phone, and drags with a mouse", () => {
    const make = vi.spyOn(L, "map");
    show().unmount();
    expect(make.mock.calls[0][1]).toMatchObject({ dragging: true });
    (L.Browser as { mobile: boolean }).mobile = true;
    show();
    expect(make.mock.calls[1][1]).toMatchObject({ dragging: false });
  });
});
