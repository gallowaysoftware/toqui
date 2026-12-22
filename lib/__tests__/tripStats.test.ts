import { describe, it, expect } from "vitest";
import { tripStats } from "@/lib/tripStats";

const booking = (confirmationCode: string, numGuests = 0) => ({
  confirmationCode,
  numGuests,
});
const base = { bookings: [], totalDays: 3, plannedDays: 0, otherMembers: 0 };

describe("tripStats", () => {
  it("counts confirmed bookings, open days and the party", () => {
    const stats = tripStats({
      bookings: [booking("ABC123", 2), booking("", 1), booking("  ")],
      totalDays: 9,
      plannedDays: 4,
      otherMembers: 0,
    });
    expect(stats).toEqual({
      confirmed: 1,
      openDays: 5,
      totalDays: 9,
      travellers: 2,
    });
  });

  it("counts the owner with the people they invited", () => {
    expect(tripStats({ ...base, otherMembers: 1 }).travellers).toBe(2);
    expect(tripStats({ ...base, otherMembers: 0 }).travellers).toBe(1);
  });

  it("goes by the members when they outnumber any booking", () => {
    expect(
      tripStats({ ...base, bookings: [booking("X", 2)], otherMembers: 3 })
        .travellers,
    ).toBe(4);
  });

  it("goes by the bookings when the members could not be read, and admits it when there are none", () => {
    expect(
      tripStats({ ...base, bookings: [booking("X", 2)], otherMembers: null })
        .travellers,
    ).toBe(2);
    expect(tripStats({ ...base, otherMembers: null }).travellers).toBeNull();
  });

  it("never reports fewer than zero open days, and none for a trip without dates", () => {
    expect(tripStats({ ...base, plannedDays: 5 }).openDays).toBe(0);
    expect(tripStats({ ...base, totalDays: null }).openDays).toBeNull();
  });
});
