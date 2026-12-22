import { describe, it, expect, vi } from "vitest";

vi.mock("expo-font", () => ({
  FontDisplay: { SWAP: "swap" },
  useFonts: () => [true, null],
}));

import { fonts } from "@/lib/design";
import { FACES } from "@/lib/fonts";

describe("font faces", () => {
  it("loads a file for every family the design names, and no others", () => {
    const named = Object.values(fonts).map((family) => family.split(",")[0]);
    expect(Object.keys(FACES).sort()).toEqual([...named].sort());
  });
});
