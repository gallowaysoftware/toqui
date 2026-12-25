import { describe, it, expect, afterEach } from "vitest";
import { formatItemTime } from "../itineraryTime";

const clock = { hour: "2-digit", minute: "2-digit" } as const;

// 2027-03-28T19:10:00Z is 14:10 in Cancún, which keeps UTC-5 all year.
const instant = Date.UTC(2027, 2, 28, 19, 10);
const item = (timezone: string) => ({ startTime: { seconds: BigInt(instant / 1000), nanos: 0 } as never, timezone });

// A wall clock rendered the way the runtime's locale writes it.
const wallClock = (hour: number, minute: number) =>
  new Date(Date.UTC(2027, 2, 28, hour, minute)).toLocaleTimeString([], { ...clock, timeZone: "UTC" });

// Setting process.env.TZ re-zones the runtime only in a process pool (the
// vitest default here); a worker thread gets a copy of the environment.
const originalTZ = process.env.TZ;
afterEach(() => {
  if (originalTZ === undefined) delete process.env.TZ;
  else process.env.TZ = originalTZ;
});

describe("formatItemTime", () => {
  it("has nothing to show without a start time", () => {
    expect(formatItemTime({ startTime: undefined, timezone: "America/Cancun" })).toBeNull();
  });

  it("shows the bare time to a viewer on the same clock as the place", () => {
    process.env.TZ = "America/Cancun";
    expect(formatItemTime(item("America/Cancun"))).toBe(wallClock(14, 10));
  });

  it("shows the place's time, with its zone named, to a viewer elsewhere", () => {
    process.env.TZ = "America/Halifax";
    const shown = formatItemTime(item("America/Cancun"))!;
    expect(shown).toContain(wallClock(14, 10));
    expect(shown).not.toBe(wallClock(14, 10));
    expect(shown).not.toContain(wallClock(16, 10));
  });

  it("falls back to the viewer's zone without one, or with one the runtime rejects", () => {
    process.env.TZ = "America/Halifax";
    expect(formatItemTime(item(""))).toBe(wallClock(16, 10));
    expect(formatItemTime(item("Not/AZone"))).toBe(wallClock(16, 10));
  });

  it("writes a planned item's times as given, wherever the viewer is", () => {
    for (const zone of ["Pacific/Auckland", "America/St_Johns", "UTC"]) {
      process.env.TZ = zone;
      const tea = { startTime: undefined, timezone: "", localStartTime: "15:00" };
      expect(formatItemTime(tea)).toBe(wallClock(15, 0));
      expect(formatItemTime({ ...tea, localEndTime: "00:30" })).toBe(
        `${wallClock(15, 0)} – ${wallClock(0, 30)}`,
      );
    }
  });

  it("shows nothing for a time it cannot read", () => {
    expect(formatItemTime({ startTime: undefined, timezone: "", localStartTime: "25:00" })).toBeNull();
  });
});
