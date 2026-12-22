import { type ReactNode, useRef, useState } from "react";
import { ActivityIndicator, StyleSheet, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/Button";
import { Notice } from "@/components/ui/Notice";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import { fonts, radius, space } from "@/lib/design";
import {
  type AcceptInviteResult,
  useAcceptInvite,
} from "@/lib/hooks/useCollaborators";
import { useTheme } from "@/lib/theme";

function Card({
  title,
  subtitle,
  children,
}: {
  title: string;
  subtitle: string;
  children: ReactNode;
}) {
  const { colors } = useTheme();
  return (
    <View style={styles.page}>
      <View
        style={[
          styles.card,
          { backgroundColor: colors.surface, borderColor: colors.border },
        ]}
      >
        <Text
          accessibilityRole="header"
          aria-level={2}
          style={[styles.title, { color: colors.textPrimary }]}
        >
          {title}
        </Text>
        <Text style={[styles.subtitle, { color: colors.textSecondary }]}>
          {subtitle}
        </Text>
        <View style={styles.actions}>{children}</View>
      </View>
    </View>
  );
}

export default function AcceptInviteScreen() {
  const { token } = useLocalSearchParams<{ token: string }>();
  const { t } = useTranslation();
  const router = useRouter();
  const { accessToken } = useAuth();
  const { acceptInvite } = useAcceptInvite();
  const [joining, setJoining] = useState(false);
  // The button only goes off on the next render; two presses in one tick would both accept.
  const accepting = useRef(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [joined, setJoined] = useState<AcceptInviteResult["trip"] | null>(null);

  const goHome = () => router.replace("/(tabs)" as never);

  if (!token) {
    return (
      <Card
        title={t("invite.invalidTitle")}
        subtitle={t("invite.invalidSubtitle")}
      >
        <Button
          variant="outline"
          label={t("invite.goHome")}
          onPress={goHome}
          testID="invite-home"
        />
      </Card>
    );
  }

  if (!accessToken) {
    return (
      <Card title={t("invite.title")} subtitle={t("invite.signInToAccept")}>
        <Button
          label={t("invite.signIn")}
          onPress={goHome}
          testID="invite-sign-in"
        />
      </Card>
    );
  }

  if (joined) {
    return (
      <Card
        title={t("invite.successTitle")}
        subtitle={t("invite.successSubtitle", { tripTitle: joined.title })}
      >
        <Button
          label={t("invite.viewTrip")}
          onPress={() => router.replace(`/trips/${joined.id}` as never)}
          testID="invite-open-trip"
        />
      </Card>
    );
  }

  const accept = async () => {
    if (accepting.current) return;
    accepting.current = true;
    setJoining(true);
    setFailure(null);
    try {
      setJoined((await acceptInvite(token)).trip);
    } catch (err) {
      setFailure(err instanceof Error ? err.message : "unknown");
    } finally {
      accepting.current = false;
      setJoining(false);
    }
  };

  const known: Record<string, string> = {
    expired: "invite.errorExpired",
    already_accepted: "invite.errorAlreadyAccepted",
    wrong_account: "invite.errorWrongAccount",
    not_found: "invite.errorNotFound",
  };
  const failureMessage = t(
    (failure && known[failure]) || "invite.errorGeneric",
  );

  return (
    <Card title={t("invite.title")} subtitle={t("invite.subtitle")}>
      {failure ? (
        <Notice tone="error" message={failureMessage} testID="invite-error" />
      ) : null}
      <Button
        label={joining ? t("invite.accepting") : t("invite.acceptButton")}
        icon={
          joining
            ? (color) => <ActivityIndicator color={color} size="small" />
            : undefined
        }
        onPress={() => void accept()}
        disabled={joining}
        testID="invite-accept"
      />
      <Button
        variant="outline"
        label={t("invite.goHome")}
        onPress={goHome}
        testID="invite-home"
      />
    </Card>
  );
}

const styles = StyleSheet.create({
  page: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    padding: space.xl,
  },
  card: {
    width: "100%",
    maxWidth: 440,
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.xxl,
    gap: space.sm,
  },
  title: { fontFamily: fonts.display, fontSize: 28, lineHeight: 34 },
  subtitle: { fontSize: 15, lineHeight: 22 },
  actions: { marginTop: space.lg, gap: space.md },
});
