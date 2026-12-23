import { useRef, useState } from "react";
import { ActivityIndicator, StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { SettingsSection } from "@/components/settings/SettingsSection";
import { Button } from "@/components/ui/Button";
import { Notice } from "@/components/ui/Notice";
import { Pill } from "@/components/ui/Pill";
import { Text } from "@/components/ui/Text";
import { confirmDestructive } from "@/lib/confirm";
import { fonts, radius, space } from "@/lib/design";
import {
  copyText,
  useStartSharing,
  useStopSharing,
  useTripSharing,
} from "@/lib/hooks/useTripSharing";
import { useTheme } from "@/lib/theme";

/** Trip settings, owner only: whether the trip has a public link, the link, and the way to make or stop it. */
export function TripSharingSection({ tripId }: { tripId: string }) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const sharing = useTripSharing(tripId);
  const start = useStartSharing(tripId);
  const stop = useStopSharing(tripId);
  const [copy, setCopy] = useState<"copied" | "failed" | null>(null);
  // A second press while the phone's confirmation is still up would stack another.
  const asking = useRef(false);

  const link = sharing.data?.link ?? null;
  const busy = start.isPending || stop.isPending;

  const ask = async (
    question: Parameters<typeof confirmDestructive>[0],
    then: () => Promise<unknown>,
  ) => {
    if (asking.current) return;
    asking.current = true;
    try {
      if (!(await confirmDestructive(question))) return;
      setCopy(null);
      start.reset();
      stop.reset();
      // The outcome is read off the mutation; a rejection has nowhere else to go.
      await then().catch(() => undefined);
    } finally {
      asking.current = false;
    }
  };

  const handleStart = () =>
    ask(
      {
        title: t("sharing.startConfirmTitle"),
        message: t("sharing.startConfirmMessage"),
        confirmLabel: t("sharing.startConfirm"),
        cancelLabel: t("common.cancel"),
        destructive: false,
      },
      () => start.mutateAsync(),
    );

  const handleStop = () =>
    ask(
      {
        title: t("sharing.stopConfirmTitle"),
        message: t("sharing.stopConfirmMessage"),
        confirmLabel: t("sharing.stopConfirm"),
        cancelLabel: t("common.cancel"),
      },
      () => stop.mutateAsync(),
    );

  const handleCopy = async () => {
    if (!link) return;
    try {
      await copyText(link);
      setCopy("copied");
    } catch {
      setCopy("failed");
    }
  };

  let body;
  // An answer older than a read that failed is not shown as the state: "Not
  // shared" must never stand over a trip that may be shared.
  if (sharing.data === undefined || sharing.isError) {
    body = sharing.isError ? (
      <>
        <Notice
          tone="error"
          message={t("sharing.loadError")}
          testID="trip-sharing-load-error"
        />
        <Button
          variant="outline"
          label={t("common.retry")}
          onPress={() => void sharing.refetch()}
          style={styles.start}
          testID="trip-sharing-retry"
        />
      </>
    ) : (
      <ActivityIndicator color={colors.accent} style={styles.start} />
    );
  } else if (link) {
    body = (
      <>
        <View style={styles.start}>
          <Pill label={t("sharing.on")} tone="accent" />
        </View>
        <View
          style={[
            styles.linkBox,
            {
              borderColor: colors.border,
              backgroundColor: colors.surfaceSecondary,
            },
          ]}
        >
          <Text
            selectable
            accessibilityLabel={t("sharing.linkLabel")}
            style={[styles.link, { color: colors.textPrimary }]}
            testID="trip-sharing-link"
          >
            {link}
          </Text>
        </View>
        {copy ? (
          <Notice
            tone={copy === "copied" ? "success" : "error"}
            message={t(
              copy === "copied" ? "sharing.copied" : "sharing.copyError",
            )}
            testID="trip-sharing-copy-outcome"
          />
        ) : null}
        {stop.isError ? (
          <Notice
            tone="error"
            message={t("sharing.stopError")}
            testID="trip-sharing-stop-error"
          />
        ) : null}
        <View style={styles.actions}>
          <Button
            variant="outline"
            label={t("sharing.copy")}
            onPress={() => void handleCopy()}
            testID="trip-sharing-copy"
          />
          <Button
            variant="danger"
            label={stop.isPending ? t("sharing.stopping") : t("sharing.stop")}
            onPress={() => void handleStop()}
            disabled={busy}
            testID="trip-sharing-stop"
          />
        </View>
      </>
    );
  } else {
    body = (
      <>
        <View style={styles.start}>
          <Pill label={t("sharing.off")} />
        </View>
        {stop.isSuccess ? (
          <Notice
            tone="success"
            message={t("sharing.stopped")}
            testID="trip-sharing-stopped"
          />
        ) : null}
        {start.isError ? (
          <Notice
            tone="error"
            message={t("sharing.startError")}
            testID="trip-sharing-start-error"
          />
        ) : null}
        <Button
          variant="outline"
          label={start.isPending ? t("sharing.starting") : t("sharing.start")}
          onPress={() => void handleStart()}
          disabled={busy}
          style={styles.start}
          testID="trip-sharing-start"
        />
      </>
    );
  }

  return (
    <SettingsSection
      title={t("sharing.title")}
      description={t("sharing.description")}
      testID="trip-sharing"
    >
      {body}
    </SettingsSection>
  );
}

const styles = StyleSheet.create({
  start: { alignSelf: "flex-start" },
  linkBox: {
    borderWidth: 1,
    borderRadius: radius.control,
    padding: space.md,
  },
  link: { fontFamily: fonts.mono, fontSize: 13, lineHeight: 20 },
  actions: { flexDirection: "row", flexWrap: "wrap", gap: space.md },
});
