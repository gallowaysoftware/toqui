import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { createElement, Fragment, type ReactNode } from "react";
import "@/lib/i18n";

type Options = { headerLeft?: () => ReactNode };
const params = { tripId: "t1" };
const seen = {
  all: undefined as Options | undefined,
  screens: {} as Record<string, Options>,
};
vi.mock("expo-router", () => {
  const Stack = ({
    screenOptions,
    children,
  }: {
    screenOptions: Options;
    children: ReactNode;
  }) => {
    seen.all = screenOptions;
    return createElement(Fragment, null, children);
  };
  Stack.Screen = ({ name, options }: { name: string; options: Options }) => {
    seen.screens[name] = options;
    return null;
  };
  return { Stack, useLocalSearchParams: () => params };
});
vi.mock("@/components/shell/HeaderBack", () => ({
  HeaderBack: ({ fallback }: { fallback: string }) =>
    createElement("span", { "data-testid": "back", "data-to": fallback }),
}));

import TripDetailLayout from "../_layout";

// What a screen's header ends up with: its own options over the stack's.
const backFrom = (name: string) => {
  render(createElement(TripDetailLayout));
  const options = { ...seen.all, ...seen.screens[name] };
  render(createElement(Fragment, null, options.headerLeft?.()));
  return screen.getByTestId("back").getAttribute("data-to");
};

describe("the trip's screens' way back", () => {
  it.each(["chat", "bookings", "booking/[bookingId]", "members", "settings"])(
    "is the trip page from %s",
    (name) => {
      expect(backFrom(name)).toBe("/trips/t1");
    },
  );

  it("keeps an id with a slash or a question mark in it inside the address", () => {
    params.tripId = "a/b?c";
    expect(backFrom("chat")).toBe("/trips/a%2Fb%3Fc");
    params.tripId = "t1";
  });

  it("is the trips home from the trip page itself", () => {
    expect(backFrom("index")).toBe("/");
  });
});
