import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, waitFor, act } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createElement } from "react";

// ---------------------------------------------------------------------------
// Mocks
// ---------------------------------------------------------------------------

const mockAuthFetch = vi.fn();

vi.mock("@/lib/authFetch", () => ({
  authFetch: (...args: unknown[]) => mockAuthFetch(...args),
}));

vi.mock("@/lib/config", () => ({
  getConfig: () => ({ apiUrl: "http://localhost:8090" }),
}));

const mockAuth = { accessToken: "test-token" as string | null };
vi.mock("@/lib/auth", () => ({
  useAuth: () => mockAuth,
}));

import { HttpError, useCollaborators, useInviteCollaborator, useRemoveCollaborator, useAcceptInvite } from "../useCollaborators";

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function mockJsonResponse(data: unknown, ok = true, status?: number) {
  return {
    ok,
    status: status ?? (ok ? 200 : 500),
    json: () => Promise.resolve(data),
    text: () => Promise.resolve(JSON.stringify(data)),
  };
}

function createWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  });
  const wrapper = ({ children }: { children: React.ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children);
  return { wrapper, queryClient };
}

// ---------------------------------------------------------------------------
// useCollaborators
// ---------------------------------------------------------------------------

describe("useCollaborators", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockAuth.accessToken = "test-token";
  });

  it("fetches collaborators when authenticated, reading the server's field names", async () => {
    const collaborators = [
      { id: "c1", email: "alice@example.com", role: "editor", invitedAt: "2025-01-01", acceptedAt: "2025-01-03", userId: "u1" },
      { id: "c2", email: "bob@example.com", role: "viewer", invitedAt: "2025-01-02", acceptedAt: null, userId: null },
    ];
    mockAuthFetch.mockResolvedValue(
      mockJsonResponse({
        collaborators: [
          { id: "c1", email: "alice@example.com", role: "editor", invited_at: "2025-01-01", accepted_at: "2025-01-03", user_id: "u1" },
          { id: "c2", email: "bob@example.com", role: "viewer", invited_at: "2025-01-02" },
        ],
      }),
    );
    const { wrapper } = createWrapper();

    const { result } = renderHook(() => useCollaborators("trip-1"), { wrapper });

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.collaborators).toEqual(collaborators);
    expect(result.current.isError).toBe(false);
  });

  it("calls the correct API endpoint", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse({ collaborators: [] }));
    const { wrapper } = createWrapper();

    renderHook(() => useCollaborators("trip-42"), { wrapper });

    await waitFor(() => {
      expect(mockAuthFetch).toHaveBeenCalledWith(
        "http://localhost:8090/api/trips/trip-42/collaborators",
        "test-token",
      );
    });
  });

  it("does NOT fetch when accessToken is null", async () => {
    mockAuth.accessToken = null;
    const { wrapper } = createWrapper();

    renderHook(() => useCollaborators("trip-1"), { wrapper });

    await new Promise((r) => setTimeout(r, 50));
    expect(mockAuthFetch).not.toHaveBeenCalled();
  });

  it("does NOT fetch when tripId is empty", async () => {
    const { wrapper } = createWrapper();

    renderHook(() => useCollaborators(""), { wrapper });

    await new Promise((r) => setTimeout(r, 50));
    expect(mockAuthFetch).not.toHaveBeenCalled();
  });

  it("returns empty array as default", () => {
    mockAuth.accessToken = null;
    const { wrapper } = createWrapper();
    const { result } = renderHook(() => useCollaborators("trip-1"), { wrapper });
    expect(result.current.collaborators).toEqual([]);
  });

  it("sets isError when API returns non-ok response", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse(null, false));
    const { wrapper } = createWrapper();

    const { result } = renderHook(() => useCollaborators("trip-1"), { wrapper });

    // One retry, a second apart.
    await waitFor(() => expect(result.current.isError).toBe(true), { timeout: 4000 });
    expect(result.current.isForbidden).toBe(false);
    expect(result.current.hasData).toBe(false);
    expect(mockAuthFetch).toHaveBeenCalledTimes(2);
  });

  it("tells a refusal to show the list (a viewer) from a failure", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse("access denied", false, 403));
    const { wrapper } = createWrapper();

    const { result } = renderHook(() => useCollaborators("trip-1"), { wrapper });

    await waitFor(() => expect(result.current.isForbidden).toBe(true));
    expect(mockAuthFetch).toHaveBeenCalledTimes(1);
  });
});

// ---------------------------------------------------------------------------
// useInviteCollaborator
// ---------------------------------------------------------------------------

describe("useInviteCollaborator", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockAuth.accessToken = "test-token";
  });

  it("calls the correct API endpoint and parses email_sent=true response", async () => {
    mockAuthFetch.mockResolvedValue(
      mockJsonResponse({
        id: "c3",
        email: "carol@example.com",
        role: "viewer",
        invited_at: "2025-02-01",
        email_sent: true,
      }),
    );
    const { wrapper } = createWrapper();

    const { result } = renderHook(() => useInviteCollaborator(), { wrapper });

    let returned: Awaited<ReturnType<typeof result.current.mutateAsync>> | undefined;
    await act(async () => {
      returned = await result.current.mutateAsync({
        tripId: "trip-1",
        email: "carol@example.com",
        role: "viewer",
      });
    });

    expect(returned?.collaborator).toEqual({
      id: "c3",
      email: "carol@example.com",
      role: "viewer",
      invitedAt: "2025-02-01",
      acceptedAt: null,
      userId: null,
    });
    expect(returned?.emailSent).toBe(true);
    expect(returned?.acceptUrl).toBeUndefined();

    expect(mockAuthFetch).toHaveBeenCalledWith(
      "http://localhost:8090/api/trips/trip-1/invite",
      "test-token",
      {
        method: "POST",
        body: JSON.stringify({ email: "carol@example.com", role: "viewer" }),
      },
    );
  });

  it("surfaces email_sent=false with accept_url when delivery fails", async () => {
    mockAuthFetch.mockResolvedValue(
      mockJsonResponse({
        id: "c4",
        email: "dave@example.com",
        role: "editor",
        invited_at: "2025-02-02",
        email_sent: false,
        accept_url: "https://app.toqui.travel/trips/invite?token=abc123",
      }),
    );
    const { wrapper } = createWrapper();

    const { result } = renderHook(() => useInviteCollaborator(), { wrapper });

    let returned: Awaited<ReturnType<typeof result.current.mutateAsync>> | undefined;
    await act(async () => {
      returned = await result.current.mutateAsync({
        tripId: "trip-1",
        email: "dave@example.com",
        role: "editor",
      });
    });

    expect(returned?.emailSent).toBe(false);
    expect(returned?.acceptUrl).toBe("https://app.toqui.travel/trips/invite?token=abc123");
  });

  it("throws when API returns non-ok response", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse("User already invited", false, 409));
    const { wrapper } = createWrapper();

    const { result } = renderHook(() => useInviteCollaborator(), { wrapper });

    await expect(
      act(async () => {
        await result.current.mutateAsync({
          tripId: "trip-1",
          email: "bob@example.com",
          role: "editor",
        });
      }),
    ).rejects.toThrow();
  });
});

// ---------------------------------------------------------------------------
// useRemoveCollaborator
// ---------------------------------------------------------------------------

describe("useRemoveCollaborator", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockAuth.accessToken = "test-token";
  });

  it("calls the correct DELETE endpoint", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse({}, true));
    const { wrapper } = createWrapper();

    const { result } = renderHook(() => useRemoveCollaborator(), { wrapper });

    await act(async () => {
      await result.current.mutateAsync({ tripId: "trip-1", email: "bob@example.com" });
    });

    expect(mockAuthFetch).toHaveBeenCalledWith(
      "http://localhost:8090/api/trips/trip-1/collaborators/bob%40example.com",
      "test-token",
      { method: "DELETE" },
    );
  });

  it("refreshes the collaborators and the trip, whose dates the server sets again", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse({}, true));
    const { wrapper, queryClient } = createWrapper();
    const invalidateSpy = vi.spyOn(queryClient, "invalidateQueries");

    const { result } = renderHook(() => useRemoveCollaborator(), { wrapper });

    await act(async () => {
      await result.current.mutateAsync({ tripId: "trip-1", email: "bob@example.com" });
    });

    expect(invalidateSpy.mock.calls.map(([arg]) => arg?.queryKey)).toEqual([
      ["collaborators", "trip-1"],
      ["trip", "trip-1"],
      ["trips"],
      ["itinerary", "trip-1"],
      ["bookings", "trip-1"],
    ]);
  });

  it("throws when API returns non-ok response", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse(null, false));
    const { wrapper, queryClient } = createWrapper();
    const invalidateSpy = vi.spyOn(queryClient, "invalidateQueries");

    const { result } = renderHook(() => useRemoveCollaborator(), { wrapper });

    await expect(
      act(async () => {
        await result.current.mutateAsync({ tripId: "trip-1", email: "bob@example.com" });
      }),
    ).rejects.toThrow("Failed to remove collaborator");
    expect(invalidateSpy).not.toHaveBeenCalled();
  });
});

// ---------------------------------------------------------------------------
// useAcceptInvite
// ---------------------------------------------------------------------------

describe("a refused invite", () => {
  it("carries the status and the server's sentence without its trailing newline", async () => {
    mockAuth.accessToken = "test-token";
    mockAuthFetch.mockResolvedValue({
      ok: false,
      status: 409,
      text: () => Promise.resolve("this email has already been invited to this trip\n"),
    });
    const { wrapper } = createWrapper();
    const { result } = renderHook(() => useInviteCollaborator(), { wrapper });

    const refused = await result.current
      .mutateAsync({ tripId: "trip-1", email: "bob@example.com", role: "editor" })
      .catch((err: unknown) => err);

    expect(refused).toBeInstanceOf(HttpError);
    expect((refused as HttpError).status).toBe(409);
    expect((refused as HttpError).message).toBe("this email has already been invited to this trip");
  });
});

describe("useAcceptInvite", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockAuth.accessToken = "test-token";
  });

  it("calls the correct endpoint and returns trip data", async () => {
    // The shape HandleAcceptInvite writes.
    mockAuthFetch.mockResolvedValue(
      mockJsonResponse({ trip_id: "t1", title: "Paris Trip", description: "Fun!", status: "planning", role: "editor" }),
    );
    const tripData = { trip: { id: "t1", title: "Paris Trip", description: "Fun!" } };

    const { result } = renderHook(() => useAcceptInvite());

    let response: unknown;
    await act(async () => {
      response = await result.current.acceptInvite("abc-token");
    });

    expect(response).toEqual(tripData);
    expect(mockAuthFetch).toHaveBeenCalledWith(
      "http://localhost:8090/api/trips/accept-invite",
      "test-token",
      {
        method: "POST",
        body: JSON.stringify({ token: "abc-token" }),
      },
    );
  });

  it("throws 'expired' error for 410 status", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse("Gone", false, 410));

    const { result } = renderHook(() => useAcceptInvite());

    await expect(
      act(async () => {
        await result.current.acceptInvite("expired-token");
      }),
    ).rejects.toThrow("expired");
  });

  it("throws 'already_accepted' error for 409 status", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse("Conflict", false, 409));

    const { result } = renderHook(() => useAcceptInvite());

    await expect(
      act(async () => {
        await result.current.acceptInvite("used-token");
      }),
    ).rejects.toThrow("already_accepted");
  });

  it.each([
    [403, "wrong_account"],
    [404, "not_found"],
  ])("names a %i refusal %s", async (status, reason) => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse("no", false, status));

    const { result } = renderHook(() => useAcceptInvite());

    await expect(
      act(async () => {
        await result.current.acceptInvite("some-token");
      }),
    ).rejects.toThrow(reason);
  });

  it("throws generic error for other failures", async () => {
    mockAuthFetch.mockResolvedValue(mockJsonResponse("Server Error", false, 500));

    const { result } = renderHook(() => useAcceptInvite());

    await expect(
      act(async () => {
        await result.current.acceptInvite("bad-token");
      }),
    ).rejects.toThrow();
  });
});
