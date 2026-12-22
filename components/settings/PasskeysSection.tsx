import { useMemo, useState } from "react";
import { View, StyleSheet, Pressable, ActivityIndicator } from "react-native";
import { Text } from "@/components/ui/Text";
import { useTranslation } from "react-i18next";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import { KeyRound, Trash2 } from "lucide-react-native";
import { AuthService, type Passkey } from "@gen/toqui/v1/auth_pb";
import { confirmDestructive } from "@/lib/confirm";
import { useAuthProviders } from "@/lib/hooks/useAuthProviders";
import { PasskeyError, createPasskey, describeThisDevice, passkeysSupported } from "@/lib/passkeys";
import { useTheme } from "@/lib/theme";
import { useTransport } from "@/lib/transport";

const PASSKEYS_KEY = ["passkeys"];

class PasskeyLimitError extends Error {}

function formatDate(passkeyDate: Passkey["createdAt"]): string {
  if (!passkeyDate) return "";
  return timestampDate(passkeyDate).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

/** Settings card listing the account's passkeys, with add and remove. Renders nothing when the server has passkeys off. */
export default function PasskeysSection() {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const transport = useTransport();
  const queryClient = useQueryClient();
  const client = useMemo(() => createClient(AuthService, transport), [transport]);
  const { data: authProviders } = useAuthProviders();
  const enabled = authProviders?.passkeys === true;
  const [error, setError] = useState<string | null>(null);

  const passkeys = useQuery({
    queryKey: PASSKEYS_KEY,
    queryFn: async () => (await client.listPasskeys({})).passkeys,
    enabled,
  });

  const add = useMutation({
    mutationFn: async () => {
      // FailedPrecondition means the cap here; from Finish it means a spent ceremony.
      const begin = await client.beginPasskeyRegistration({}).catch((err: unknown) => {
        if (err instanceof ConnectError && err.code === Code.FailedPrecondition) throw new PasskeyLimitError();
        throw err;
      });
      const credentialJson = await createPasskey(begin.optionsJson);
      await client.finishPasskeyRegistration({
        ceremonyId: begin.ceremonyId,
        credentialJson,
        passkeyName: describeThisDevice(),
      });
    },
    onMutate: () => setError(null),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: PASSKEYS_KEY }),
    onError: (err) => {
      if (err instanceof PasskeyError && err.reason === "cancelled") return;
      if (err instanceof PasskeyError && err.reason === "alreadyRegistered") {
        setError(t("settings.passkeys.errors.alreadyRegistered"));
      } else if (err instanceof PasskeyLimitError) {
        setError(t("settings.passkeys.errors.limit"));
      } else {
        setError(t("settings.passkeys.errors.addFailed"));
      }
    },
  });

  const remove = useMutation({
    mutationFn: async (id: string) => {
      await client.deletePasskey({ id });
    },
    onMutate: () => setError(null),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: PASSKEYS_KEY }),
    onError: (err) => {
      if (err instanceof ConnectError && err.code === Code.FailedPrecondition) {
        setError(t("settings.passkeys.errors.lastMethod"));
      } else {
        setError(t("settings.passkeys.errors.removeFailed"));
      }
    },
  });

  if (!enabled) return null;

  const handleRemove = async (passkey: Passkey) => {
    const confirmed = await confirmDestructive({
      title: t("settings.passkeys.removeTitle"),
      message: t("settings.passkeys.removeMessage", { name: passkey.name }),
      confirmLabel: t("settings.passkeys.remove"),
      cancelLabel: t("common.cancel"),
    });
    if (confirmed) remove.mutate(passkey.id);
  };

  const supported = passkeysSupported();
  const busy = add.isPending || remove.isPending;

  const styles = StyleSheet.create({
    section: {
      backgroundColor: colors.surface,
      borderRadius: 12,
      padding: 16,
      marginBottom: 16,
      borderWidth: 1,
      borderColor: colors.border,
    },
    header: { flexDirection: "row", alignItems: "center", gap: 8, marginBottom: 6 },
    title: { fontSize: 16, fontWeight: "600", color: colors.textSecondary },
    description: { fontSize: 14, color: colors.textSecondary, lineHeight: 20, marginBottom: 12 },
    row: {
      flexDirection: "row",
      alignItems: "center",
      gap: 12,
      paddingVertical: 10,
      borderTopWidth: 1,
      borderTopColor: colors.surfaceTertiary,
    },
    rowText: { flex: 1 },
    name: { fontSize: 15, fontWeight: "600", color: colors.textPrimary },
    meta: { fontSize: 13, color: colors.textSecondary, marginTop: 2 },
    removeButton: { padding: 8 },
    note: { fontSize: 14, color: colors.textSecondary, marginBottom: 12 },
    error: { fontSize: 14, color: colors.error, marginBottom: 12 },
    addButton: {
      borderWidth: 1,
      borderColor: colors.accent,
      borderRadius: 8,
      padding: 12,
      marginTop: 4,
      flexDirection: "row",
      alignItems: "center",
      justifyContent: "center",
      gap: 8,
    },
    addText: { color: colors.accent, fontWeight: "600" },
    disabled: { opacity: 0.5 },
  });

  return (
    <View style={styles.section} testID="passkeys-section">
      <View style={styles.header}>
        <KeyRound color={colors.textSecondary} size={20} />
        <Text style={styles.title}>{t("settings.passkeys.title")}</Text>
      </View>
      <Text style={styles.description}>{t("settings.passkeys.description")}</Text>

      {passkeys.isPending ? <ActivityIndicator color={colors.accent} size="small" /> : null}
      {passkeys.isError ? <Text style={styles.error}>{t("settings.passkeys.errors.loadFailed")}</Text> : null}
      {passkeys.data?.length === 0 ? <Text style={styles.note}>{t("settings.passkeys.empty")}</Text> : null}

      {passkeys.data?.map((passkey) => (
        <View key={passkey.id} style={styles.row} testID={`passkey-${passkey.id}`}>
          <View style={styles.rowText}>
            <Text style={styles.name}>{passkey.name}</Text>
            <Text style={styles.meta}>
              {t("settings.passkeys.created", { date: formatDate(passkey.createdAt) })}
              {" · "}
              {passkey.lastUsedAt
                ? t("settings.passkeys.lastUsed", { date: formatDate(passkey.lastUsedAt) })
                : t("settings.passkeys.neverUsed")}
            </Text>
          </View>
          <Pressable
            style={[styles.removeButton, busy && styles.disabled]}
            onPress={() => handleRemove(passkey)}
            disabled={busy}
            accessibilityRole="button"
            accessibilityLabel={t("settings.passkeys.removeLabel", { name: passkey.name })}
            testID={`passkey-remove-${passkey.id}`}
          >
            <Trash2 color={colors.error} size={18} />
          </Pressable>
        </View>
      ))}

      {error ? (
        <Text style={styles.error} testID="passkeys-error" accessibilityLiveRegion="assertive">
          {error}
        </Text>
      ) : null}

      {supported ? (
        <Pressable
          style={[styles.addButton, busy && styles.disabled]}
          onPress={() => add.mutate()}
          disabled={busy}
          accessibilityRole="button"
          testID="passkey-add"
        >
          {add.isPending ? <ActivityIndicator color={colors.accent} size="small" /> : null}
          <Text style={styles.addText}>
            {add.isPending ? t("settings.passkeys.adding") : t("settings.passkeys.add")}
          </Text>
        </Pressable>
      ) : (
        <Text style={styles.note}>{t("settings.passkeys.unsupported")}</Text>
      )}
    </View>
  );
}
