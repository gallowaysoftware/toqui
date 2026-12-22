import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { createElement } from "react";
import { Chip } from "../Chip";

describe("Chip", () => {
  it("is a button named by its label, with its icon in a muted colour", () => {
    const onPress = vi.fn();
    const icon = vi.fn(() => null);
    render(createElement(Chip, { label: "What's nearby?", onPress, icon }));
    fireEvent.click(screen.getByRole("button", { name: "What's nearby?" }));
    expect(onPress).toHaveBeenCalledTimes(1);
    expect(icon).toHaveBeenCalledWith(expect.stringMatching(/^#/));
  });
});
