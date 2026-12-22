import { View, StyleSheet } from "react-native";
import Markdown from "react-native-markdown-display";
import { useTranslation } from "react-i18next";
import { Text } from "@/components/ui/Text";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { MemberAvatar } from "@/components/collaborators/MemberAvatar";
import type { ChatMessage } from "@/lib/hooks/useChat";
import { fonts, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";
import { useAuth } from "@/lib/auth";
import { PersonaIntroCard } from "./PersonaIntroCard";

interface MessageBubbleProps {
  message: ChatMessage;
  /** False when the message before it came from the same speaker. */
  showSpeaker?: boolean;
}

const AVATAR_SIZE = 28;

/**
 * One message of a conversation. What the traveller wrote sits in a bubble on
 * the right; what the assistant wrote is plain text on the page, so a long
 * answer reads as a document and not as a column of boxes.
 */
export function MessageBubble({
  message,
  showSpeaker = true,
}: MessageBubbleProps) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const { user } = useAuth();

  if (message.role === "system") {
    if (message.personaIntro) {
      return <PersonaIntroCard persona={message.personaIntro} />;
    }
    return (
      <View
        style={[styles.system, { backgroundColor: colors.surfaceTertiary }]}
      >
        <Text style={[styles.systemText, { color: colors.textSecondary }]}>
          {message.content}
        </Text>
      </View>
    );
  }

  if (message.role === "user") {
    // On a shared trip the server names who sent each message; without a name it is the reader's own.
    const identity = message.senderEmail ?? user?.email ?? user?.name ?? "user";
    const name = message.senderName ?? user?.name ?? null;
    const fromSomeoneElse =
      message.senderUserId != null &&
      user != null &&
      message.senderUserId !== user.id;
    return (
      <View
        style={styles.userRow}
        accessibilityLabel={
          fromSomeoneElse
            ? t("chat.says", { name: name ?? identity })
            : t("chat.yourMessage")
        }
      >
        <View style={[styles.bubble, { backgroundColor: colors.userBubble }]}>
          {fromSomeoneElse ? (
            <Text style={[styles.sender, { color: colors.userBubbleText }]}>
              {name ?? identity}
            </Text>
          ) : null}
          <Text style={[styles.userText, { color: colors.userBubbleText }]}>
            {message.content}
          </Text>
        </View>
        {fromSomeoneElse && showSpeaker ? (
          <MemberAvatar identity={identity} name={name} size={AVATAR_SIZE} />
        ) : fromSomeoneElse ? (
          <View style={styles.avatarSpacer} />
        ) : null}
      </View>
    );
  }

  // The markdown renderer draws with the platform Text, so each face is spelled out here.
  const markdown = {
    body: {
      fontSize: 15,
      lineHeight: 23,
      color: colors.textPrimary,
      fontFamily: fonts.body,
    },
    paragraph: { marginTop: 0, marginBottom: space.sm },
    strong: { fontFamily: fonts.bodySemibold, fontWeight: "normal" as const },
    em: { fontFamily: fonts.bodyItalic, fontStyle: "normal" as const },
    link: { color: colors.accent },
    heading1: {
      fontSize: 20,
      fontFamily: fonts.display,
      fontWeight: "normal" as const,
      marginBottom: space.sm,
    },
    heading2: {
      fontSize: 18,
      fontFamily: fonts.displaySemibold,
      fontWeight: "normal" as const,
      marginBottom: space.sm,
    },
    heading3: {
      fontSize: 16,
      fontFamily: fonts.bodySemibold,
      fontWeight: "normal" as const,
      marginBottom: space.xs,
    },
    bullet_list: { marginBottom: space.sm },
    ordered_list: { marginBottom: space.sm },
    list_item: { marginBottom: space.xs },
    code_inline: {
      backgroundColor: colors.surfaceTertiary,
      paddingHorizontal: space.xs,
      borderRadius: 4,
      fontFamily: fonts.mono,
    },
    fence: {
      backgroundColor: colors.surfaceTertiary,
      padding: space.sm,
      borderRadius: radius.control,
      fontFamily: fonts.mono,
    },
    code_block: {
      backgroundColor: colors.surfaceTertiary,
      padding: space.sm,
      borderRadius: radius.control,
      fontFamily: fonts.mono,
    },
    blockquote: {
      backgroundColor: "transparent",
      borderLeftWidth: 2,
      borderLeftColor: colors.borderStrong,
      paddingLeft: space.md,
      marginVertical: space.sm,
    },
    hr: { backgroundColor: colors.border },
    table: { borderColor: colors.border },
    tr: { borderColor: colors.border },
  };

  const speaker = message.personaName ?? t("chat.assistantName");
  return (
    <View
      style={styles.assistant}
      accessibilityLabel={t("chat.says", { name: speaker })}
    >
      {showSpeaker ? (
        <View style={styles.speaker}>
          <View
            testID="speaker-dot"
            style={[
              styles.dot,
              {
                backgroundColor: message.personaAccentColor || colors.accent,
              },
            ]}
          />
          <Eyebrow>{speaker}</Eyebrow>
        </View>
      ) : null}
      {message.isError ? (
        <View
          testID="message-error"
          style={[
            styles.error,
            { backgroundColor: colors.errorBg, borderColor: colors.error },
          ]}
        >
          <Markdown style={markdown}>{message.content}</Markdown>
        </View>
      ) : (
        <>
          <Markdown style={markdown}>{message.content}</Markdown>
          <Text style={[styles.disclaimer, { color: colors.textTertiary }]}>
            {t("chat.aiDisclaimer")}
          </Text>
        </>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  userRow: {
    flexDirection: "row",
    justifyContent: "flex-end",
    alignItems: "flex-end",
    gap: space.sm,
    marginBottom: space.lg,
  },
  bubble: {
    maxWidth: "85%",
    paddingVertical: space.md,
    paddingHorizontal: 14,
    borderRadius: radius.card,
    borderBottomRightRadius: 4,
  },
  userText: { fontSize: 15, lineHeight: 22 },
  sender: {
    fontFamily: fonts.bodySemibold,
    fontSize: 12,
    marginBottom: space.xs,
  },
  avatarSpacer: { width: AVATAR_SIZE },
  assistant: { marginBottom: space.lg },
  speaker: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
    marginBottom: space.xs,
  },
  dot: { width: 6, height: 6, borderRadius: 3 },
  error: {
    borderWidth: 1,
    borderRadius: radius.row,
    paddingHorizontal: space.md,
    paddingTop: space.md,
    paddingBottom: space.xs,
  },
  disclaimer: { fontSize: 12 },
  system: {
    alignSelf: "center",
    maxWidth: "90%",
    borderRadius: radius.row,
    paddingVertical: 6,
    paddingHorizontal: space.md,
    marginBottom: space.lg,
  },
  systemText: { fontSize: 13, textAlign: "center" },
});
