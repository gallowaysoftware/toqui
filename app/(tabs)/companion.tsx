import {
  View,
  FlatList,
  StyleSheet,
  KeyboardAvoidingView,
  Platform,
  Pressable,
  ActivityIndicator,
} from "react-native";
import { Text } from "@/components/ui/Text";
import { useCallback, useMemo, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Code, ConnectError } from "@connectrpc/connect";
import { useFocusEffect, useLocalSearchParams } from "expo-router";
import {
  MapPin,
  Utensils,
  Compass,
  Globe,
  Navigation,
} from "lucide-react-native";
import { useChat } from "@/lib/hooks/useChat";
import { useAuth } from "@/lib/auth";
import { useTheme } from "@/lib/theme";
import { useLocation } from "@/lib/hooks/useLocation";
import { useTrip, useTrips } from "@/lib/hooks/useTrips";
import { companionTrip, localToday } from "@/lib/tripDates";
import { Button } from "@/components/ui/Button";
import { READING_WIDTH, fonts, radius, space } from "@/lib/design";
import { MessageBubble } from "@/components/chat/MessageBubble";
import { ChatInput } from "@/components/chat/ChatInput";
import { scrollToLatest } from "@/components/chat/scrollToLatest";
import { TypingIndicator } from "@/components/chat/TypingIndicator";
import { SuggestionChips } from "@/components/chat/SuggestionChips";
import { FollowUpSuggestions } from "@/components/chat/FollowUpSuggestions";
import { LocationPermission } from "@/components/LocationPermission";
import FeedbackModal from "@/components/feedback/FeedbackModal";
import type { ChatMessage } from "@/lib/hooks/useChat";

const COMPANION_SUGGESTION_DEFS = [
  { key: "nearby", icon: MapPin },
  { key: "eat", icon: Utensils },
  { key: "navigate", icon: Compass },
  { key: "translate", icon: Globe },
] as const;

const LOCATION_SUGGESTION_DEFS = [
  { key: "whatsNearby", icon: MapPin },
  { key: "findRestaurants", icon: Utensils },
  { key: "navigateNext", icon: Navigation },
] as const;

export default function CompanionScreen() {
  const { t } = useTranslation();
  const { accessToken, isLoading: authLoading } = useAuth();
  const { colors } = useTheme();
  const [feedbackOpen, setFeedbackOpen] = useState(false);
  const { tripId: openedFor } = useLocalSearchParams<{ tripId?: string }>();
  const list = useTrips();
  const opened = useTrip(openedFor ?? "");
  // Chosen once a visit: a trip that ends at midnight does not take the
  // conversation with it.
  const [chosen, setChosen] = useState<string>();
  const gone =
    opened.error instanceof ConnectError && opened.error.code === Code.NotFound;
  const current =
    list.trips.find((candidate) => candidate.id === chosen) ??
    companionTrip(list.trips, localToday());
  if (current?.id !== chosen) setChosen(current?.id);
  const trip = openedFor && !gone ? opened.trip : current;
  // Offline a request waits: there is no trip, no error and nothing loading.
  const notLoaded =
    openedFor && !gone
      ? !opened.trip
      : list.isPending || (list.isError && list.trips.length === 0);
  const {
    messages,
    isStreaming,
    toolActivity,
    sendMessage,
    abortStream,
    historyError,
    retryHistory,
    refreshHistory,
  } = useChat(trip?.id, "companion");

  // The trip's own chat is the same conversation, and may have gone on since.
  const comeBack = useRef(() => {});
  useEffect(() => {
    comeBack.current = () => {
      if (isStreaming) return;
      setChosen(undefined);
      void refreshHistory();
    };
  });
  const visited = useRef(false);
  useFocusEffect(
    useCallback(() => {
      if (visited.current) comeBack.current();
      visited.current = true;
    }, []),
  );

  const { location, isTracking, permissionState, startTracking, stopTracking } =
    useLocation();

  const flatListRef = useRef<FlatList>(null);
  // The first screen of an empty conversation is read from its top.
  const hasMessages = messages.length > 0;
  // The glide that follows a reply as it is written can stop short of its last lines.
  useEffect(() => {
    if (!isStreaming && hasMessages) scrollToLatest(flatListRef.current, false);
  }, [isStreaming, hasMessages]);

  // Stop tracking when the user navigates away from this screen
  useEffect(() => {
    return () => {
      stopTracking();
    };
  }, [stopTracking]);

  // The location goes beside the message, not in it: the server keeps messages.
  const sendWithLocation = useCallback(
    (
      content: string,
      attachments?: { filename: string; mediaType: string; data: Uint8Array }[],
    ) => {
      void sendMessage(content, attachments, location ?? undefined);
    },
    [location, sendMessage],
  );

  const hasTrip = !!trip;
  const suggestions = useMemo(() => {
    if (location) {
      return LOCATION_SUGGESTION_DEFS.filter(
        (s) => hasTrip || s.key !== "navigateNext",
      ).map((s) => ({
        ...s,
        label: t(`companion.locationSuggestions.${s.key}`),
      }));
    }
    return COMPANION_SUGGESTION_DEFS.map((s) => ({
      ...s,
      label: t(`companion.suggestions.${s.key}`),
    }));
  }, [t, location, hasTrip]);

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

  const renderMessage = useCallback(({ item }: { item: ChatMessage }) => {
    return <MessageBubble message={item} />;
  }, []);

  const showPermissionBanner =
    permissionState === "prompt" && !isTracking && accessToken;

  const showDeniedBanner =
    permissionState === "denied" && !isTracking && accessToken;

  if (authLoading || (accessToken && (list.isLoading || opened.isLoading))) {
    return (
      <View style={styles.center}>
        <ActivityIndicator size="large" color={colors.accent} />
      </View>
    );
  }

  if (accessToken && notLoaded) {
    return (
      <View style={styles.center}>
        <Text style={[styles.emptyText, { color: colors.textSecondary }]}>
          {t("trips.loadError")}
        </Text>
        <Button
          label={t("common.retry")}
          variant="outline"
          onPress={() => void (openedFor && !gone ? opened : list).refetch()}
        />
      </View>
    );
  }

  const feedbackLink = (
    <Pressable
      onPress={() => setFeedbackOpen(true)}
      style={styles.feedback}
      accessibilityRole="button"
    >
      <Text style={[styles.feedbackText, { color: colors.textSecondary }]}>
        {t("companion.feedbackLink")}
      </Text>
    </Pressable>
  );

  if (!accessToken) {
    return (
      <>
        <View style={styles.center}>
          <Text style={[styles.emptyText, { color: colors.textSecondary }]}>
            {t("companion.signInRequired")}
          </Text>
          {feedbackLink}
        </View>
        <FeedbackModal
          visible={feedbackOpen}
          onClose={() => setFeedbackOpen(false)}
        />
      </>
    );
  }

  return (
    <>
      <KeyboardAvoidingView
        style={[styles.container, { backgroundColor: colors.surfaceSecondary }]}
        behavior={Platform.OS === "ios" ? "padding" : "height"}
        keyboardVerticalOffset={90}
      >
        <View style={styles.notices}>
          <Text style={[styles.about, { color: colors.textSecondary }]}>
            {trip
              ? t("companion.aboutTrip", { title: trip.title })
              : t("companion.noTrip")}
          </Text>
          {isTracking && location && (
            <Pressable
              style={[styles.location, { backgroundColor: colors.tealSoft }]}
              onPress={stopTracking}
              accessibilityRole="button"
              accessibilityLabel={t("companion.locationActive")}
            >
              <MapPin color={colors.teal} size={14} />
              <Text style={[styles.locationText, { color: colors.teal }]}>
                {t("companion.locationActive")}
              </Text>
            </Pressable>
          )}

          {showPermissionBanner && (
            <LocationPermission onEnable={startTracking} />
          )}

          {showDeniedBanner && (
            <View
              style={[
                styles.denied,
                {
                  backgroundColor: colors.warningBg,
                  borderColor: colors.warningBorder,
                },
              ]}
            >
              <MapPin color={colors.warning} size={14} />
              <Text style={[styles.deniedText, { color: colors.warning }]}>
                {t("companion.locationDenied")}
              </Text>
            </View>
          )}
        </View>

        <FlatList
          ref={flatListRef}
          data={messages}
          renderItem={renderMessage}
          keyExtractor={(item) => item.id}
          contentContainerStyle={styles.messageList}
          // Only a reply being written glides: a glide is cut short when the
          // content grows again under it, as a long history does while it lays out.
          onContentSizeChange={() => {
            if (hasMessages) scrollToLatest(flatListRef.current, isStreaming);
          }}
          ListEmptyComponent={
            historyError && !isStreaming ? (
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
                  {t("companion.emptyTitle")}
                </Text>
                <Text
                  style={[styles.emptyText, { color: colors.textSecondary }]}
                >
                  {t("companion.subtitle")}
                </Text>
                <SuggestionChips
                  suggestions={suggestions}
                  onSelect={sendWithLocation}
                />
                {feedbackLink}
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
                  label={t("companion.stopGenerating")}
                  variant="outline"
                  onPress={abortStream}
                  style={styles.start}
                />
              )}
              {showFollowUps && lastAssistantMessage && (
                <FollowUpSuggestions
                  lastAssistantMessage={lastAssistantMessage}
                  onSelect={(text) => sendWithLocation(text)}
                  mode="companion"
                  hasLocation={!!location}
                />
              )}
            </>
          }
        />
        <ChatInput
          onSend={sendWithLocation}
          disabled={isStreaming}
          placeholder={t("companion.placeholder")}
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
  center: { flex: 1, justifyContent: "center", alignItems: "center" },
  notices: { width: "100%", maxWidth: READING_WIDTH, alignSelf: "center" },
  messageList: {
    width: "100%",
    maxWidth: READING_WIDTH,
    alignSelf: "center",
    padding: space.lg,
    flexGrow: 1,
  },
  about: { fontSize: 13, paddingHorizontal: space.lg, paddingTop: space.sm },
  empty: { paddingTop: space.xxl, gap: space.md },
  emptyTitle: { fontFamily: fonts.display, fontSize: 26, letterSpacing: -0.5 },
  emptyText: { fontSize: 15, lineHeight: 22, marginBottom: space.sm },
  start: { alignSelf: "flex-start", marginBottom: space.lg },
  feedback: {
    alignSelf: "flex-start",
    minHeight: 44,
    justifyContent: "center",
  },
  feedbackText: { fontSize: 13, textDecorationLine: "underline" },
  location: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.xs,
    alignSelf: "flex-start",
    minHeight: 32,
    paddingHorizontal: space.md,
    marginTop: space.sm,
    marginHorizontal: space.lg,
    borderRadius: radius.pill,
  },
  locationText: { fontFamily: fonts.bodyMedium, fontSize: 12 },
  denied: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
    paddingVertical: space.sm,
    paddingHorizontal: space.md,
    marginHorizontal: space.lg,
    marginTop: space.sm,
    borderRadius: radius.control,
    borderWidth: 1,
  },
  deniedText: { fontSize: 13, flex: 1 },
});
