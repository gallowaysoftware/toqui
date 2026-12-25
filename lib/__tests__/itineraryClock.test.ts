import { describe, it, expect, vi } from "vitest";
import { itemClock } from "@/lib/itineraryTime";

const at = (iso: string) =>
  ({ seconds: BigInt(Date.parse(iso) / 1000), nanos: 0 }) as never;

describe("itemClock", () => {
  it("reads the time on the clock of the place, in 24 hours, and names its zone", () => {
    const clock = itemClock({
      startTime: at("2027-03-28T19:10:00Z"),
      timezone: "America/Cancun",
    });
    expect(clock).toEqual({ time: "14:10", zone: "EST" });
  });

  it("finds the zone's abbreviation whichever side of the Atlantic knows it", () => {
    expect(
      itemClock({
        startTime: at("2027-03-20T08:00:00Z"),
        timezone: "America/Halifax",
      })?.zone,
    ).toBe("ADT");
    expect(
      itemClock({
        startTime: at("2027-01-10T08:00:00Z"),
        timezone: "Europe/Lisbon",
      })?.zone,
    ).toBe("WET");
    expect(
      itemClock({
        startTime: at("2027-07-10T08:00:00Z"),
        timezone: "Europe/Paris",
      })?.zone,
    ).toBe("CEST");
  });

  it("settles for an offset where no abbreviation exists", () => {
    expect(
      itemClock({
        startTime: at("2027-07-10T08:00:00Z"),
        timezone: "Etc/GMT-4",
      })?.zone,
    ).toBe("GMT+4");
  });

  it("keeps midnight as 00, not 24", () => {
    expect(
      itemClock({
        startTime: at("2027-03-21T06:00:00Z"),
        timezone: "America/Mexico_City",
      })?.time,
    ).toBe("00:00");
  });

  it("claims no zone when the item names none or names one the runtime lacks", () => {
    expect(
      itemClock({ startTime: at("2027-03-28T19:10:00Z"), timezone: "" })?.zone,
    ).toBeNull();
    const unknown = itemClock({
      startTime: at("2027-03-28T19:10:00Z"),
      timezone: "Mars/Olympus",
    });
    expect(unknown?.zone).toBeNull();
    expect(unknown?.time).toMatch(/^\d{2}:\d{2}$/);
  });

  it("names the zone in English whatever language the device is in", () => {
    const RealFormat = Intl.DateTimeFormat;
    const french = vi
      .spyOn(Intl, "DateTimeFormat")
      .mockImplementation(function (
        locale?: string,
        options?: Intl.DateTimeFormatOptions,
      ) {
        return new RealFormat(locale ?? "fr-FR", options);
      } as never);
    try {
      expect(
        itemClock({
          startTime: at("2027-03-20T20:00:00Z"),
          timezone: "America/Mexico_City",
        }),
      ).toEqual({
        time: "14:00",
        zone: "CST",
      });
      // No English locale has a name for this zone; the offset must be an English one too.
      expect(
        itemClock({
          startTime: at("2027-03-20T20:00:00Z"),
          timezone: "America/Sao_Paulo",
        })?.zone,
      ).toBe("GMT-3");
    } finally {
      french.mockRestore();
    }
  });

  it("reads the viewer's own clock without a zone to go on", () => {
    const start = new Date(2027, 2, 20, 7, 5);
    expect(
      itemClock({ startTime: at(start.toISOString()), timezone: "" }),
    ).toEqual({ time: "07:05", zone: null });
  });

  it("is nothing for an item with no start", () => {
    expect(
      itemClock({ startTime: undefined, timezone: "America/Cancun" }),
    ).toBeNull();
  });

  it("shows a planned item's own times and claims no zone for them", () => {
    const tea = { startTime: undefined, timezone: "", localStartTime: "15:00" };
    expect(itemClock(tea)).toEqual({ time: "15:00", zone: null });
    expect(itemClock({ ...tea, localEndTime: "16:30" })).toEqual({
      time: "15:00",
      end: "16:30",
      zone: null,
    });
    expect(itemClock({ ...tea, localStartTime: "3pm" })).toBeNull();
  });
});
