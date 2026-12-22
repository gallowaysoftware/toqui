import { useMemo, useRef, useState } from "react";
import {
  ActivityIndicator,
  Platform,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { useMutation } from "@tanstack/react-query";
import { createClient } from "@connectrpc/connect";
import { LogOut } from "lucide-react-native";
import FeedbackModal from "@/components/feedback/FeedbackModal";
import PasskeysSection from "@/components/settings/PasskeysSection";
import {
  SettingsLink,
  SettingsSection,
} from "@/components/settings/SettingsSection";
import { ThemePicker } from "@/components/settings/ThemePicker";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import { getConfig } from "@/lib/config";
import { confirmDestructive } from "@/lib/confirm";
import { fonts, READING_WIDTH, space } from "@/lib/design";
import {
  ACCOUNT_EXPORT_FILENAME,
  downloadAccountExport,
} from "@/lib/export/account-export";
import { useTheme } from "@/lib/theme";
import { useTransport } from "@/lib/transport";
import { AuthService } from "@gen/toqui/v1/auth_pb";

const DELETE_WORD = "DELETE";

export default function SettingsScreen() {
  const { t } = useTranslation();
  const { accessToken } = useAuth();
  const { colors } = useTheme();
  if (!accessToken) {
    return (
      <View style={styles.center}>
        <Text style={[styles.note, { color: colors.textSecondary }]}>
          {t("settings.signedOut")}
        </Text>
      </View>
    );
  }
  return <SignedInSettings />;
}

// Its own component so that what was typed and reported here goes when the account signs out.
function SignedInSettings() {
  const { t } = useTranslation();
  const { user, logout, accessToken, refreshTokens } = useAuth();
  const transport = useTransport();
  const { colors } = useTheme();
  const router = useRouter();
  const client = useMemo(
    () => createClient(AuthService, transport),
    [transport],
  );
  const [deleteConfirm, setDeleteConfirm] = useState("");
  const [feedbackVisible, setFeedbackVisible] = useState(false);

  const exportData = useMutation({
    mutationFn: async () => {
      // Called for its record and audit entry; the file comes from the download.
      await client.exportData({});
      await downloadAccountExport(accessToken, refreshTokens);
    },
  });

  const deleteAccount = useMutation({
    mutationFn: async () => {
      await client.deleteAccount({ confirm: true });
      await logout();
    },
  });

  const canDelete = deleteConfirm === DELETE_WORD && !deleteAccount.isPending;

  // A second press while the phone's confirmation is still up would stack another.
  const asking = useRef(false);
  const handleDelete = async () => {
    if (!canDelete || asking.current) return;
    asking.current = true;
    try {
      const confirmed = await confirmDestructive({
        title: t("settings.deleteAccount"),
        message: t("settings.deleteWarning"),
        confirmLabel: t("settings.deleteConfirm"),
        cancelLabel: t("common.cancel"),
      });
      if (confirmed) deleteAccount.mutate();
    } finally {
      asking.current = false;
    }
  };

  return (
    <ScrollView
      style={{ backgroundColor: colors.surfaceSecondary }}
      contentContainerStyle={styles.content}
    >
      <View style={styles.column}>
        <SettingsSection title={t("settings.account")}>
          {user ? (
            <View>
              <Text style={[styles.name, { color: colors.textPrimary }]}>
                {user.name}
              </Text>
              <Text style={[styles.note, { color: colors.textSecondary }]}>
                {user.email}
              </Text>
            </View>
          ) : null}
          <Button
            variant="outline"
            label={t("common.signOut")}
            icon={(color) => <LogOut color={color} size={18} />}
            onPress={logout}
            style={styles.start}
            testID="settings-sign-out"
          />
        </SettingsSection>

        <PasskeysSection />

        {Platform.OS !== "web" ? (
          <SettingsSection title={t("serverSetup.settingsTitle")}>
            <Text
              style={[styles.server, { color: colors.textSecondary }]}
              numberOfLines={1}
            >
              {getConfig().apiUrl}
            </Text>
            <Button
              variant="outline"
              label={t("serverSetup.changeServer")}
              onPress={() => router.push("/server-setup" as never)}
              style={styles.start}
              testID="settings-change-server"
            />
          </SettingsSection>
        ) : null}

        <SettingsSection title={t("settings.appearance.title")}>
          <ThemePicker />
        </SettingsSection>

        <SettingsSection
          title={t("settings.data.title")}
          description={t("settings.data.description")}
        >
          <Button
            variant="outline"
            label={
              exportData.isPending
                ? t("settings.exporting")
                : t("settings.exportData")
            }
            icon={
              exportData.isPending
                ? (color) => <ActivityIndicator color={color} size="small" />
                : undefined
            }
            onPress={() => exportData.mutate()}
            disabled={exportData.isPending}
            style={styles.start}
            testID="settings-export"
          />
          {exportData.isSuccess ? (
            <Text
              style={[styles.note, { color: colors.textSecondary }]}
              accessibilityLiveRegion="polite"
              testID="settings-export-done"
            >
              {t("settings.exported", { filename: ACCOUNT_EXPORT_FILENAME })}
            </Text>
          ) : null}
          {exportData.isError ? (
            <Text
              style={[styles.note, { color: colors.error }]}
              accessibilityLiveRegion="assertive"
              testID="settings-export-error"
            >
              {t("settings.exportFailed")}
            </Text>
          ) : null}
        </SettingsSection>

        <SettingsSection title={t("settings.legal.title")}>
          <View>
            <SettingsLink
              label={t("settings.legal.privacy")}
              onPress={() => router.push("/privacy" as never)}
              testID="settings-privacy"
            />
            <SettingsLink
              label={t("settings.legal.terms")}
              onPress={() => router.push("/terms" as never)}
              testID="settings-terms"
            />
          </View>
        </SettingsSection>

        <SettingsSection
          title={t("settings.feedback.title")}
          description={t("settings.feedback.description")}
        >
          <Button
            variant="outline"
            label={t("settings.feedback.send")}
            onPress={() => setFeedbackVisible(true)}
            style={styles.start}
            testID="settings-feedback"
          />
        </SettingsSection>

        <SettingsSection
          danger
          title={t("settings.deleteAccount")}
          description={t("settings.deleteWarning")}
        >
          <Field
            label={t("settings.typeDelete")}
            value={deleteConfirm}
            onChangeText={setDeleteConfirm}
            placeholder={DELETE_WORD}
            autoCapitalize="characters"
            autoCorrect={false}
            editable={!deleteAccount.isPending}
            testID="settings-delete-confirm"
          />
          {deleteAccount.isError ? (
            <Text
              style={[styles.note, { color: colors.error }]}
              accessibilityLiveRegion="assertive"
              testID="settings-delete-error"
            >
              {t("settings.deleteFailed")}
            </Text>
          ) : null}
          <Button
            variant="danger"
            label={
              deleteAccount.isPending
                ? t("settings.deleting")
                : t("settings.deleteConfirm")
            }
            onPress={handleDelete}
            disabled={!canDelete}
            style={styles.start}
            testID="settings-delete"
          />
        </SettingsSection>
      </View>

      <FeedbackModal
        visible={feedbackVisible}
        onClose={() => setFeedbackVisible(false)}
      />
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  center: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    padding: space.xl,
  },
  content: { padding: space.lg, paddingBottom: space.xxxl },
  column: { width: "100%", maxWidth: READING_WIDTH, gap: space.lg },
  name: { fontFamily: fonts.bodySemibold, fontSize: 16, lineHeight: 22 },
  note: { fontSize: 14, lineHeight: 20 },
  server: { fontFamily: fonts.mono, fontSize: 13 },
  start: { alignSelf: "flex-start" },
});
