import { useRef, useState } from "react";
import { ActivityIndicator, Platform, StyleSheet, View } from "react-native";
import * as Clipboard from "expo-clipboard";
import { useTranslation } from "react-i18next";
import { Copy, Send } from "lucide-react-native";
import { Button } from "@/components/ui/Button";
import { ChoiceGroup } from "@/components/ui/ChoiceGroup";
import { Field } from "@/components/ui/Field";
import { Notice } from "@/components/ui/Notice";
import { Text } from "@/components/ui/Text";
import { fonts, radius, space } from "@/lib/design";
import { HttpError, useInviteCollaborator } from "@/lib/hooks/useCollaborators";
import { useTheme } from "@/lib/theme";

type Role = "editor" | "viewer";

type Outcome =
  | { kind: "sent"; email: string }
  // The invitation exists but its email did not go out; the owner passes the link on.
  // A server older than the link in every such answer sends none.
  | { kind: "unsent"; url?: string }
  | { kind: "error"; message: string };

function isValidEmail(email: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email);
}

type Props = {
  tripId: string;
  /** The trip can take no more invitations: the fields go, the last outcome stays. */
  full: boolean;
};

export function InviteForm({ tripId, full }: Props) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const invite = useInviteCollaborator();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<Role>("editor");
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const [copy, setCopy] = useState<"idle" | "copied" | "failed">("idle");
  // isPending only changes on the next render; two presses in one tick would both send.
  const sending = useRef(false);

  const send = async () => {
    if (sending.current) return;
    const address = email.trim();
    setCopy("idle");
    if (!isValidEmail(address)) {
      setOutcome({ kind: "error", message: t("collaborators.invalidEmail") });
      return;
    }
    setOutcome(null);
    sending.current = true;
    try {
      const result = await invite.mutateAsync({ tripId, email: address, role });
      setEmail("");
      setOutcome(
        result.emailSent
          ? { kind: "sent", email: result.collaborator.email }
          : { kind: "unsent", url: result.acceptUrl },
      );
    } catch (err) {
      setOutcome({ kind: "error", message: refusalMessage(err) });
    } finally {
      sending.current = false;
    }
  };

  // Only a 409 is about this invitation (already invited, trip full) and worth
  // the server's own words; anything else may be a proxy's page or a stack's jargon.
  const refusalMessage = (err: unknown) => {
    if (err instanceof HttpError && err.status === 409) return err.message;
    if (err instanceof HttpError && err.status === 429)
      return t("collaborators.inviteTooMany");
    return t("collaborators.inviteError");
  };

  const copyLink = async (url: string) => {
    try {
      if (Platform.OS === "web") {
        await navigator.clipboard.writeText(url);
      } else {
        await Clipboard.setStringAsync(url);
      }
      setCopy("copied");
    } catch {
      setCopy("failed");
    }
  };

  const unsentUrl = outcome?.kind === "unsent" ? outcome.url : undefined;

  return (
    <View style={styles.form}>
      {full ? (
        <Text style={[styles.hint, { color: colors.textSecondary }]}>
          {t("collaborators.maxReached")}
        </Text>
      ) : (
        <>
          <Field
            label={t("collaborators.emailLabel")}
            value={email}
            onChangeText={setEmail}
            placeholder={t("collaborators.emailPlaceholder")}
            keyboardType="email-address"
            autoCapitalize="none"
            autoCorrect={false}
            editable={!invite.isPending}
            returnKeyType="send"
            onSubmitEditing={invite.isPending ? undefined : send}
            testID="invite-email"
          />
          <ChoiceGroup
            label={t("collaborators.roleLabel")}
            value={role}
            onChange={setRole}
            disabled={invite.isPending}
            testID="invite-role"
            options={[
              { value: "editor", label: t("collaborators.role.editor") },
              { value: "viewer", label: t("collaborators.role.viewer") },
            ]}
          />
          <Text style={[styles.hint, { color: colors.textSecondary }]}>
            {t(`collaborators.roleHint.${role}`)}
          </Text>
          <Button
            label={
              invite.isPending
                ? t("collaborators.inviting")
                : t("collaborators.sendInvite")
            }
            icon={(color) =>
              invite.isPending ? (
                <ActivityIndicator color={color} size="small" />
              ) : (
                <Send color={color} size={18} />
              )
            }
            onPress={send}
            disabled={invite.isPending}
            style={styles.start}
            testID="invite-send"
          />
        </>
      )}
      {outcome?.kind === "sent" ? (
        <Notice
          tone="success"
          message={t("collaborators.inviteSent", { email: outcome.email })}
          testID="invite-sent"
        />
      ) : null}
      {outcome?.kind === "error" && !full ? (
        <Notice tone="error" message={outcome.message} testID="invite-error" />
      ) : null}
      {outcome?.kind === "unsent" ? (
        <Notice
          tone="warning"
          message={
            unsentUrl
              ? t("collaborators.inviteEmailFallback")
              : t("collaborators.inviteNotEmailed")
          }
          testID="invite-unsent"
        >
          {unsentUrl ? (
            <UnsentLink
              url={unsentUrl}
              state={copy}
              onCopy={() => void copyLink(unsentUrl)}
            />
          ) : null}
        </Notice>
      ) : null}
    </View>
  );
}

function UnsentLink({
  url,
  state,
  onCopy,
}: {
  url: string;
  state: "idle" | "copied" | "failed";
  onCopy: () => void;
}) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  return (
    <>
      <Text
        selectable
        style={[
          styles.url,
          { color: colors.textSecondary, backgroundColor: colors.surface },
        ]}
        testID="invite-link"
      >
        {url}
      </Text>
      <Button
        variant="outline"
        label={t(
          {
            idle: "collaborators.copyLink",
            copied: "collaborators.linkCopied",
            failed: "collaborators.copyFailed",
          }[state],
        )}
        icon={(color) => <Copy color={color} size={16} />}
        onPress={onCopy}
        style={styles.start}
        testID="invite-copy"
      />
    </>
  );
}

const styles = StyleSheet.create({
  form: { gap: space.md },
  hint: { fontSize: 13, lineHeight: 18 },
  url: {
    fontFamily: fonts.mono,
    fontSize: 12,
    padding: space.sm,
    borderRadius: radius.control,
  },
  start: { alignSelf: "flex-start" },
});
