import { useMemo, useState } from "react";
import { View, StyleSheet, ActivityIndicator } from "react-native";
import { Button } from "@/components/ui/Button";
import { IconButton } from "@/components/ui/IconButton";
import { Text } from "@/components/ui/Text";
import { SettingsSection } from "@/components/settings/SettingsSection";
import { fonts, space } from "@/lib/design";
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

  return (
    <SettingsSection
      title={t("settings.passkeys.title")}
      description={t("settings.passkeys.description")}
      testID="passkeys-section"
    >
      {passkeys.isPending ? <ActivityIndicator color={colors.accent} size="small" /> : null}
      {passkeys.isError ? (
        <Text style={[styles.note, { color: colors.error }]}>{t("settings.passkeys.errors.loadFailed")}</Text>
      ) : null}
      {passkeys.data?.length === 0 ? (
        <Text style={[styles.note, { color: colors.textSecondary }]}>{t("settings.passkeys.empty")}</Text>
      ) : null}
      {passkeys.data?.length ? (
        <View>
          {passkeys.data.map((passkey) => (
            <View
              key={passkey.id}
              style={[styles.row, { borderTopColor: colors.border }]}
              testID={`passkey-${passkey.id}`}
            >
              <KeyRound color={colors.textSecondary} size={18} />
              <View style={styles.rowText}>
                <Text style={[styles.name, { color: colors.textPrimary }]}>{passkey.name}</Text>
                <Text style={[styles.meta, { color: colors.textSecondary }]}>
                  {t("settings.passkeys.created", { date: formatDate(passkey.createdAt) })}
                  {" · "}
                  {passkey.lastUsedAt
                    ? t("settings.passkeys.lastUsed", { date: formatDate(passkey.lastUsedAt) })
                    : t("settings.passkeys.neverUsed")}
                </Text>
              </View>
              <IconButton
                label={t("settings.passkeys.removeLabel", { name: passkey.name })}
                icon={() => <Trash2 color={colors.error} size={18} />}
                onPress={() => handleRemove(passkey)}
                disabled={busy}
                testID={`passkey-remove-${passkey.id}`}
              />
            </View>
          ))}
        </View>
      ) : null}

      {error ? (
        <Text
          style={[styles.note, { color: colors.error }]}
          testID="passkeys-error"
          accessibilityLiveRegion="assertive"
        >
          {error}
        </Text>
      ) : null}

      {supported ? (
        <Button
          variant="outline"
          label={add.isPending ? t("settings.passkeys.adding") : t("settings.passkeys.add")}
          icon={
            add.isPending
              ? (color) => <ActivityIndicator color={color} size="small" />
              : (color) => <KeyRound color={color} size={18} />
          }
          onPress={() => add.mutate()}
          disabled={busy}
          style={styles.start}
          testID="passkey-add"
        />
      ) : (
        <Text style={[styles.note, { color: colors.textSecondary }]}>{t("settings.passkeys.unsupported")}</Text>
      )}
    </SettingsSection>
  );
}

const styles = StyleSheet.create({
  row: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.md,
    paddingVertical: space.sm,
    borderTopWidth: 1,
  },
  rowText: { flex: 1 },
  name: { fontFamily: fonts.bodySemibold, fontSize: 15 },
  meta: { fontFamily: fonts.mono, fontSize: 12, marginTop: 2 },
  note: { fontSize: 14, lineHeight: 20 },
  start: { alignSelf: "flex-start" },
});
