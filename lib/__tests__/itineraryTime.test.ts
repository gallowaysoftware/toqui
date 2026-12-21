import { describe, it, expect, afterEach } from "vitest";
import { formatItemStartTime } from "../itineraryTime";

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

describe("formatItemStartTime", () => {
  it("has nothing to show without a start time", () => {
    expect(formatItemStartTime({ startTime: undefined, timezone: "America/Cancun" })).toBeNull();
  });

  it("shows the bare time to a viewer on the same clock as the place", () => {
    process.env.TZ = "America/Cancun";
    expect(formatItemStartTime(item("America/Cancun"))).toBe(wallClock(14, 10));
  });

  it("shows the place's time, with its zone named, to a viewer elsewhere", () => {
    process.env.TZ = "America/Halifax";
    const shown = formatItemStartTime(item("America/Cancun"))!;
    expect(shown).toContain(wallClock(14, 10));
    expect(shown).not.toBe(wallClock(14, 10));
    expect(shown).not.toContain(wallClock(16, 10));
  });

  it("falls back to the viewer's zone without one, or with one the runtime rejects", () => {
    process.env.TZ = "America/Halifax";
    expect(formatItemStartTime(item(""))).toBe(wallClock(16, 10));
    expect(formatItemStartTime(item("Not/AZone"))).toBe(wallClock(16, 10));
  });
});
