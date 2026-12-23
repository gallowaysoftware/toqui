import { useRef, useState } from "react";
import { Platform, Share } from "react-native";
import * as Clipboard from "expo-clipboard";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { useAuth } from "@/lib/auth";
import { authFetch } from "@/lib/authFetch";
import { getConfig, getPublicUrl } from "@/lib/config";
import { alertNotice, confirmDestructive } from "@/lib/confirm";
import { HttpError } from "@/lib/hooks/useCollaborators";

/** A trip's public link, or null while it has none. */
export type TripSharing = { link: string | null };

const sharingKey = (tripId: string, accessToken: string | null) =>
  ["trip-sharing", tripId, accessToken] as const;

const linkFor = (token: string) => getPublicUrl(`/shared/${token}`);

// The library's default holds a request back while the browser says it is
// offline and sends it on reconnect: a link made, or a question asked, long
// after the press. These fail at once instead.
const NOW_OR_NEVER = { networkMode: "always" } as const;

async function readSharing(
  tripId: string,
  accessToken: string | null,
): Promise<TripSharing> {
  const res = await authFetch(
    `${getConfig().apiUrl}/api/trips/share?trip_id=${encodeURIComponent(tripId)}`,
    accessToken,
  );
  if (!res.ok) throw new HttpError(`sharing status: ${res.status}`, res.status);
  const body = (await res.json()) as { shared?: boolean; share_token?: string };
  return {
    link: body.shared && body.share_token ? linkFor(body.share_token) : null,
  };
}

/** Whether the trip has a public link. The server tells only the trip's owner. */
export function useTripSharing(tripId: string, enabled = true) {
  const { accessToken } = useAuth();
  return useQuery<TripSharing>({
    queryKey: sharingKey(tripId, accessToken),
    queryFn: () => readSharing(tripId, accessToken),
    enabled: enabled && !!accessToken && !!tripId,
    // "Not shared" from a minute ago is no answer: the link may have been made on another device.
    staleTime: 0,
    ...NOW_OR_NEVER,
    // Off by default under that network mode; a read that failed offline is asked again.
    refetchOnReconnect: true,
  });
}

function useSharingCache(tripId: string) {
  const { accessToken } = useAuth();
  const queryClient = useQueryClient();
  const queryKey = sharingKey(tripId, accessToken);
  return {
    // A read sent before the change can land after it; its answer is dropped.
    settle: async (sharing: TripSharing) => {
      await queryClient.cancelQueries({ queryKey });
      queryClient.setQueryData<TripSharing>(queryKey, sharing);
    },
    // A request that failed may still have reached the server, so the state
    // is read again, not assumed unchanged.
    reread: () => queryClient.invalidateQueries({ queryKey }),
  };
}

/** Makes the trip's public link. A trip that has one keeps it. */
export function useStartSharing(tripId: string) {
  const { accessToken } = useAuth();
  const cache = useSharingCache(tripId);
  return useMutation<TripSharing & { link: string }, Error, void>({
    ...NOW_OR_NEVER,
    mutationFn: async () => {
      const res = await authFetch(
        `${getConfig().apiUrl}/api/trips/share`,
        accessToken,
        { method: "POST", body: JSON.stringify({ trip_id: tripId }) },
      );
      if (!res.ok) throw new HttpError(`share: ${res.status}`, res.status);
      const body = (await res.json()) as { share_token?: string };
      if (!body.share_token) throw new Error("share: no token in the answer");
      return { link: linkFor(body.share_token) };
    },
    onSuccess: cache.settle,
    onError: cache.reread,
  });
}

/** Takes the trip's public link away: its address stops answering. */
export function useStopSharing(tripId: string) {
  const { accessToken } = useAuth();
  const cache = useSharingCache(tripId);
  return useMutation<void, Error, void>({
    ...NOW_OR_NEVER,
    mutationFn: async () => {
      const res = await authFetch(
        `${getConfig().apiUrl}/api/trips/unshare`,
        accessToken,
        { method: "POST", body: JSON.stringify({ trip_id: tripId }) },
      );
      if (!res.ok) throw new HttpError(`unshare: ${res.status}`, res.status);
    },
    onSuccess: () => cache.settle({ link: null }),
    onError: cache.reread,
  });
}

export async function copyText(text: string): Promise<void> {
  if (Platform.OS === "web") await navigator.clipboard.writeText(text);
  else await Clipboard.setStringAsync(text);
}

// Closing the share sheet is not a failure.
function isDismissal(err: unknown): boolean {
  return (
    err instanceof Error &&
    (err.name === "AbortError" || err.message.includes("User did not share"))
  );
}

type Handed = "shared" | "copied" | "neither";

async function handOver(link: string, title: string): Promise<Handed> {
  if (Platform.OS !== "web") {
    await Share.share({ message: `${title} — ${link}`, url: link });
    return "shared";
  }
  if (typeof navigator !== "undefined" && navigator.share) {
    try {
      await navigator.share({ title, url: link });
      return "shared";
    } catch (err) {
      if (isDismissal(err)) return "shared";
      // A browser that wants the press to be more recent than the request that made the link.
    }
  }
  try {
    await copyText(link);
    return "copied";
  } catch {
    return "neither";
  }
}

/**
 * What a Share button does: hands the trip's link to the share sheet, or the
 * clipboard where there is none. A trip with no link gets one only after the
 * owner agrees, since the link is public as soon as it exists.
 */
export function useShareTrip(tripId: string, title: string) {
  const { t } = useTranslation();
  const { accessToken } = useAuth();
  const queryClient = useQueryClient();
  const start = useStartSharing(tripId);
  const [isSharing, setIsSharing] = useState(false);
  // A second press while the confirmation is still up would stack another.
  const busy = useRef(false);

  const share = async () => {
    if (busy.current) return;
    busy.current = true;
    setIsSharing(true);
    try {
      // Read now, not from the cache: the link may have been made or stopped elsewhere.
      let { link } = await queryClient.fetchQuery({
        queryKey: sharingKey(tripId, accessToken),
        queryFn: () => readSharing(tripId, accessToken),
        staleTime: 0,
        ...NOW_OR_NEVER,
      });
      if (!link) {
        const agreed = await confirmDestructive({
          title: t("sharing.startConfirmTitle"),
          message: t("sharing.startConfirmMessage"),
          confirmLabel: t("sharing.startConfirm"),
          cancelLabel: t("common.cancel"),
          destructive: false,
        });
        if (!agreed) return;
        link = (await start.mutateAsync()).link;
      }
      const handed = await handOver(link, title);
      if (handed === "copied") alertNotice({ title: t("sharing.copied") });
      if (handed === "neither")
        alertNotice({
          title: t("sharing.linkReady"),
          message: t("sharing.linkInSettings"),
        });
    } catch (err) {
      if (isDismissal(err)) return;
      alertNotice({ title: t("sharing.shareError") });
    } finally {
      busy.current = false;
      setIsSharing(false);
    }
  };

  return { share, isSharing };
}
