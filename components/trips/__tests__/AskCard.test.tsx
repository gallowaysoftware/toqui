import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";

vi.mock("lucide-react-native", () => ({ MessageCircle: () => null }));

import { AskCard } from "@/components/trips/AskCard";

describe("AskCard", () => {
  it("hands over the question that was picked, or none for the plain way in", () => {
    const onAsk = vi.fn();
    render(
      createElement(AskCard, {
        note: "5 days of this trip are still open.",
        prompts: [
          {
            label: "Ideas for Sun, Mar 21",
            prompt: "Suggest things to do on day 2.",
          },
        ],
        onAsk,
      }),
    );
    expect(
      screen.getByRole("heading", { level: 2, name: "Ask about this trip" }),
    ).toBeTruthy();
    expect(
      screen.getByText("5 days of this trip are still open."),
    ).toBeTruthy();

    fireEvent.click(
      screen.getByRole("button", { name: "Ideas for Sun, Mar 21" }),
    );
    expect(onAsk).toHaveBeenLastCalledWith("Suggest things to do on day 2.");
    fireEvent.click(screen.getByRole("button", { name: "Open the chat" }));
    expect(onAsk).toHaveBeenLastCalledWith();
  });
});
