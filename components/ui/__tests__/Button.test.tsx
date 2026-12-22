import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { Button } from "@/components/ui/Button";

describe("Button", () => {
  it("calls back when pressed", () => {
    const onPress = vi.fn();
    render(createElement(Button, { label: "Open trip", onPress }));
    fireEvent.click(screen.getByRole("button", { name: "Open trip" }));
    expect(onPress).toHaveBeenCalledTimes(1);
  });

  it("does nothing while disabled, and says so", () => {
    const onPress = vi.fn();
    render(
      createElement(Button, { label: "Open trip", onPress, disabled: true }),
    );
    const button = screen.getByRole("button", { name: "Open trip" });
    fireEvent.click(button);
    expect(onPress).not.toHaveBeenCalled();
    expect(button.getAttribute("aria-disabled")).toBe("true");
  });

  it("takes a spoken name that differs from its face", () => {
    render(
      createElement(Button, {
        label: "Open trip",
        accessibilityLabel: "Open trip: Mexico",
        onPress: () => {},
      }),
    );
    expect(
      screen.getByRole("button", { name: "Open trip: Mexico" }),
    ).toBeTruthy();
  });

  it("hands its icon the colour of its label, which follows the fill", () => {
    const onAccent = vi.fn((_colour: string) => null);
    const onPage = vi.fn((_colour: string) => null);
    render(
      createElement(Button, {
        label: "New trip",
        onPress: () => {},
        icon: onAccent,
      }),
    );
    render(
      createElement(Button, {
        label: "Plan",
        variant: "outline",
        onPress: () => {},
        icon: onPage,
      }),
    );
    const colourOf = (label: string) => screen.getByText(label).style.color;
    const rgb = (hex: string) =>
      `rgb(${[1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)).join(", ")})`;
    expect(rgb(onAccent.mock.calls[0][0])).toBe(colourOf("New trip"));
    expect(rgb(onPage.mock.calls[0][0])).toBe(colourOf("Plan"));
    expect(onAccent.mock.calls[0][0]).not.toBe(onPage.mock.calls[0][0]);
  });

  it("draws what cannot be undone in the error colour, label and border", () => {
    render(
      createElement(Button, {
        label: "Delete my account",
        variant: "danger",
        onPress: () => {},
      }),
    );
    const button = screen.getByRole("button", { name: "Delete my account" });
    const label = screen.getByText("Delete my account").style.color;
    expect(label).toBe("rgb(179, 38, 30)");
    expect(button.style.borderTopColor).toBe(label);
  });
});
