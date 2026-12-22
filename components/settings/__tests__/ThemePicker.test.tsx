import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";

const theme = { mode: "system", setMode: vi.fn() };
vi.mock("@/lib/theme", async () => {
  const actual =
    await vi.importActual<typeof import("@/lib/theme")>("@/lib/theme");
  return {
    ...actual,
    useTheme: () => ({ ...actual.useTheme(), ...theme }),
  };
});
vi.mock("lucide-react-native", () => ({
  Monitor: () => null,
  Moon: () => null,
  Sun: () => null,
}));

import { ThemePicker } from "../ThemePicker";

describe("ThemePicker", () => {
  it("is a named group of three choices that marks the current one", () => {
    render(createElement(ThemePicker));
    expect(
      screen.getByRole("radiogroup", { name: "Appearance" }),
    ).toBeInTheDocument();
    expect(
      screen
        .getAllByRole("radio")
        .map((r) => [r.textContent, r.getAttribute("aria-checked")]),
    ).toEqual([
      ["Light", "false"],
      ["Dark", "false"],
      ["System", "true"],
    ]);
  });

  it.each([
    ["Light", "light"],
    ["Dark", "dark"],
    ["System", "system"],
  ])("pressing %s sets the %s theme", (name, mode) => {
    theme.setMode.mockClear();
    render(createElement(ThemePicker));
    fireEvent.click(screen.getByRole("radio", { name }));
    expect(theme.setMode.mock.calls).toEqual([[mode]]);
  });
});
