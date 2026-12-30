import { useMemo } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import type { QueryClient } from "@tanstack/react-query";
import { createClient } from "@connectrpc/connect";
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { useTransport } from "@/lib/transport";
import { useAuth } from "@/lib/auth";
import {
  BookingService,
  IngestBookingRequestSchema,
  ListBookingsRequestSchema,
  GetBookingRequestSchema,
  UpdateBookingRequestSchema,
  DeleteBookingRequestSchema,
} from "@gen/toqui/v1/booking_pb";
import type { Booking, BookingType } from "@gen/toqui/v1/booking_pb";

// The server sets a trip's dates from its bookings and puts each booking on
// the plan, so a booking written or removed leaves all of these stale.
function refreshTripOfBooking(queryClient: QueryClient, tripId: string) {
  for (const queryKey of [
    ["bookings", tripId],
    ["itinerary", tripId],
    ["trip", tripId],
    ["trips"],
  ]) {
    void queryClient.invalidateQueries({ queryKey });
  }
}

export function useBookings(tripId: string) {
  const transport = useTransport();
  const { accessToken } = useAuth();
  const client = useMemo(() => createClient(BookingService, transport), [transport]);

  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ["bookings", tripId],
    queryFn: async () => {
      const res = await client.listBookings(
        create(ListBookingsRequestSchema, {
          tripId,
          pagination: { pageSize: 100, pageToken: "" },
        }),
      );
      return res.bookings;
    },
    enabled: !!accessToken && !!tripId,
  });

  // hasData tells a trip with no bookings from one whose bookings were never read.
  return { bookings: data ?? [], hasData: data !== undefined, isLoading, error, refetch };
}

export function useBooking(bookingId: string) {
  const transport = useTransport();
  const { accessToken } = useAuth();
  const client = useMemo(() => createClient(BookingService, transport), [transport]);

  const { data: booking, isLoading, error } = useQuery({
    queryKey: ["booking", bookingId],
    queryFn: async () => {
      const res = await client.getBooking(create(GetBookingRequestSchema, { id: bookingId }));
      return res.booking;
    },
    enabled: !!accessToken && !!bookingId,
  });

  return { booking, isLoading, error };
}

export function useIngestBooking() {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const client = useMemo(() => createClient(BookingService, transport), [transport]);

  return useMutation({
    mutationFn: async (params: {
      tripId: string;
      type: BookingType;
      rawText: string;
      pictures?: Uint8Array[];
    }) => {
      const res = await client.ingestBooking(create(IngestBookingRequestSchema, params));
      // One for each booking the text and the pictures confirm.
      const ingested = [res, ...res.alsoIngested].map((one) => ({
        booking: one.booking,
        wasUpdated: one.wasUpdated,
        // Set without wasUpdated when the text matched a booking the server would not overwrite.
        matchedExisting: !!one.previousBookingId,
      }));
      return {
        ingested,
        conflicts: res.conflicts,
        leftOut: res.leftOut,
      };
    },
    // Of several bookings some may be stored although the call failed.
    onSettled: (_result, _error, variables) => refreshTripOfBooking(queryClient, variables.tripId),
  });
}

/** Correct a booking. A field left empty is not changed; `clear` empties one. */
export function useUpdateBooking() {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const client = useMemo(() => createClient(BookingService, transport), [transport]);

  return useMutation({
    mutationFn: async ({
      tripId: _tripId,
      ...fields
    }: MessageInitShape<typeof UpdateBookingRequestSchema> & { tripId: string }) => {
      const res = await client.updateBooking(create(UpdateBookingRequestSchema, fields));
      return res.booking;
    },
    onSuccess: (saved, { tripId }) => {
      // The page reads the list, and must not show the old booking until that is fetched again.
      queryClient.setQueryData<Booking[]>(["bookings", tripId], (listed) =>
        saved ? listed?.map((one) => (one.id === saved.id ? saved : one)) : listed,
      );
      refreshTripOfBooking(queryClient, tripId);
    },
  });
}

export function useDeleteBooking() {
  const transport = useTransport();
  const queryClient = useQueryClient();
  const client = useMemo(() => createClient(BookingService, transport), [transport]);

  return useMutation({
    mutationFn: async (params: { id: string; tripId: string }) => {
      await client.deleteBooking(create(DeleteBookingRequestSchema, { id: params.id }));
      return params;
    },
    onSuccess: (_result, variables) => refreshTripOfBooking(queryClient, variables.tripId),
  });
}
