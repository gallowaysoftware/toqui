import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { IconButton } from "@/components/ui/IconButton";

const icon = (_colour: string) => null;

describe("IconButton", () => {
  it("is named by its label and calls back when pressed", () => {
    const onPress = vi.fn();
    render(createElement(IconButton, { label: "Share", icon, onPress }));
    fireEvent.click(screen.getByRole("button", { name: "Share" }));
    expect(onPress).toHaveBeenCalledTimes(1);
  });

  it("does nothing while disabled, and says so", () => {
    const onPress = vi.fn();
    render(
      createElement(IconButton, {
        label: "Share",
        icon,
        onPress,
        disabled: true,
      }),
    );
    const button = screen.getByRole("button", { name: "Share" });
    fireEvent.click(button);
    expect(onPress).not.toHaveBeenCalled();
    expect(button.getAttribute("aria-disabled")).toBe("true");
  });
});
