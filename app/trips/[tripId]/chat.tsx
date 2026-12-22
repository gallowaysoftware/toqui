import {
  View,
  FlatList,
  StyleSheet,
  KeyboardAvoidingView,
  Platform,
  ActivityIndicator,
  Pressable,
  Share,
} from "react-native";
import { Text } from "@/components/ui/Text";
import { alertNotice } from "@/lib/confirm";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocalSearchParams, useNavigation, Stack } from "expo-router";
import { useTranslation } from "react-i18next";
import AsyncStorage from "@react-native-async-storage/async-storage";
import {
  MapPin,
  Utensils,
  Compass,
  Briefcase,
  Flag,
  X,
} from "lucide-react-native";
import { Button } from "@/components/ui/Button";
import { IconButton } from "@/components/ui/IconButton";
import { READING_WIDTH, fonts, space } from "@/lib/design";
import { useChat } from "@/lib/hooks/useChat";
import { useTrip } from "@/lib/hooks/useTrips";
import { useOfflineTrip, useOfflineSync } from "@/lib/offline";
import { useNetworkStatus } from "@/lib/hooks/useNetworkStatus";
import { MessageBubble } from "@/components/chat/MessageBubble";
import { ChatInput } from "@/components/chat/ChatInput";
import { scrollToLatest } from "@/components/chat/scrollToLatest";
import { TypingIndicator } from "@/components/chat/TypingIndicator";
import { SuggestionChips } from "@/components/chat/SuggestionChips";
import { FollowUpSuggestions } from "@/components/chat/FollowUpSuggestions";
import { SharePromptCard } from "@/components/chat/SharePromptCard";
import { PersonaIntroCard } from "@/components/chat/PersonaIntroCard";
import FeedbackModal from "@/components/feedback/FeedbackModal";
import type { ChatMessage, PersonaIntroData } from "@/lib/hooks/useChat";
import { useTheme } from "@/lib/theme";
import { useAuth } from "@/lib/auth";
import { authFetch } from "@/lib/authFetch";
import { getConfig, getPublicUrl } from "@/lib/config";
import { getAutoPersona } from "@/lib/data/autoPersona";

const CHAT_SUGGESTION_DEFS = [
  { key: "itinerary", icon: MapPin },
  { key: "restaurants", icon: Utensils },
  { key: "hiddenGems", icon: Compass },
  { key: "packing", icon: Briefcase },
] as const;

export default function ChatScreen() {
  const { t } = useTranslation();
  const { tripId, suggestedPrompt } = useLocalSearchParams<{
    tripId: string;
    suggestedPrompt?: string;
  }>();
  const navigation = useNavigation();
  const { colors } = useTheme();
  const { accessToken } = useAuth();
  const { trip } = useTrip(tripId!);
  const autoPersona = useMemo(() => getAutoPersona(trip?.title), [trip?.title]);
  const [feedbackOpen, setFeedbackOpen] = useState(false);
  const [showSharePrompt, setShowSharePrompt] = useState(false);
  const [isSharePromptSharing, setIsSharePromptSharing] = useState(false);
  const sharePromptCheckedRef = useRef(false);

  // Offline support
  const { isConnected } = useNetworkStatus();
  const { bundle: offlineBundle, hasCachedData } = useOfflineTrip(tripId);
  const { lastSyncedAt } = useOfflineSync(tripId);
  const isOffline = !isConnected;

  const {
    messages,
    isStreaming,
    isLoadingHistory,
    isHistoryLoaded,
    isLoadingMore,
    hasMoreHistory,
    historyError,
    activePersona,
    toolActivity,
    sendMessage,
    abortStream,
    loadMoreHistory,
    retryHistory,
    lastFailedMessage,
    clearLastFailedMessage,
  } = useChat(tripId, "planning");

  // When offline and no network messages loaded, use cached messages from bundle
  const offlineMessages: ChatMessage[] = useMemo(() => {
    if (!isOffline || messages.length > 0 || !offlineBundle?.messages)
      return [];
    return offlineBundle.messages
      .filter((m) => m.role === "user" || m.role === "assistant")
      .map((m) => ({
        id: m.id,
        role: m.role as "user" | "assistant",
        content: m.content,
        personaId: m.metadata?.["persona_id"] || undefined,
        personaName: m.metadata?.["persona_name"] || undefined,
        personaAvatar: m.metadata?.["persona_avatar"] || undefined,
        personaAccentColor: m.metadata?.["persona_accent_color"] || undefined,
      }));
  }, [isOffline, messages.length, offlineBundle?.messages]);

  const displayMessages = messages.length > 0 ? messages : offlineMessages;

  const flatListRef = useRef<FlatList>(null);
  // The first screen of an empty conversation is read from its top.
  const hasMessages = displayMessages.length > 0;
  // The glide that follows a reply as it is written can stop short of its last lines.
  useEffect(() => {
    if (!isStreaming && hasMessages) scrollToLatest(flatListRef.current, false);
  }, [isStreaming, hasMessages]);
  const messagesRef = useRef(displayMessages);
  messagesRef.current = displayMessages;

  // A question handed over by another screen is asked once the conversation so
  // far is on the page, and leaves the address so a reload does not ask it again.
  const askedRef = useRef<string | null>(null);
  useEffect(() => {
    // Sending is refused while a reply is being written, so the question waits for that too.
    if (!suggestedPrompt || !isHistoryLoaded || isOffline || isStreaming)
      return;
    const asking = `${tripId}\n${suggestedPrompt}`;
    if (askedRef.current === asking) return;
    askedRef.current = asking;
    // The router's setParams would act on whichever screen has focus by now.
    navigation.setParams({ suggestedPrompt: undefined } as never);
    void sendMessage(suggestedPrompt);
  }, [
    suggestedPrompt,
    isHistoryLoaded,
    isOffline,
    isStreaming,
    tripId,
    navigation,
    sendMessage,
  ]);

  // Detect when AI finishes creating itinerary items and show share prompt (once per trip)
  const sharePromptKey = `toqui_share_prompted_${tripId}`;
  useEffect(() => {
    if (
      toolActivity?.toolName === "create_itinerary_items" &&
      toolActivity.status === "done" &&
      tripId &&
      !sharePromptCheckedRef.current
    ) {
      sharePromptCheckedRef.current = true;
      void AsyncStorage.getItem(sharePromptKey).then((val) => {
        if (val !== "true") {
          setShowSharePrompt(true);
          void AsyncStorage.setItem(sharePromptKey, "true");
        }
      });
    }
  }, [toolActivity, tripId, sharePromptKey]);

  const handleShareFromChat = useCallback(async () => {
    if (!tripId) return;
    setIsSharePromptSharing(true);
    try {
      const res = await authFetch(
        `${getConfig().apiUrl}/api/trips/share`,
        accessToken,
        { method: "POST", body: JSON.stringify({ trip_id: tripId }) },
      );
      if (!res.ok) throw new Error(`Failed to enable sharing (${res.status})`);
      const data: { share_token: string } = await res.json();
      const shareUrl = getPublicUrl(`/shared/${data.share_token}`);
      const shareMessage = trip?.destinationCountry
        ? `Check out my trip to ${trip.destinationCountry} on Toqui!`
        : `Check out "${trip?.title ?? "my trip"}" on Toqui!`;

      if (
        Platform.OS === "web" &&
        typeof navigator !== "undefined" &&
        navigator.share
      ) {
        await navigator.share({
          title: `${trip?.title ?? "My Trip"} — Toqui`,
          text: shareMessage,
          url: shareUrl,
        });
      } else {
        await Share.share({
          message: `${shareMessage}\n${shareUrl}`,
          url: shareUrl,
        });
      }
    } catch (err) {
      if (
        err instanceof Error &&
        (err.message.includes("User did not share") ||
          err.name === "AbortError")
      )
        return;
      alertNotice({ title: t("common.error") });
    } finally {
      setIsSharePromptSharing(false);
      setShowSharePrompt(false);
    }
  }, [tripId, accessToken, trip, t]);

  const suggestions = useMemo(
    () =>
      CHAT_SUGGESTION_DEFS.map((s) => ({
        ...s,
        label: t(`chat.suggestions.${s.key}`),
      })),
    [t],
  );

  const lastAssistantMessage = useMemo(() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i].role === "assistant" && !messages[i].isError) {
        return messages[i].content;
      }
    }
    return null;
  }, [messages]);

  const showFollowUps =
    !isStreaming &&
    messages.length >= 2 &&
    lastAssistantMessage !== null &&
    messages[messages.length - 1]?.role === "assistant";

  const renderMessage = useCallback(
    ({ item, index }: { item: ChatMessage; index: number }) => {
      const prev = index > 0 ? messagesRef.current[index - 1] : null;
      const sameSpeaker =
        prev !== null &&
        prev.role === item.role &&
        prev.personaName === item.personaName;
      const showSpeaker = !sameSpeaker;

      if (item.isError) {
        return (
          <View>
            <MessageBubble message={item} showSpeaker={showSpeaker} />
            <Pressable
              onPress={() => setFeedbackOpen(true)}
              style={styles.report}
              accessibilityRole="button"
            >
              <Text
                style={[styles.reportText, { color: colors.textSecondary }]}
              >
                {t("chat.reportIssue")}
              </Text>
            </Pressable>
          </View>
        );
      }
      return <MessageBubble message={item} showSpeaker={showSpeaker} />;
    },
    [colors.textSecondary, t],
  );

  const title = trip?.title ?? t("chat.planYourTrip");
  const subtitle = activePersona
    ? t("chat.withPersona", { name: activePersona.name })
    : null;

  return (
    <>
      <Stack.Screen
        options={{
          headerTitle: () => (
            <View>
              <Text
                style={[styles.headerTitle, { color: colors.textPrimary }]}
                numberOfLines={1}
              >
                {title}
              </Text>
              {subtitle ? (
                <Text
                  style={[
                    styles.headerSubtitle,
                    { color: colors.textSecondary },
                  ]}
                  numberOfLines={1}
                >
                  {subtitle}
                </Text>
              ) : null}
            </View>
          ),
          headerRight: () => (
            <IconButton
              label={t("chat.reportIssue")}
              onPress={() => setFeedbackOpen(true)}
              icon={(color) => <Flag size={20} color={color} />}
            />
          ),
        }}
      />
      <KeyboardAvoidingView
        style={[styles.container, { backgroundColor: colors.surfaceSecondary }]}
        behavior={Platform.OS === "ios" ? "padding" : "height"}
        keyboardVerticalOffset={90}
      >
        <FlatList
          ref={flatListRef}
          data={displayMessages}
          renderItem={renderMessage}
          keyExtractor={(item) => item.id}
          contentContainerStyle={styles.messageList}
          // Only a reply being written glides: a glide is cut short when the
          // content grows again under it, as a long history does while it lays out.
          onContentSizeChange={() => {
            if (hasMessages) scrollToLatest(flatListRef.current, isStreaming);
          }}
          ListHeaderComponent={
            hasMoreHistory ? (
              isLoadingMore ? (
                <ActivityIndicator
                  size="small"
                  color={colors.accent}
                  style={styles.loadMore}
                />
              ) : (
                <Pressable
                  onPress={loadMoreHistory}
                  style={styles.loadMore}
                  accessibilityRole="button"
                  accessibilityLabel={t("chat.loadEarlierMessages")}
                >
                  <Text
                    style={[
                      styles.loadMoreText,
                      { color: colors.textSecondary },
                    ]}
                  >
                    {t("chat.loadEarlierMessages")}
                  </Text>
                </Pressable>
              )
            ) : null
          }
          ListEmptyComponent={
            isLoadingHistory ? (
              <View style={styles.loading}>
                <ActivityIndicator size="large" color={colors.accent} />
              </View>
            ) : historyError && !isStreaming ? (
              <View style={styles.empty}>
                <Text
                  accessibilityRole="header"
                  style={[styles.emptyTitle, { color: colors.textPrimary }]}
                >
                  {t("chat.couldNotLoadMessages")}
                </Text>
                <Text
                  style={[styles.emptyText, { color: colors.textSecondary }]}
                >
                  {t("chat.couldNotLoadMessagesHint")}
                </Text>
                <Button
                  label={t("chat.retry")}
                  variant="outline"
                  onPress={retryHistory}
                  style={styles.start}
                />
              </View>
            ) : (
              <View style={styles.empty}>
                <Text
                  accessibilityRole="header"
                  style={[styles.emptyTitle, { color: colors.textPrimary }]}
                >
                  {t("chat.planYourTrip")}
                </Text>
                <Text
                  style={[styles.emptyText, { color: colors.textSecondary }]}
                >
                  {t("chat.planYourTripSubtitle")}
                </Text>
                <PersonaIntroCard persona={autoPersona} />
                <SuggestionChips
                  suggestions={suggestions}
                  onSelect={sendMessage}
                />
              </View>
            )
          }
          ListFooterComponent={
            <>
              {toolActivity && (
                <TypingIndicator toolName={toolActivity.toolName} />
              )}
              {isStreaming && !toolActivity ? <TypingIndicator /> : null}
              {isStreaming && (
                <Button
                  label={t("chat.stopGenerating")}
                  variant="outline"
                  onPress={abortStream}
                  style={styles.start}
                />
              )}
              {showSharePrompt && !isStreaming && (
                <SharePromptCard
                  onShare={handleShareFromChat}
                  isSharing={isSharePromptSharing}
                />
              )}
              {showFollowUps && lastAssistantMessage && (
                <FollowUpSuggestions
                  lastAssistantMessage={lastAssistantMessage}
                  onSelect={(text) => sendMessage(text)}
                />
              )}
            </>
          }
        />
        {lastFailedMessage && !isStreaming && (
          <View
            style={[
              styles.failed,
              { backgroundColor: colors.errorBg, borderTopColor: colors.error },
            ]}
          >
            <View style={styles.failedColumn}>
              <View style={styles.failedWords}>
                <Text style={[styles.failedTitle, { color: colors.error }]}>
                  {t("chat.messageFailed")}
                </Text>
                <Text
                  style={[
                    styles.failedPreview,
                    { color: colors.textSecondary },
                  ]}
                  numberOfLines={1}
                >
                  {lastFailedMessage.content}
                </Text>
              </View>
              <Button
                label={t("chat.retry")}
                accessibilityLabel={t("chat.retrySending")}
                variant="outline"
                onPress={() => {
                  void sendMessage(
                    lastFailedMessage.content,
                    lastFailedMessage.attachments,
                  );
                }}
              />
              <IconButton
                label={t("chat.dismissFailed")}
                onPress={clearLastFailedMessage}
                icon={(color) => <X size={18} color={color} />}
              />
            </View>
          </View>
        )}
        {isOffline && (
          <View
            style={[
              styles.offline,
              {
                borderTopColor: colors.warningBorder,
                backgroundColor: colors.warningBg,
              },
            ]}
            testID="chat-offline-indicator"
          >
            <Text style={[styles.offlineText, { color: colors.warning }]}>
              {lastSyncedAt
                ? t("chat.offlineSynced", {
                    time: new Date(lastSyncedAt).toLocaleTimeString(),
                  })
                : t("chat.offline")}
            </Text>
          </View>
        )}
        <ChatInput
          onSend={(text, attachments) => {
            void sendMessage(text, attachments);
          }}
          disabled={isStreaming || isOffline}
        />
      </KeyboardAvoidingView>
      <FeedbackModal
        visible={feedbackOpen}
        onClose={() => setFeedbackOpen(false)}
      />
    </>
  );
}

const styles = StyleSheet.create({
  container: { flex: 1 },
  messageList: {
    width: "100%",
    maxWidth: READING_WIDTH,
    alignSelf: "center",
    padding: space.lg,
    flexGrow: 1,
  },
  loading: { flex: 1, justifyContent: "center", alignItems: "center" },
  empty: { paddingTop: space.xxl, gap: space.md },
  emptyTitle: { fontFamily: fonts.display, fontSize: 26, letterSpacing: -0.5 },
  emptyText: { fontSize: 15, lineHeight: 22, marginBottom: space.sm },
  start: { alignSelf: "flex-start", marginBottom: space.lg },
  loadMore: { alignSelf: "center", minHeight: 44, justifyContent: "center" },
  loadMoreText: { fontSize: 13, textDecorationLine: "underline" },
  report: {
    alignSelf: "flex-start",
    minHeight: 44,
    justifyContent: "center",
    marginTop: -space.md,
  },
  reportText: { fontSize: 13, textDecorationLine: "underline" },
  headerTitle: { fontFamily: fonts.display, fontSize: 18 },
  headerSubtitle: { fontSize: 12 },
  failed: { borderTopWidth: 1 },
  failedColumn: {
    width: "100%",
    maxWidth: READING_WIDTH,
    alignSelf: "center",
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
    paddingVertical: space.sm,
    paddingHorizontal: space.lg,
  },
  failedWords: { flex: 1 },
  failedTitle: { fontFamily: fonts.bodySemibold, fontSize: 13 },
  failedPreview: { fontSize: 13 },
  offline: {
    paddingHorizontal: space.lg,
    paddingVertical: space.sm,
    borderTopWidth: 1,
  },
  offlineText: { fontSize: 13, textAlign: "center" },
});
