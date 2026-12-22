import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement, useState } from "react";
import { SectionTabs } from "@/components/ui/SectionTabs";

const tabs = [
  { key: "itinerary", label: "Itinerary" },
  { key: "bookings", label: "Bookings", count: 5 },
  { key: "map", label: "Map" },
];

describe("SectionTabs", () => {
  it("marks the open tab and names the set", () => {
    render(
      createElement(SectionTabs, {
        label: "Trip sections",
        tabs,
        active: "bookings",
        onChange: () => {},
      }),
    );
    expect(screen.getByRole("tablist", { name: "Trip sections" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Bookings, 5" })).toBeTruthy();
    expect(
      screen
        .getAllByRole("tab")
        .map((tab) => [tab.textContent, tab.getAttribute("aria-selected")]),
    ).toEqual([
      ["Itinerary", "false"],
      ["Bookings5", "true"],
      ["Map", "false"],
    ]);
  });

  it("reports the tab that was pressed", () => {
    const onChange = vi.fn();
    render(
      createElement(SectionTabs, {
        label: "Trip sections",
        tabs,
        active: "itinerary",
        onChange,
      }),
    );
    fireEvent.click(screen.getByRole("tab", { name: "Map" }));
    expect(onChange).toHaveBeenCalledWith("map");
  });

  it("shows a count of zero, and none when it is not known", () => {
    render(
      createElement(SectionTabs, {
        label: "Trip sections",
        tabs: [
          { key: "a", label: "Bookings", count: 0 },
          { key: "b", label: "Notes" },
        ],
        active: "a",
        onChange: () => {},
      }),
    );
    expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
      "Bookings0",
      "Notes",
    ]);
  });

  const Harness = () => {
    const [active, setActive] = useState("itinerary");
    return createElement(SectionTabs, {
      label: "Trip sections",
      tabs,
      active,
      onChange: setActive,
    });
  };
  const open = () =>
    screen
      .getAllByRole("tab")
      .find((tab) => tab.getAttribute("aria-selected") === "true");

  it("moves between tabs with the arrows, Home and End, taking focus along", () => {
    render(createElement(Harness));
    const press = (key: string) => fireEvent.keyDown(open()!, { key });
    for (const [key, lands] of [
      ["ArrowRight", "Bookings5"],
      ["ArrowRight", "Map"],
      ["ArrowRight", "Itinerary"],
      ["ArrowLeft", "Map"],
      ["Home", "Itinerary"],
      ["End", "Map"],
    ]) {
      press(key);
      expect(open()!.textContent).toBe(lands);
      expect(document.activeElement).toBe(open());
    }
  });

  it("makes only the open tab a Tab stop, and leaves other keys alone", () => {
    render(createElement(Harness));
    expect(
      screen.getAllByRole("tab").map((tab) => tab.getAttribute("tabindex")),
    ).toEqual(["0", "-1", "-1"]);
    const typed = fireEvent.keyDown(open()!, { key: "a" });
    expect(typed).toBe(true);
    expect(open()!.textContent).toBe("Itinerary");
    expect(
      fireEvent.keyDown(open()!, { key: "ArrowRight", altKey: true }),
    ).toBe(true);
    expect(open()!.textContent).toBe("Itinerary");
    // Space must not scroll the page out from under the tabs.
    expect(fireEvent.keyDown(open()!, { key: " " })).toBe(false);
  });
});
