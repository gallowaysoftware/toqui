import type { Booking } from "@gen/toqui/v1/booking_pb";

export type TripStats = {
  /** Bookings that carry a confirmation code. */
  confirmed: number;
  /** Days of the trip with nothing planned, or null when the trip has no dates. */
  openDays: number | null;
  totalDays: number | null;
  /** Null when neither the people on the trip nor any booking says. */
  travellers: number | null;
};

/**
 * A party often travels on one account, so the head count is the larger of the
 * people on the trip and the largest booking made for it. `otherMembers` is
 * everyone on the trip but its owner, or null when that list could not be read.
 */
export function tripStats(input: {
  bookings: Pick<Booking, "confirmationCode" | "numGuests">[];
  totalDays: number | null;
  plannedDays: number;
  otherMembers: number | null;
}): TripStats {
  const { bookings, totalDays, plannedDays, otherMembers } = input;
  const largestBooking = Math.max(0, ...bookings.map((b) => b.numGuests));
  const members = otherMembers === null ? 0 : otherMembers + 1;
  return {
    confirmed: bookings.filter((b) => b.confirmationCode.trim() !== "").length,
    openDays: totalDays === null ? null : Math.max(0, totalDays - plannedDays),
    totalDays,
    travellers: Math.max(members, largestBooking) || null,
  };
}
