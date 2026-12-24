import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";
import type { RouteStop } from "@/lib/tripRoute";

const state = { wide: true };
vi.mock("@/lib/hooks/useIsWide", () => ({ useIsWide: () => state.wide }));

import { RouteCard } from "@/components/trips/RouteCard";

const at = (iso: string) => Date.parse(`${iso}Z`);
const mexico: RouteStop[] = [
  {
    code: "YYG",
    arrives: null,
    departs: at("2027-03-20T05:00:00"),
    nights: null,
    onward: { flights: ["AC 629", "AC 991"], via: ["YYZ"] },
  },
  {
    code: "MEX",
    arrives: at("2027-03-20T13:25:00"),
    departs: at("2027-03-23T07:50:00"),
    nights: 3,
    onward: { flights: ["AM 508"], via: [] },
  },
  {
    code: "CUN",
    arrives: at("2027-03-23T11:15:00"),
    departs: null,
    nights: null,
    onward: null,
  },
];

beforeEach(() => {
  state.wide = true;
});

describe("RouteCard", () => {
  it("names the whole route, with each stay, for a screen reader", () => {
    render(createElement(RouteCard, { stops: mexico }));
    expect(
      screen.getByLabelText(
        /^Route: YYG (20 Mar|Mar 20), MEX 3 nights, CUN (23 Mar|Mar 23)$/,
      ),
    ).toBeTruthy();
  });

  it("says how long at each stop, and the date at the ends", () => {
    render(createElement(RouteCard, { stops: mexico }));
    expect(screen.getByText("3 nights")).toBeTruthy();
    expect(screen.getByText(/20 Mar|Mar 20/)).toBeTruthy();
    expect(screen.getByText(/23 Mar|Mar 23/)).toBeTruthy();
  });

  it("shows the flight between stops and when it leaves on a wide screen only", () => {
    render(createElement(RouteCard, { stops: mexico }));
    expect(screen.getByText("AC 629, AC 991 via YYZ")).toBeTruthy();
    expect(screen.getByText("05:00")).toBeTruthy();
    expect(screen.getByText("AM 508")).toBeTruthy();
    expect(screen.getByText("07:50")).toBeTruthy();
  });

  it("gives the day of a flight whose time is not known, and never midnight", () => {
    const stops: RouteStop[] = [
      {
        ...mexico[0],
        departs: at("2027-03-20T00:00:00"),
        departsDateOnly: true,
      },
      {
        ...mexico[1],
        departs: at("2027-03-23T00:00:00"),
        departsDateOnly: true,
      },
      { ...mexico[2], arrives: null },
    ];
    render(createElement(RouteCard, { stops }));
    expect(screen.queryByText("00:00")).toBeNull();
    // The first is under its code, and the second beside the nights spent there.
    expect(screen.getAllByText(/^(20 Mar|Mar 20)$/)).toHaveLength(1);
    expect(screen.getAllByText(/^(23 Mar|Mar 23)$/)).toHaveLength(1);
    expect(screen.getByText("3 nights")).toBeTruthy();
  });

  it("shows a flight that does leave at midnight", () => {
    const stops = [
      { ...mexico[0], departs: at("2027-03-20T00:00:00") },
      ...mexico.slice(1),
    ];
    render(createElement(RouteCard, { stops }));
    expect(screen.getByText("00:00")).toBeTruthy();
  });

  it("keeps to codes and stays on a phone", () => {
    state.wide = false;
    render(createElement(RouteCard, { stops: mexico }));
    expect(screen.getByText("MEX")).toBeTruthy();
    expect(screen.getByText("3 nights")).toBeTruthy();
    expect(screen.queryByText("AM 508")).toBeNull();
    expect(screen.queryByText("07:50")).toBeNull();
  });

  it("gives a one-night stay the singular, and a same-day stop its date", () => {
    const stops: RouteStop[] = [
      { ...mexico[0] },
      { ...mexico[1], nights: 1 },
      { ...mexico[1], code: "GDL", nights: 0 },
      { ...mexico[2] },
    ];
    render(createElement(RouteCard, { stops }));
    expect(screen.getByText("1 night")).toBeTruthy();
    expect(screen.queryByText("0 nights")).toBeNull();
    // GDL, left the day it was reached, and CUN, reached that day.
    expect(screen.getAllByText(/^(23 Mar|Mar 23)$/)).toHaveLength(2);
  });

  it("is nothing without at least two stops", () => {
    const { container } = render(
      createElement(RouteCard, { stops: mexico.slice(0, 1) }),
    );
    expect(container.firstChild).toBeNull();
  });
});
