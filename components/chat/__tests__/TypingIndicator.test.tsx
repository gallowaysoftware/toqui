import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { TypingIndicator } from "../TypingIndicator";
import "@/lib/i18n";

// ---------------------------------------------------------------------------
// Mocks
// ---------------------------------------------------------------------------

vi.mock("@/lib/theme", () => ({
  useTheme: () => ({
    colors: {
      textSecondary: "#4b5563",
      textTertiary: "#5f6673",
    },
  }),
}));

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe("TypingIndicator", () => {
  it("renders without crashing", () => {
    const { container } = render(<TypingIndicator />);
    expect(container.firstChild).not.toBeNull();
  });

  it("shows only the dots while the assistant is thinking", () => {
    const { container } = render(<TypingIndicator />);
    expect(screen.queryByText("Thinking")).toBeNull();
    expect(container.querySelector('[aria-label="Thinking"]')).not.toBeNull();
  });

  it("says what the assistant is doing, not the name of the tool", () => {
    const { container } = render(
      <TypingIndicator toolName="create_itinerary_items" />,
    );
    expect(screen.getByText("Updating your plan")).toBeInTheDocument();
    expect(screen.queryByText(/create_itinerary_items/)).toBeNull();
    expect(
      container.querySelector('[aria-label="Updating your plan"]'),
    ).not.toBeNull();
  });

  it.each([
    ["web_search", "Searching the web"],
    ["place_lookup", "Looking up places"],
    ["createItineraryItems", "Updating your plan"],
    ["move_itinerary_items", "Updating your plan"],
    ["edit_itinerary_items", "Updating your plan"],
    ["delete_itinerary_items", "Updating your plan"],
    ["web-search", "Searching the web"],
    ["nearby_places", "Looking up places"],
    ["get_weather", "Checking the weather"],
    ["currency_convert", "Converting currency"],
    ["suggest_expert", "Finding the right expert"],
    ["update_trip", "Updating your trip"],
  ])("describes %s as %s", (tool, words) => {
    render(<TypingIndicator toolName={tool} />);
    expect(screen.getByText(words)).toBeInTheDocument();
  });

  it.each(["search_flights", "constructor"])(
    "has words for %s, a tool it has never heard of",
    (tool) => {
      render(<TypingIndicator toolName={tool} />);
      expect(screen.getByText("Working on it")).toBeInTheDocument();
    },
  );

  it("treats a null tool as thinking", () => {
    const { container } = render(<TypingIndicator toolName={null} />);
    expect(container.querySelector('[aria-label="Thinking"]')).not.toBeNull();
  });
});
