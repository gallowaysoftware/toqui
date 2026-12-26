import { useCallback } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useAuth } from "@/lib/auth";
import { authFetch } from "@/lib/authFetch";
import { getConfig } from "@/lib/config";

export interface Collaborator {
  id: string;
  email: string;
  role: "owner" | "editor" | "viewer";
  invitedAt: string;
  acceptedAt: string | null;
  userId: string | null;
}

export interface AcceptInviteResult {
  trip: {
    id: string;
    title: string;
    description: string;
  };
}

/** A refusal from the REST API, with the status that says which kind. */
export class HttpError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

// http.Error ends its text with a newline.
async function refusal(res: Response, fallback: string): Promise<HttpError> {
  const body = (await res.text().catch(() => "")).trim();
  return new HttpError(body || fallback, res.status);
}

function isForbidden(error: unknown): boolean {
  return error instanceof HttpError && error.status === 403;
}

export function useCollaborators(tripId: string) {
  const { accessToken } = useAuth();

  const { data, isLoading, error, isError, refetch } = useQuery<Collaborator[]>({
    queryKey: ["collaborators", tripId, accessToken],
    queryFn: async () => {
      const res = await authFetch(
        `${getConfig().apiUrl}/api/trips/${tripId}/collaborators`,
        accessToken,
      );
      if (!res.ok) {
        throw new HttpError(
          `Failed to fetch collaborators: ${res.status}`,
          res.status,
        );
      }
      // The server writes snake_case and leaves out what is unset.
      const json = (await res.json()) as {
        collaborators: {
          id: string;
          email: string;
          role: Collaborator["role"];
          invited_at: string;
          accepted_at?: string;
          user_id?: string;
        }[];
      };
      return json.collaborators.map((c) => ({
        id: c.id,
        email: c.email,
        role: c.role,
        invitedAt: c.invited_at,
        acceptedAt: c.accepted_at ?? null,
        userId: c.user_id ?? null,
      }));
    },
    enabled: !!accessToken && !!tripId,
    // The app's one retry, except for a viewer's refusal, which asking again will not change.
    retry: (failures, err) => !isForbidden(err) && failures < 1,
  });

  return {
    collaborators: data ?? [],
    /** A list has been read, even if a later refetch failed. */
    hasData: data !== undefined,
    isLoading,
    error,
    isError,
    /** The server shows the list to the owner and editors only; a viewer is refused. */
    isForbidden: isForbidden(error),
    refetch,
  };
}

export interface InviteResult {
  collaborator: Collaborator;
  /**
   * Whether the backend successfully delivered the invite email. When false,
   * `acceptUrl` is set so the inviter can share the link manually as a
   * fallback (e.g. Resend rejected the send because the sender domain isn't
   * verified, or no email service is configured).
   */
  emailSent: boolean;
  acceptUrl?: string;
}

export function useInviteCollaborator() {
  const { accessToken } = useAuth();
  const queryClient = useQueryClient();

  return useMutation<InviteResult, Error, { tripId: string; email: string; role: "editor" | "viewer" }>({
    mutationFn: async ({ tripId, email, role }) => {
      const res = await authFetch(
        `${getConfig().apiUrl}/api/trips/${tripId}/invite`,
        accessToken,
        {
          method: "POST",
          body: JSON.stringify({ email, role }),
        },
      );
      if (!res.ok) {
        throw await refusal(res, `Failed to invite collaborator: ${res.status}`);
      }
      const json = (await res.json()) as {
        id: string;
        email: string;
        role: "owner" | "editor" | "viewer";
        invited_at: string;
        email_sent?: boolean;
        accept_url?: string;
      };
      return {
        collaborator: {
          id: json.id,
          email: json.email,
          role: json.role,
          invitedAt: json.invited_at,
          acceptedAt: null,
          userId: null,
        },
        emailSent: json.email_sent ?? true,
        acceptUrl: json.accept_url,
      };
    },
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({ queryKey: ["collaborators", variables.tripId] });
    },
  });
}

export function useRemoveCollaborator() {
  const { accessToken } = useAuth();
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: async ({ tripId, email }: { tripId: string; email: string }) => {
      const res = await authFetch(
        `${getConfig().apiUrl}/api/trips/${tripId}/collaborators/${encodeURIComponent(email)}`,
        accessToken,
        { method: "DELETE" },
      );
      if (!res.ok) {
        throw new Error(`Failed to remove collaborator: ${res.status}`);
      }
    },
    onSuccess: (_data, { tripId }) => {
      // Their bookings leave the trip and its plan, and the server sets its dates again.
      for (const queryKey of [
        ["collaborators", tripId],
        ["trip", tripId],
        ["trips"],
        ["itinerary", tripId],
        ["bookings", tripId],
      ]) {
        void queryClient.invalidateQueries({ queryKey });
      }
    },
  });
}

export function useAcceptInvite() {
  const { accessToken } = useAuth();

  const acceptInvite = useCallback(
    async (token: string): Promise<AcceptInviteResult> => {
      const res = await authFetch(
        `${getConfig().apiUrl}/api/trips/accept-invite`,
        accessToken,
        {
          method: "POST",
          body: JSON.stringify({ token }),
        },
      );
      if (!res.ok) {
        if (res.status === 410) throw new Error("expired");
        if (res.status === 409) throw new Error("already_accepted");
        if (res.status === 403) throw new Error("wrong_account");
        if (res.status === 404) throw new Error("not_found");
        throw await refusal(res, `Failed to accept invite: ${res.status}`);
      }
      const json = (await res.json()) as {
        trip_id: string;
        title: string;
        description?: string;
      };
      return {
        trip: {
          id: json.trip_id,
          title: json.title,
          description: json.description ?? "",
        },
      };
    },
    [accessToken],
  );

  return { acceptInvite };
}
