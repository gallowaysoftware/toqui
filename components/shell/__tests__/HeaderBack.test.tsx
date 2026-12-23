import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import "@/lib/i18n";

const router = { canGoBack: vi.fn(), back: vi.fn(), replace: vi.fn() };
vi.mock("expo-router", () => ({ useRouter: () => router }));
vi.mock("lucide-react-native", () => ({ ChevronLeft: () => null }));

import { HeaderBack } from "../HeaderBack";

const press = () => {
  render(createElement(HeaderBack, { fallback: "/trips/t1" as never }));
  fireEvent.click(screen.getByRole("button", { name: "Back" }));
};

beforeEach(() => vi.clearAllMocks());

describe("HeaderBack", () => {
  it("goes back when there is somewhere to go back to", () => {
    router.canGoBack.mockReturnValue(true);
    press();
    expect(router.back).toHaveBeenCalledTimes(1);
    expect(router.replace).not.toHaveBeenCalled();
  });

  it("goes to the place it was given when the screen was opened by its address", () => {
    router.canGoBack.mockReturnValue(false);
    press();
    expect(router.replace).toHaveBeenCalledWith("/trips/t1");
    expect(router.back).not.toHaveBeenCalled();
  });
});
