import { describe, it, expect, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import { createElement, Fragment, type ReactNode } from "react";

type Options = { headerLeft?: () => ReactNode; headerShown?: boolean };
const seen = {
  all: undefined as Options | undefined,
  screens: {} as Record<string, Options>,
};
const { pass } = vi.hoisted(() => ({
  pass: ({ children }: { children: ReactNode }) => children,
}));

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
  return { Stack, usePathname: () => "/trips/new" };
});
vi.mock("expo-status-bar", () => ({ StatusBar: () => null }));
vi.mock("react-native-safe-area-context", () => ({
  useSafeAreaInsets: () => ({ top: 0, bottom: 0, left: 0, right: 0 }),
}));
vi.mock("@/lib/auth", () => ({ AuthProvider: pass }));
vi.mock("@/lib/transport", () => ({ TransportProvider: pass }));
vi.mock("@/lib/i18n", () => ({ I18nProvider: pass }));
vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
vi.mock("@/lib/theme", () => ({
  ThemeProvider: pass,
  useTheme: () => ({ colors: {}, isDark: false }),
}));
vi.mock("@/components/ErrorBoundary", () => ({ ErrorBoundary: pass }));
vi.mock("@/components/auth/AIDisclaimerGate", () => ({
  AIDisclaimerGate: pass,
}));
vi.mock("@/components/auth/SessionReturn", () => ({
  SessionReturn: () => null,
}));
vi.mock("@/components/OfflineBanner", () => ({ OfflineBanner: () => null }));
vi.mock("@/components/shell/SideRail", () => ({ SideRail: () => null }));
vi.mock("@/components/shell/HeaderBack", () => ({
  HeaderBack: ({ fallback }: { fallback: string }) =>
    createElement("span", { "data-testid": "back", "data-to": fallback }),
}));
vi.mock("@/lib/config", () => ({
  loadConfig: () => Promise.resolve({}),
  onConfigChange: () => () => {},
}));
vi.mock("@/lib/fonts", () => ({ useAppFonts: () => true }));
vi.mock("@/lib/hooks/useIsWide", () => ({ useIsWide: () => false }));
vi.mock("@/lib/hooks/useShowRail", () => ({
  useShowRail: () => false,
  isEdgeToEdge: () => false,
}));

import RootLayout from "../_layout";

describe("the app's screens' way back", () => {
  it.each([
    "trips/new",
    "trips/invite",
    "auth/email-login",
    "auth/email-register",
    "privacy",
    "terms",
  ])("is the home screen from %s", async (name) => {
    render(createElement(RootLayout));
    await waitFor(() => expect(seen.all).toBeDefined());
    const options = { ...seen.all, ...seen.screens[name] };
    expect(options.headerShown).not.toBe(false);
    render(createElement(Fragment, null, options.headerLeft?.()));
    expect(screen.getByTestId("back").getAttribute("data-to")).toBe("/");
  });

  // A header on any of these would sit above the screen's own, with a second back button.
  it.each([
    "(tabs)",
    "trips/[tripId]",
    "auth/callback",
    "shared/[token]",
    "onboarding",
    "server-setup",
  ])("shows no header of its own over %s", async (name) => {
    render(createElement(RootLayout));
    await waitFor(() => expect(seen.all).toBeDefined());
    expect(seen.screens[name].headerShown).toBe(false);
  });
});
