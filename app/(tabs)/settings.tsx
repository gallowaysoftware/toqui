import { View, StyleSheet, Pressable, ScrollView, ActivityIndicator, Platform } from "react-native";
import { Text, TextInput } from "@/components/ui/Text";
import { confirmDestructive } from "@/lib/confirm";
import { useMemo, useState } from "react";
import { useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { useMutation } from "@tanstack/react-query";
import { createClient } from "@connectrpc/connect";
import { LogOut, Download, Trash2, User, FileText, Shield, Sun, Moon, Monitor, MessageSquare, Server } from "lucide-react-native";
import FeedbackModal from "@/components/feedback/FeedbackModal";
import PasskeysSection from "@/components/settings/PasskeysSection";
import { useAuth } from "@/lib/auth";
import { useTransport } from "@/lib/transport";
import { getConfig } from "@/lib/config";
import { useTheme } from "@/lib/theme";
import { AuthService } from "@gen/toqui/v1/auth_pb";

export default function SettingsScreen() {
  const { t } = useTranslation();
  const { user, logout, accessToken } = useAuth();
  const transport = useTransport();
  const { colors, mode, setMode } = useTheme();
  const router = useRouter();
  const client = useMemo(() => createClient(AuthService, transport), [transport]);
  const [deleteConfirm, setDeleteConfirm] = useState("");
  const [feedbackVisible, setFeedbackVisible] = useState(false);

  const exportData = useMutation({
    mutationFn: async () => {
      await client.exportData({});
    },
  });

  const deleteAccount = useMutation({
    mutationFn: async () => {
      await client.deleteAccount({});
      await logout();
    },
  });

  const handleDelete = async () => {
    if (deleteConfirm !== "DELETE") return;
    const confirmed = await confirmDestructive({
      title: t("settings.deleteAccount"),
      message: t("settings.deleteWarning"),
      confirmLabel: t("settings.deleteConfirm"),
      cancelLabel: t("common.cancel"),
    });
    if (!confirmed) return;
    deleteAccount.mutate();
  };

  const styles = StyleSheet.create({
    container: { flex: 1, backgroundColor: colors.surfaceSecondary },
    content: { padding: 16, paddingBottom: 40 },
    center: { flex: 1, justifyContent: "center", alignItems: "center" },
    emptyText: { fontSize: 16, color: colors.textSecondary },
    section: {
      backgroundColor: colors.surface,
      borderRadius: 12,
      padding: 16,
      marginBottom: 16,
      borderWidth: 1,
      borderColor: colors.border,
    },
    dangerSection: { borderColor: colors.error },
    sectionHeader: { flexDirection: "row", alignItems: "center", gap: 8, marginBottom: 12 },
    sectionTitle: { fontSize: 16, fontWeight: "600", color: colors.textSecondary },
    accountInfo: { marginBottom: 12 },
    userName: { fontSize: 16, fontWeight: "600", color: colors.textSecondary },
    userEmail: { fontSize: 14, color: colors.textSecondary, marginTop: 2 },
    actionRow: {
      flexDirection: "row",
      alignItems: "center",
      gap: 10,
      paddingVertical: 10,
      borderTopWidth: 1,
      borderTopColor: colors.surfaceTertiary,
    },
    actionText: { fontSize: 15, color: colors.accent, fontWeight: "500" },
    serverUrl: { fontSize: 13, color: colors.textSecondary, marginBottom: 8 },
    linkText: { fontSize: 15, color: colors.textSecondary },
    outlineButton: {
      borderWidth: 1,
      borderColor: colors.accent,
      borderRadius: 8,
      padding: 12,
      alignItems: "center",
    },
    disabledButton: { opacity: 0.5 },
    outlineButtonText: { color: colors.accent, fontWeight: "600" },
    dangerWarning: { fontSize: 14, color: colors.textSecondary, marginBottom: 12, lineHeight: 20 },
    dangerLabel: { fontSize: 13, color: colors.textTertiary, marginBottom: 6 },
    dangerInput: {
      borderWidth: 1,
      borderColor: colors.error,
      borderRadius: 8,
      padding: 10,
      fontSize: 14,
      marginBottom: 12,
      color: colors.textPrimary,
    },
    deleteButton: {
      borderWidth: 1,
      borderColor: colors.error,
      borderRadius: 8,
      padding: 12,
      alignItems: "center",
    },
    deleteText: { color: colors.error, fontWeight: "600" },
    themeRow: { flexDirection: "row", gap: 10 },
    themeOption: {
      flex: 1,
      flexDirection: "row",
      alignItems: "center",
      justifyContent: "center",
      gap: 6,
      padding: 10,
      borderRadius: 8,
      borderWidth: 1,
    },
    themeLabel: { fontSize: 13, fontWeight: "500" },
  });

  if (!accessToken) {
    return (
      <View style={styles.center}>
        <Text style={styles.emptyText}>Sign in to view settings</Text>
      </View>
    );
  }

  return (
    <ScrollView style={styles.container} contentContainerStyle={styles.content}>
      {/* Account Info */}
      <View style={styles.section}>
        <View style={styles.sectionHeader}>
          <User color={colors.textSecondary} size={20} />
          <Text style={styles.sectionTitle}>{t("settings.account")}</Text>
        </View>
        {user && (
          <View style={styles.accountInfo}>
            <Text style={styles.userName}>{user.name}</Text>
            <Text style={styles.userEmail}>{user.email}</Text>
          </View>
        )}
        <Pressable style={styles.actionRow} onPress={logout}>
          <LogOut color={colors.accent} size={18} />
          <Text style={styles.actionText}>{t("common.signOut")}</Text>
        </Pressable>
      </View>

      <PasskeysSection />

      {/* Server (native bring-your-own-server) */}
      {Platform.OS !== "web" && (
        <View style={styles.section}>
          <View style={styles.sectionHeader}>
            <Server color={colors.textSecondary} size={20} />
            <Text style={styles.sectionTitle}>{t("serverSetup.settingsTitle")}</Text>
          </View>
          <Text style={styles.serverUrl} numberOfLines={1}>
            {getConfig().apiUrl}
          </Text>
          <Pressable
            style={styles.actionRow}
            onPress={() => router.push("/server-setup" as never)}
            accessibilityRole="button"
          >
            <Text style={styles.actionText}>{t("serverSetup.changeServer")}</Text>
          </Pressable>
        </View>
      )}

      {/* Data */}
      <View style={styles.section}>
        <View style={styles.sectionHeader}>
          <Download color={colors.textSecondary} size={20} />
          <Text style={styles.sectionTitle}>{t("settings.exportData")}</Text>
        </View>
        <Pressable
          style={[styles.outlineButton, exportData.isPending && styles.disabledButton]}
          onPress={() => exportData.mutate()}
          disabled={exportData.isPending}
        >
          {exportData.isPending ? (
            <ActivityIndicator color={colors.accent} size="small" />
          ) : (
            <Text style={styles.outlineButtonText}>
              {exportData.isSuccess ? t("settings.exported") : t("settings.exportData")}
            </Text>
          )}
        </Pressable>
      </View>

      {/* Appearance */}
      <View style={[styles.section, { backgroundColor: colors.surface, borderColor: colors.border }]}>
        <View style={styles.sectionHeader}>
          <Sun color={colors.textPrimary} size={20} />
          <Text style={[styles.sectionTitle, { color: colors.textPrimary }]}>Appearance</Text>
        </View>
        <View style={styles.themeRow}>
          {([
            { key: "light" as const, label: "Light", Icon: Sun },
            { key: "dark" as const, label: "Dark", Icon: Moon },
            { key: "system" as const, label: "System", Icon: Monitor },
          ]).map(({ key, label, Icon }) => (
            <Pressable
              key={key}
              style={[
                styles.themeOption,
                { borderColor: mode === key ? colors.accent : colors.border },
                mode === key && { backgroundColor: colors.accentSoft },
              ]}
              onPress={() => setMode(key)}
            >
              <Icon color={mode === key ? colors.accent : colors.textSecondary} size={18} />
              <Text style={[styles.themeLabel, { color: mode === key ? colors.accent : colors.textSecondary }]}>{label}</Text>
            </Pressable>
          ))}
        </View>
      </View>

      {/* Legal */}
      <View style={styles.section}>
        <View style={styles.sectionHeader}>
          <FileText color={colors.textSecondary} size={20} />
          <Text style={styles.sectionTitle}>Legal</Text>
        </View>
        <Pressable style={styles.actionRow} onPress={() => router.push("/privacy" as never)}>
          <Shield color={colors.textSecondary} size={16} />
          <Text style={styles.linkText}>Privacy Policy</Text>
        </Pressable>
        <Pressable style={styles.actionRow} onPress={() => router.push("/terms" as never)}>
          <FileText color={colors.textSecondary} size={16} />
          <Text style={styles.linkText}>Terms of Service</Text>
        </Pressable>
      </View>

      {/* Help & Feedback */}
      <View style={styles.section}>
        <View style={styles.sectionHeader}>
          <MessageSquare color={colors.textSecondary} size={20} />
          <Text style={styles.sectionTitle}>{t("feedback.title")}</Text>
        </View>
        <Pressable style={styles.outlineButton} onPress={() => setFeedbackVisible(true)}>
          <Text style={styles.outlineButtonText}>{t("feedback.title")}</Text>
        </Pressable>
      </View>

      <FeedbackModal
        visible={feedbackVisible}
        onClose={() => setFeedbackVisible(false)}
      />

      {/* Danger Zone */}
      <View style={[styles.section, styles.dangerSection]}>
        <View style={styles.sectionHeader}>
          <Trash2 color={colors.error} size={20} />
          <Text style={[styles.sectionTitle, { color: colors.error }]}>{t("settings.deleteAccount")}</Text>
        </View>
        <Text style={styles.dangerWarning}>{t("settings.deleteWarning")}</Text>
        <Text style={styles.dangerLabel}>{t("settings.typeDelete")}</Text>
        <TextInput
          style={styles.dangerInput}
          value={deleteConfirm}
          onChangeText={setDeleteConfirm}
          placeholder="DELETE"
          placeholderTextColor={colors.borderStrong}
          autoCapitalize="characters"
        />
        <Pressable
          style={[styles.deleteButton, (deleteConfirm !== "DELETE" || deleteAccount.isPending) && styles.disabledButton]}
          onPress={handleDelete}
          disabled={deleteConfirm !== "DELETE" || deleteAccount.isPending}
        >
          <Text style={styles.deleteText}>
            {deleteAccount.isPending ? t("settings.deleting") : t("settings.deleteConfirm")}
          </Text>
        </Pressable>
      </View>
    </ScrollView>
  );
}
