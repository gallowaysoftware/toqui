import { describe, expect, it } from "vitest";
import { formatPrice, parsePrice, priceText } from "../money";

describe("a stored price", () => {
  it.each([
    [123450n, "CAD", "CA$1,234.50", "1234.50"],
    [12000n, "JPY", "¥12,000", "12000"],
    [4550n, "", "$45.50", "45.50"],
    [4550n, "??", "45.50 ??", "45.50"],
    [12500n, "HUF", "HUF 125.00", "125.00"],
  ])("%s of %s", (cents, currency, shown, typed) => {
    expect(formatPrice(cents, currency, "en-US").replace(/\u00a0/g, " ")).toBe(
      shown,
    );
    expect(priceText(cents, currency)).toBe(typed);
    expect(parsePrice(typed, currency)).toBe(cents);
  });

  it("is typed empty when there is none", () =>
    expect(priceText(0n, "CAD")).toBe(""));
});

describe("a typed price", () => {
  it.each([
    ["45", 4500n],
    ["45.5", 4550n],
    ["45,50", 4550n],
    ["1,234.50", 123450n],
    ["1.234,50", 123450n],
    ["1 234,50", 123450n],
    ["1'234.50", 123450n],
    ["1,234", 123400n],
    ["1.234.567", 123456700n],
    ["0", null],
    ["-5", null],
    ["12.3456", null],
    ["1.2.3", null],
    ["12,34.5", null],
    ["1,234,50", null],
    ["1,234.567", null],
    ["five", null],
  ])("%s", (typed, cents) => expect(parsePrice(typed, "CAD")).toBe(cents));

  it("has no fraction in a currency without one", () => {
    expect(parsePrice("12,000", "JPY")).toBe(12000n);
    expect(parsePrice("12.5", "JPY")).toBeNull();
  });
});
