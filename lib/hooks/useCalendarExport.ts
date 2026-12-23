import { useEffect } from "react";
import { useMutation } from "@tanstack/react-query";
import { useAuth } from "@/lib/auth";
import { downloadTripCalendar } from "@/lib/export/calendar-export";

export type CalendarExportProblem = "empty" | "failed" | null;

/**
 * The trip page's "Export Calendar" action: start it, whether it is under way,
 * and what to tell the traveler when no file was saved.
 */
export function useCalendarExport(
  trip: { id: string; title: string } | undefined,
) {
  const { accessToken, refreshTokens } = useAuth();
  const { mutate, reset, isPending, isError, data } = useMutation({
    mutationFn: () => {
      if (!trip) throw new Error("no trip to export");
      return downloadTripCalendar(trip, accessToken, refreshTokens);
    },
    // The default holds a request back while the browser says it is offline and
    // sends it on reconnect: a file saved long after the press. This fails at once.
    networkMode: "always",
  });

  const tripId = trip?.id;
  useEffect(() => reset(), [tripId, reset]);

  const problem: CalendarExportProblem = isError
    ? "failed"
    : data === "empty"
      ? "empty"
      : null;
  return { start: () => mutate(), isPending, problem };
}
