import { useState, useCallback, useRef, useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { createClient, Code, ConnectError } from "@connectrpc/connect";
import { useTransport } from "@/lib/transport";
import { useAuth } from "@/lib/auth";
import { getPersistedSessionId, persistSessionId } from "@/lib/chatSession";
import { ChatService, ChatMode } from "@gen/toqui/v1/chat_pb";
import type { ChatMessage as ProtoChatMessage } from "@gen/toqui/v1/chat_pb";
import type { Persona } from "@gen/toqui/v1/persona_pb";
import { toolLetters } from "@/lib/toolNames";

/**
 * The device's IANA zone, which is what makes the assistant's "today" the
 * traveler's date. Empty where the runtime gives none: the server then says
 * its date may be a day off.
 */
export function deviceTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone ?? "";
  } catch {
    return "";
  }
}

export interface PersonaIntroData {
  name: string;
  specialties: string[];
  accentColor: string;
  avatarUrl: string;
  handoffMessage: string;
}

export interface ChatMessage {
  id: string;
  role: "user" | "assistant" | "system";
  content: string;
  isError?: boolean;
  personaId?: string;
  personaName?: string;
  personaAvatar?: string;
  personaAccentColor?: string;
  personaIntro?: PersonaIntroData;
  // Optional sender metadata for shared (multi-user) chat sessions on group
  // trips. When unset, the message is attributed to the current authenticated
  // user. Populated by the backend once shared chat ships (#14).
  senderUserId?: string;
  senderEmail?: string;
  senderName?: string;
}

export interface ToolActivity {
  toolName: string;
  status: "calling" | "done";
}

export interface ActivePersona {
  id: string;
  name: string;
  avatarUrl: string;
  accentColor: string;
  specialties: string[];
}

export interface CreatedTrip {
  id: string;
  title: string;
  description: string;
}

export interface SelectedTrip {
  id: string;
  title: string;
  description: string;
}

export interface FailedMessage {
  content: string;
  attachments?: { filename: string; mediaType: string; data: Uint8Array }[];
}

function uuid(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const h = [...bytes].map((b) => b.toString(16).padStart(2, "0")).join("");
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

function personaToActive(p: Persona): ActivePersona {
  return {
    id: p.id,
    name: p.name,
    avatarUrl: p.avatarUrl,
    accentColor: p.accentColor,
    specialties: p.specialties,
  };
}

const CREATE_ITEMS = toolLetters("create_itinerary_items");
const UPDATE_TRIP = toolLetters("update_trip");
const PLAN_TOOLS = new Set([
  CREATE_ITEMS,
  toolLetters("delete_itinerary_items"),
  toolLetters("move_itinerary_items"),
  toolLetters("edit_itinerary_items"),
]);

const modeToProto: Record<string, ChatMode> = {
  planning: ChatMode.PLANNING,
  companion: ChatMode.COMPANION,
  selection: ChatMode.SELECTION,
};

function protoToFrontendMessage(msg: ProtoChatMessage): ChatMessage | null {
  const role = msg.role as ChatMessage["role"];
  if (role !== "user" && role !== "assistant" && role !== "system") return null;
  return {
    id: msg.id,
    role,
    content: msg.content,
    personaId: msg.metadata["persona_id"] || undefined,
    personaName: msg.metadata["persona_name"] || undefined,
    personaAvatar: msg.metadata["persona_avatar"] || undefined,
    personaAccentColor: msg.metadata["persona_accent_color"] || undefined,
  };
}

interface UseChatOptions {
  onResourceExhausted?: () => void;
}

// How long a reply may deliver nothing before the client gives up on it. The
// server sends a heartbeat every 15s for as long as a turn lasts, so a stream
// this quiet is dead, however long the turn itself is allowed to run.
const STREAM_SILENCE_LIMIT_MS = 90_000;

/** The last message that failed, with its error, unless the server did store it. */
function failedSend(shown: ChatMessage[], stored: ChatMessage[]): ChatMessage[] {
  // One sent again and answered is no longer the last.
  const error = shown.at(-1);
  const failed = shown.at(-2);
  if (!error?.isError) return [];
  const known = new Set(shown.map((m) => m.id));
  const storedIds = new Set(stored.map((m) => m.id));
  if (failed?.role !== "user" || storedIds.has(failed.id)) return [];
  // What is shown of an attachment is only its name, which the server does not store.
  const same = (m: ChatMessage) =>
    m.role === "user" && (m.content === failed.content || failed.content.startsWith(`${m.content}\n[`));
  const arrived = stored.filter((m) => !known.has(m.id) && same(m)).length;
  const sentHere = shown.filter((m) => !storedIds.has(m.id) && same(m)).length;
  return arrived >= sentHere ? [] : [failed, error];
}

/** The backend tool loop can store intermediate and final versions of one reply: keep the longest. */
function withoutRepeats(loaded: ChatMessage[]): ChatMessage[] {
  const deduped: ChatMessage[] = [];
  for (const msg of loaded) {
    const dupIdx = deduped.findIndex(
      (m) =>
        m.role === msg.role &&
        m.role === "assistant" &&
        (m.content.startsWith(msg.content) || msg.content.startsWith(m.content)),
    );
    if (dupIdx >= 0) {
      // Keep the longer version
      if (msg.content.length > deduped[dupIdx].content.length) {
        deduped[dupIdx] = msg;
      }
    } else {
      deduped.push(msg);
    }
  }
  return deduped;
}

export function useChat(
  tripId: string | undefined,
  mode: "planning" | "companion" | "selection",
  options?: UseChatOptions,
) {
  const transport = useTransport();
  const { isLoading: isAuthLoading, user, accessToken } = useAuth();
  const userId = user?.id;
  const signedIn = !!accessToken;
  const queryClient = useQueryClient();
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [streamingText, setStreamingText] = useState("");
  const [isStreaming, setIsStreaming] = useState(false);
  const [isLoadingHistory, setIsLoadingHistory] = useState(false);
  // isLoadingHistory is also false before the first load starts; this is true only once one has succeeded.
  const [isHistoryLoaded, setIsHistoryLoaded] = useState(false);
  const [activePersona, setActivePersona] = useState<ActivePersona | null>(null);
  const [toolActivity, setToolActivity] = useState<ToolActivity | null>(null);
  const [createdTrip, setCreatedTrip] = useState<CreatedTrip | null>(null);
  const [selectedTrip, setSelectedTrip] = useState<SelectedTrip | null>(null);
  const [hasMoreHistory, setHasMoreHistory] = useState(false);
  const [isLoadingMore, setIsLoadingMore] = useState(false);
  const [historyError, setHistoryError] = useState<string | null>(null);
  const [lastFailedMessage, setLastFailedMessage] = useState<FailedMessage | null>(null);
  // Incremented by retryHistory() to force a fresh initial load.
  const [historyKey, setHistoryKey] = useState(0);
  const isSendingRef = useRef(false);
  const sendsRef = useRef(0);
  const isLoadingMoreRef = useRef(false);
  const abortControllerRef = useRef<AbortController | null>(null);
  const sessionIdRef = useRef("");
  // Moves on at each reset: a send or a page begun for one conversation must not write into the next.
  const conversationRef = useRef(0);
  // Whose conversation it is: a session id it is given is stored under them.
  const conversationUserRef = useRef(userId);
  const activePersonaRef = useRef<ActivePersona | null>(null);
  const historyLoadedRef = useRef<string | null>(null);
  // Last historyKey value for which we started a load — prevents double-loads on re-renders.
  const historyKeyLoadedRef = useRef(-1);
  const nextPageTokenRef = useRef("");
  // Stable ID of the assistant message being built by textDelta events.
  const streamingMessageIdRef = useRef<string | null>(null);
  // Track delayed geocode re-fetch timers so they can be cleaned up on unmount.
  const geocodeTimersRef = useRef<ReturnType<typeof setTimeout>[]>([]);
  const toolActivityTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const onResourceExhaustedRef = useRef(options?.onResourceExhausted);
  useEffect(() => {
    onResourceExhaustedRef.current = options?.onResourceExhausted;
  }, [options?.onResourceExhausted]);

  // Reset state when tripId changes, and when the person signed in does: a
  // tab screen stays mounted through a sign-out, with the conversation in it.
  useEffect(() => {
    conversationRef.current += 1;
    conversationUserRef.current = userId;
    abortControllerRef.current?.abort();
    setMessages([]);
    setStreamingText("");
    setIsStreaming(false);
    setActivePersona(null);
    setToolActivity(null);
    setCreatedTrip(null);
    setSelectedTrip(null);
    setHasMoreHistory(false);
    setHistoryError(null);
    setIsHistoryLoaded(false);
    setLastFailedMessage(null);
    sessionIdRef.current = "";
    activePersonaRef.current = null;
    historyLoadedRef.current = null;
    historyKeyLoadedRef.current = -1;
    nextPageTokenRef.current = "";
    streamingMessageIdRef.current = null;
    isSendingRef.current = false;
    isLoadingMoreRef.current = false;
    setIsLoadingMore(false);
    // Clear any pending timers from previous trip.
    for (const t of geocodeTimersRef.current) clearTimeout(t);
    geocodeTimersRef.current = [];
    if (toolActivityTimerRef.current) clearTimeout(toolActivityTimerRef.current);
    toolActivityTimerRef.current = null;
  }, [tripId, userId]);

  // Clear pending work on UNMOUNT too. The reset effect above only fires on a
  // change of trip or person, so without this a lingering geocode / tool-activity
  // setTimeout — or an in-flight stream still calling state setters — survives
  // unmount and races teardown. In tests that throws `window is not defined`
  // once jsdom is gone, failing the whole run even though every test passed.
  // Aborting the stream drives its loop into the finally that clears the
  // silence timeout and nulls the controller (same as abortStream()).
  useEffect(() => {
    return () => {
      for (const t of geocodeTimersRef.current) clearTimeout(t);
      geocodeTimersRef.current = [];
      if (toolActivityTimerRef.current) clearTimeout(toolActivityTimerRef.current);
      toolActivityTimerRef.current = null;
      abortControllerRef.current?.abort();
    };
  }, []);

  // Hydrate sessionIdRef from persistent storage so remounts resume the same
  // session. After the reset above, which empties it for every new trip or person.
  useEffect(() => {
    let cancelled = false;
    void getPersistedSessionId(userId, tripId).then((id) => {
      if (!cancelled) sessionIdRef.current = id;
    });
    return () => { cancelled = true; };
  }, [tripId, userId]);

  // Load chat history — wait for auth to finish loading so the transport has a
  // valid Bearer token. Without this guard, direct navigation (page reload) fires
  // the RPC before tokens are hydrated from storage, causing an Unauthenticated
  // error (#178).
  useEffect(() => {
    // Signed out there is no token to ask with, and nobody to show the answer to.
    if (!tripId || isAuthLoading || !signedIn) return;
    // Skip if we already fired a load for this exact (tripId, historyKey) combination.
    if (historyKeyLoadedRef.current === historyKey && historyLoadedRef.current === tripId) return;
    historyKeyLoadedRef.current = historyKey;
    let cancelled = false;
    const loadHistory = async () => {
      setIsLoadingHistory(true);
      try {
        const client = createClient(ChatService, transport);
        const res = await client.getChatHistory({
          tripId,
          sessionId: "",
          pagination: { pageSize: 100, pageToken: "" },
        });
        if (cancelled) return;
        const loaded: ChatMessage[] = [];
        for (const msg of res.messages) {
          const converted = protoToFrontendMessage(msg);
          if (converted) loaded.push(converted);
        }
        if (loaded.length > 0) {
          const deduped = withoutRepeats(loaded);
          setMessages((prev) => {
            if (prev.length === 0) return deduped;
            const existingIds = new Set(prev.map((m) => m.id));
            const newFromHistory = deduped.filter((m) => !existingIds.has(m.id));
            return [...newFromHistory, ...prev];
          });
        }
        const nextToken = res.pagination?.nextPageToken ?? "";
        nextPageTokenRef.current = nextToken;
        setHasMoreHistory(nextToken !== "");
        historyLoadedRef.current = tripId;
        setHistoryError(null);
        setIsHistoryLoaded(true);
      } catch (error) {
        console.error("Failed to load chat history:", error);
        if (!cancelled) setHistoryError("Failed to load chat history. Please try again.");
      } finally {
        if (!cancelled) setIsLoadingHistory(false);
      }
    };
    void loadHistory();
    return () => { cancelled = true; };
  }, [tripId, userId, signedIn, transport, historyKey, isAuthLoading]);

  const loadMoreHistory = useCallback(async () => {
    if (!tripId || !nextPageTokenRef.current || isLoadingMoreRef.current) return;
    isLoadingMoreRef.current = true;
    setIsLoadingMore(true);
    const conversation = conversationRef.current;
    try {
      const client = createClient(ChatService, transport);
      const res = await client.getChatHistory({
        tripId,
        sessionId: "",
        pagination: { pageSize: 100, pageToken: nextPageTokenRef.current },
      });
      if (conversationRef.current !== conversation) return;
      const loaded: ChatMessage[] = [];
      for (const msg of res.messages) {
        const converted = protoToFrontendMessage(msg);
        if (converted) loaded.push(converted);
      }
      if (loaded.length > 0) {
        setMessages((prev) => {
          const existingIds = new Set(prev.map((m) => m.id));
          const newFromHistory = loaded.filter((m) => !existingIds.has(m.id));
          return [...newFromHistory, ...prev];
        });
      }
      const nextToken = res.pagination?.nextPageToken ?? "";
      nextPageTokenRef.current = nextToken;
      setHasMoreHistory(nextToken !== "");
    } catch (error) {
      console.error("Failed to load more chat history:", error);
    } finally {
      if (conversationRef.current === conversation) {
        isLoadingMoreRef.current = false;
        setIsLoadingMore(false);
      }
    }
  }, [tripId, transport]);

  // Reads the history again for a screen that is come back to, after the trip's
  // other chat went on. What is shown stays until the answer is there, and for
  // good if a message was sent meanwhile.
  const refreshHistory = useCallback(async () => {
    if (!tripId || !signedIn || isSendingRef.current) return;
    const conversation = conversationRef.current;
    const sends = sendsRef.current;
    try {
      const res = await createClient(ChatService, transport).getChatHistory({
        tripId,
        sessionId: "",
        pagination: { pageSize: 100, pageToken: "" },
      });
      const session = await getPersistedSessionId(userId, tripId);
      if (conversationRef.current !== conversation || sendsRef.current !== sends) return;
      sessionIdRef.current = session;
      const stored = withoutRepeats(
        res.messages.map(protoToFrontendMessage).filter((m) => m !== null),
      );
      setMessages((prev) => [...stored, ...failedSend(prev, stored)]);
      nextPageTokenRef.current = res.pagination?.nextPageToken ?? "";
      setHasMoreHistory(nextPageTokenRef.current !== "");
      historyLoadedRef.current = tripId;
      setHistoryError(null);
      setIsHistoryLoaded(true);
    } catch (error) {
      console.error("Failed to refresh chat history:", error);
    }
  }, [tripId, userId, signedIn, transport]);

  // Reset history state and re-trigger the initial load (used by the retry button).
  const retryHistory = useCallback(() => {
    historyLoadedRef.current = null;
    historyKeyLoadedRef.current = -1;
    nextPageTokenRef.current = "";
    setMessages([]);
    setHistoryError(null);
    setIsHistoryLoaded(false);
    setHistoryKey((k) => k + 1);
  }, []);

  const sendMessage = useCallback(
    async (content: string, attachments?: { filename: string; mediaType: string; data: Uint8Array }[], location?: { latitude: number; longitude: number }) => {
      if (isSendingRef.current) return;
      isSendingRef.current = true;
      sendsRef.current += 1;

      const conversation = conversationRef.current;
      const controller = new AbortController();
      abortControllerRef.current = controller;
      let timedOut = false;
      let timeout: ReturnType<typeof setTimeout> | undefined;
      const expectMore = () => {
        clearTimeout(timeout);
        timeout = setTimeout(() => {
          timedOut = true;
          controller.abort();
        }, STREAM_SILENCE_LIMIT_MS);
      };
      expectMore();

      setLastFailedMessage(null);
      const displayContent = attachments?.length
        ? `${content}${content ? "\n" : ""}[${attachments.map((a) => a.filename).join(", ")}]`
        : content;
      const userMsg: ChatMessage = { id: uuid(), role: "user", content: displayContent };
      setMessages((prev) => [...prev, userMsg]);
      setIsStreaming(true);
      setStreamingText("");
      setCreatedTrip(null);
      setSelectedTrip(null);
      streamingMessageIdRef.current = null;

      // The chat can rename a trip and move its dates, and each day's date follows the start date.
      const refreshTrip = (id: string | undefined) => {
        if (!id) return;
        void queryClient.invalidateQueries({ queryKey: ["trip", id] });
        void queryClient.invalidateQueries({ queryKey: ["itinerary", id] });
        void queryClient.invalidateQueries({ queryKey: ["trips"] });
      };

      try {
        const client = createClient(ChatService, transport);
        let fullText = "";

        const protoAttachments = (attachments ?? []).map((a) => ({
          filename: a.filename,
          mediaType: a.mediaType,
          data: a.data,
          sizeBytes: BigInt(a.data.length),
        }));

        for await (const event of client.sendMessage({
          sessionId: sessionIdRef.current,
          tripId: tripId ?? "",
          content,
          mode: modeToProto[mode] ?? ChatMode.SELECTION,
          attachments: protoAttachments,
          timeZone: deviceTimeZone(),
          userLocation: location && { latitude: location.latitude, longitude: location.longitude },
        }, { signal: controller.signal })) {
          // What still arrives after a reset belongs to the conversation before it.
          if (conversationRef.current !== conversation) return;
          expectMore();
          const resp = event;
          switch (resp.event.case) {
            // Nothing to show, and no state to touch: it has done its work above.
            case "heartbeat":
              break;
            case "textDelta": {
              fullText += resp.event.value.text;
              // First delta: push a placeholder message and record its ID.
              // Subsequent deltas: update it in-place. Content lives in messages[], not streamingText.
              if (!streamingMessageIdRef.current) {
                const newId = uuid();
                streamingMessageIdRef.current = newId;
                const persona = activePersonaRef.current;
                setMessages((prev) => [
                  ...prev,
                  {
                    id: newId,
                    role: "assistant",
                    content: fullText,
                    personaId: persona?.id,
                    personaName: persona?.name,
                    personaAvatar: persona?.avatarUrl,
                    personaAccentColor: persona?.accentColor,
                  },
                ]);
              } else {
                const id = streamingMessageIdRef.current;
                setMessages((prev) =>
                  prev.map((m) => (m.id === id ? { ...m, content: fullText } : m)),
                );
              }
              break;
            }
            case "sessionCreated":
              sessionIdRef.current = resp.event.value.sessionId;
              // Persist so remounts resume this session rather than starting a new one.
              void persistSessionId(conversationUserRef.current, tripId, resp.event.value.sessionId);
              break;
            case "toolCall":
              setToolActivity({ toolName: resp.event.value.toolName, status: "calling" });
              break;
            case "toolResult": {
              const toolResult = resp.event.value;
              // Brief "done" state lets the UI animate out before the indicator disappears.
              setToolActivity({ toolName: toolResult.toolName, status: "done" });
              if (toolActivityTimerRef.current) clearTimeout(toolActivityTimerRef.current);
              toolActivityTimerRef.current = setTimeout(() => setToolActivity(null), 300);
              const tool = toolLetters(toolResult.toolName);
              if (PLAN_TOOLS.has(tool) && tripId) {
                void queryClient.invalidateQueries({ queryKey: ["itinerary", tripId] });
              }
              if (tool === CREATE_ITEMS && tripId) {
                void queryClient.invalidateQueries({ queryKey: ["trip", tripId] });
                // Geocoding runs as a fire-and-forget goroutine on the backend.
                // The initial fetch above will have items but likely no coordinates
                // yet. Schedule delayed re-fetches so the map picks up geocoded
                // lat/lng once the backend goroutine finishes (typically 1-10s).
                for (const t of geocodeTimersRef.current) clearTimeout(t);
                const timers: ReturnType<typeof setTimeout>[] = [];
                const tid = tripId; // capture for closure
                for (const delay of [3000, 8000]) {
                  timers.push(
                    setTimeout(() => {
                      void queryClient.invalidateQueries({ queryKey: ["itinerary", tid] });
                    }, delay),
                  );
                }
                geocodeTimersRef.current = timers;
              }
              if (tool === UPDATE_TRIP) refreshTrip(tripId);
              break;
            }
            case "tripUpdated":
              refreshTrip(resp.event.value.trip?.id || tripId);
              break;
            case "tripCreated": {
              const trip = resp.event.value.trip;
              if (trip) {
                setCreatedTrip({ id: trip.id, title: trip.title, description: trip.description });
              }
              break;
            }
            case "tripSelected": {
              const trip = resp.event.value.trip;
              if (trip) {
                setSelectedTrip({ id: trip.id, title: trip.title, description: trip.description });
              }
              break;
            }
            case "messageComplete": {
              // Update the in-progress message rather than appending a duplicate.
              if (resp.event.value.fullContent) fullText = resp.event.value.fullContent;
              setToolActivity(null);
              if (streamingMessageIdRef.current) {
                const id = streamingMessageIdRef.current;
                const persona = activePersonaRef.current;
                setMessages((prev) =>
                  prev.map((m) =>
                    m.id === id
                      ? {
                          ...m,
                          content: fullText,
                          personaId: persona?.id,
                          personaName: persona?.name,
                          personaAvatar: persona?.avatarUrl,
                          personaAccentColor: persona?.accentColor,
                        }
                      : m,
                  ),
                );
                streamingMessageIdRef.current = null;
              } else if (fullText) {
                // Cached / no-delta path: messageComplete arrived with no prior textDelta
                const persona = activePersonaRef.current;
                setMessages((prev) => [
                  ...prev,
                  {
                    id: uuid(),
                    role: "assistant",
                    content: fullText,
                    personaId: persona?.id,
                    personaName: persona?.name,
                    personaAvatar: persona?.avatarUrl,
                    personaAccentColor: persona?.accentColor,
                  },
                ]);
              }
              break;
            }
            case "personaSwitch": {
              const ps = resp.event.value;
              if (ps.newPersona) {
                const newActive = personaToActive(ps.newPersona);
                activePersonaRef.current = newActive;
                setActivePersona(newActive);
              }
              if (ps.handoffMessage) {
                const persona = ps.newPersona;
                setMessages((prev) => [
                  ...prev,
                  {
                    id: uuid(),
                    role: "system",
                    content: ps.handoffMessage,
                    personaIntro: persona
                      ? {
                          name: persona.name,
                          specialties: persona.specialties,
                          accentColor: persona.accentColor,
                          avatarUrl: persona.avatarUrl,
                          handoffMessage: ps.handoffMessage,
                        }
                      : undefined,
                  },
                ]);
              }
              break;
            }
            case "error": {
              const errMsg = resp.event.case === "error" ? resp.event.value.message : "";
              console.error("Stream error:", errMsg);
              setMessages((prev) => [
                ...prev,
                {
                  id: uuid(),
                  role: "assistant",
                  content: errMsg || "Sorry, something went wrong. Please try again.",
                  isError: true,
                },
              ]);
              break;
            }
          }
        }

        // The message in progress by now is the next conversation's.
        if (conversationRef.current !== conversation) return;

        // Stream ended without messageComplete (no error): finalize the in-progress message.
        if (streamingMessageIdRef.current && fullText) {
          const id = streamingMessageIdRef.current;
          const persona = activePersonaRef.current;
          setMessages((prev) =>
            prev.map((m) =>
              m.id === id
                ? {
                    ...m,
                    content: fullText,
                    personaId: persona?.id,
                    personaName: persona?.name,
                    personaAvatar: persona?.avatarUrl,
                    personaAccentColor: persona?.accentColor,
                  }
                : m,
            ),
          );
          streamingMessageIdRef.current = null;
        }
      } catch (error) {
        // The message in progress, and the error to show, are the next conversation's by now.
        if (conversationRef.current !== conversation) return;
        // Remove the partial streaming message so only the error message is shown.
        if (streamingMessageIdRef.current) {
          const id = streamingMessageIdRef.current;
          setMessages((prev) => prev.filter((m) => m.id !== id));
          streamingMessageIdRef.current = null;
        }

        console.error("Chat error:", error);
        const isAbort =
          (error instanceof DOMException && error.name === "AbortError") ||
          (error instanceof Error && error.name === "AbortError");
        if (isAbort) {
          // Distinguish timeout-abort (we want to preserve content for
          // retry — toqui#190 LB-7) from user-initiated stop via
          // abortStream() (don't preserve — they intentionally stopped).
          // Both paths produce the same AbortError, so the timedOut flag
          // is the sole disambiguator.
          if (timedOut) {
            setLastFailedMessage({ content, attachments });
          }
          setMessages((prev) => [
            ...prev,
            { id: uuid(), role: "assistant", content: "Stream timed out. Please try again.", isError: true },
          ]);
        } else if (error instanceof ConnectError && error.code === Code.ResourceExhausted) {
          onResourceExhaustedRef.current?.();
          const errMsg = error.message;
          const isDailyLimit = errMsg.includes("daily message limit");
          setMessages((prev) => [
            ...prev,
            {
              id: uuid(),
              role: "assistant",
              content: isDailyLimit
                ? "You\u2019ve used your 30 messages for today. Try again tomorrow! Your messages reset at midnight UTC."
                : "Our AI service has reached its daily capacity \u2014 please try again tomorrow.",
              isError: true,
            },
          ]);
        } else {
          setLastFailedMessage({ content, attachments });
          setMessages((prev) => [
            ...prev,
            { id: uuid(), role: "assistant", content: "Sorry, something went wrong. Please try again.", isError: true },
          ]);
        }
      } finally {
        clearTimeout(timeout);
        // After a reset these belong to the next conversation, which may already be sending.
        if (conversationRef.current === conversation) {
          abortControllerRef.current = null;
          setStreamingText("");
          setIsStreaming(false);
          setToolActivity(null);
          streamingMessageIdRef.current = null;
          isSendingRef.current = false;
        }
      }
    },
    [tripId, mode, transport, queryClient],
  );

  const abortStream = useCallback(() => {
    abortControllerRef.current?.abort();
  }, []);

  const clearLastFailedMessage = useCallback(() => {
    setLastFailedMessage(null);
  }, []);

  return {
    messages,
    streamingText,
    isStreaming,
    isLoadingHistory,
    isHistoryLoaded,
    isLoadingMore,
    historyError,
    activePersona,
    toolActivity,
    createdTrip,
    selectedTrip,
    sendMessage,
    abortStream,
    hasMoreHistory,
    loadMoreHistory,
    retryHistory,
    refreshHistory,
    lastFailedMessage,
    clearLastFailedMessage,
  };
}
