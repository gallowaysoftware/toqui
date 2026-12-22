import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";
import { StartTripCard } from "@/components/trips/StartTripCard";

describe("StartTripCard", () => {
  it("hands over the place typed, trimmed", () => {
    const onStart = vi.fn();
    render(createElement(StartTripCard, { onStart }));
    fireEvent.change(screen.getByLabelText("Where to next?"), {
      target: { value: "  Lisbon " },
    });
    fireEvent.click(screen.getByRole("button", { name: "Start planning" }));
    expect(onStart).toHaveBeenCalledWith("Lisbon");
  });

  it("starts with nothing typed too", () => {
    const onStart = vi.fn();
    render(createElement(StartTripCard, { onStart }));
    fireEvent.click(screen.getByRole("button", { name: "Start planning" }));
    expect(onStart).toHaveBeenCalledWith("");
  });
});
