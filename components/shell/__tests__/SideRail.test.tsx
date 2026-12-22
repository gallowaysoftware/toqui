import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen } from "@testing-library/react";
import { createElement, type ReactElement } from "react";
import en from "@/messages/en.json";

const state = {
  pathname: "/",
  trips: [] as {
    id: string;
    title: string;
    startDate: string;
    endDate: string;
  }[],
  user: { id: "u1", email: "sam@example.com", name: "Sam" } as {
    id: string;
    email: string;
    name: string;
  } | null,
};

vi.mock("expo-router", () => ({
  usePathname: () => state.pathname,
  Link: ({ href, children }: { href: string; children: ReactElement }) =>
    createElement("span", { "data-href": href }, children),
}));
vi.mock("react-native-svg", () => ({
  default: () => createElement("span"),
  Circle: () => null,
  Path: () => null,
}));
vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (key: string) => {
      let val: unknown = en;
      for (const p of key.split("."))
        val = (val as Record<string, unknown>)?.[p];
      return typeof val === "string" ? val : key;
    },
    i18n: { language: "en-GB" },
  }),
}));
vi.mock("@/lib/auth", () => ({ useAuth: () => ({ user: state.user }) }));
vi.mock("@/lib/hooks/useTrips", () => ({
  useTrips: () => ({ trips: state.trips }),
}));

import {
  SideRail,
  isRailItemActive,
  orderTripsForRail,
  shortTripDate,
} from "@/components/shell/SideRail";

function isCurrent(name: string | RegExp): boolean {
  return (
    screen.getByRole("link", { name }).getAttribute("aria-current") === "page"
  );
}

beforeEach(() => {
  state.pathname = "/";
  state.trips = [];
  state.user = { id: "u1", email: "sam@example.com", name: "Sam" };
});

describe("shortTripDate", () => {
  it("reads the calendar date as written, in the given language", () => {
    expect(shortTripDate("2027-03-20", "en-GB")).toBe("20 Mar");
    expect(shortTripDate("2027-01-01T00:00:00Z", "en-GB")).toBe("1 Jan");
    expect(shortTripDate("2027-03-20", "fr-FR")).toBe("20 mars");
  });

  it("is empty for a trip with no date", () => {
    expect(shortTripDate("")).toBe("");
  });
});

describe("orderTripsForRail", () => {
  const trip = (id: string, startDate: string, endDate = "") => ({
    id,
    startDate,
    endDate,
  });
  const ids = (list: { id: string }[]) => list.map((t) => t.id);

  it("puts trips still ahead first, soonest first, then undated, then past ones latest first", () => {
    const ordered = orderTripsForRail(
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
    expect(ids(orderTripsForRail(list, "2026-12-21"))).toEqual([
      "under-way",
      "next",
    ]);
    expect(ids(orderTripsForRail(list, "2026-12-22"))).toEqual([
      "next",
      "under-way",
    ]);
  });

  it("goes by the start date when a trip has no end date", () => {
    const list = [trip("gone", "2026-01-05"), trip("coming", "2027-01-05")];
    expect(ids(orderTripsForRail(list, "2026-12-21"))).toEqual([
      "coming",
      "gone",
    ]);
  });
});

describe("isRailItemActive", () => {
  it("keeps Trips lit on the list and inside a trip", () => {
    expect(isRailItemActive("/", "/")).toBe(true);
    expect(isRailItemActive("/trips/abc/chat", "/")).toBe(true);
    expect(isRailItemActive("/companion", "/")).toBe(false);
  });

  it("matches a section and its children, not a longer name", () => {
    expect(isRailItemActive("/settings", "/settings")).toBe(true);
    expect(isRailItemActive("/settings/passkeys", "/settings")).toBe(true);
    expect(isRailItemActive("/settings-old", "/settings")).toBe(false);
  });
});

describe("SideRail", () => {
  it("marks the current section", () => {
    state.pathname = "/companion";
    render(createElement(SideRail));
    expect(isCurrent("Companion")).toBe(true);
    expect(isCurrent("Trips")).toBe(false);
  });

  it("lists trips in rail order with their dates and marks the open one", () => {
    state.pathname = "/trips/t2";
    state.trips = [
      { id: "t1", title: "Someday", startDate: "", endDate: "" },
      {
        id: "t2",
        title: "Lisbon",
        startDate: "2099-05-10",
        endDate: "2099-05-12",
      },
      {
        id: "t3",
        title: "Mexico",
        startDate: "2099-03-20",
        endDate: "2099-03-28",
      },
    ];
    render(createElement(SideRail));
    const order = screen
      .getAllByRole("link")
      .map((el) => /Someday|Lisbon|Mexico/.exec(el.textContent ?? "")?.[0])
      .filter(Boolean);
    expect(order).toEqual(["Mexico", "Lisbon", "Someday"]);
    expect(screen.getByText("20 Mar")).toBeTruthy();
    expect(isCurrent(/Lisbon/)).toBe(true);
    expect(isCurrent(/Mexico/)).toBe(false);
  });

  it("links each trip to its page", () => {
    state.trips = [
      {
        id: "t9",
        title: "Mexico",
        startDate: "2027-03-20",
        endDate: "2027-03-28",
      },
    ];
    const { container } = render(createElement(SideRail));
    expect(container.querySelector('[data-href="/trips/t9"]')).not.toBeNull();
  });

  it("omits the trips heading when there are none", () => {
    render(createElement(SideRail));
    expect(screen.queryByText("Your trips")).toBeNull();
  });

  it("falls back to the email when the account has no name", () => {
    state.user = { id: "u1", email: "sam@example.com", name: "" };
    render(createElement(SideRail));
    expect(screen.getByText("sam@example.com")).toBeTruthy();
  });
});
