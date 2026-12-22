import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { createElement } from "react";
import { Notice } from "@/components/ui/Notice";

vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
}));

describe("Notice", () => {
  it.each([
    ["error", "assertive"],
    ["success", "polite"],
    ["warning", "polite"],
  ] as const)("announces a %s notice as %s", (tone, live) => {
    render(createElement(Notice, { tone, message: "Saved", testID: "n" }));
    const message = screen.getByRole(tone === "error" ? "alert" : "status");
    expect(message).toHaveTextContent("Saved");
    expect(message.getAttribute("aria-live")).toBe(live);
    expect(screen.getByTestId("n")).toContainElement(message);
  });

  it("shows what it is given under its message", () => {
    render(
      createElement(
        Notice,
        { tone: "warning", message: "Not sent", testID: "n" },
        createElement("button", null, "Copy link"),
      ),
    );
    const button = screen.getByRole("button", { name: "Copy link" });
    expect(screen.getByTestId("n")).toContainElement(button);
    expect(screen.getByRole("status")).not.toContainElement(button);
  });
});
