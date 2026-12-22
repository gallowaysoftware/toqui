import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { createElement } from "react";
import { SettingsLink, SettingsSection } from "../SettingsSection";

vi.mock("lucide-react-native", () => ({ ChevronRight: () => null }));

describe("SettingsSection", () => {
  it("is a second-level heading over its description and controls", () => {
    render(
      createElement(SettingsSection, {
        title: "Your data",
        description: "A copy of everything.",
        children: createElement("button", null, "Export"),
      }),
    );
    expect(
      screen.getByRole("heading", { level: 2, name: "Your data" }),
    ).toBeInTheDocument();
    expect(screen.getByText("A copy of everything.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Export" })).toBeInTheDocument();
  });
});

describe("a dangerous SettingsSection", () => {
  it("draws its heading and border in the error colour", () => {
    render(
      createElement(SettingsSection, {
        title: "Delete account",
        danger: true,
        testID: "card",
        children: null,
      }),
    );
    const error = "rgb(179, 38, 30)";
    expect(screen.getByRole("heading").style.color).toBe(error);
    expect(screen.getByTestId("card").style.borderTopColor).toBe(error);
  });
});

describe("SettingsLink", () => {
  it("is a link named by its label", () => {
    const onPress = vi.fn();
    render(createElement(SettingsLink, { label: "Privacy policy", onPress }));
    fireEvent.click(screen.getByRole("link", { name: "Privacy policy" }));
    expect(onPress).toHaveBeenCalledTimes(1);
  });
});
