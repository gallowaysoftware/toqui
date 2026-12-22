import { useCallback, useState } from "react";
import { ActivityIndicator, Platform, StyleSheet } from "react-native";
import { Redirect, useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { AuthError, AuthShell } from "@/components/auth/AuthShell";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { Text } from "@/components/ui/Text";
import { useTheme } from "@/lib/theme";
import { useAuth } from "@/lib/auth";
import {
  getConfig,
  needsServerSetup,
  normalizeServerUrl,
  setServerUrl,
} from "@/lib/config";

/**
 * Bring-your-own-server setup (native). Shown on first run when the app
 * has no server configured (App Store / TestFlight builds don't bake one
 * in), and reachable later from Settings to switch servers.
 */
export default function ServerSetupScreen() {
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const { accessToken, logout } = useAuth();

  const firstRun = needsServerSetup();
  const currentUrl = firstRun ? "" : getConfig().apiUrl;
  const [input, setInput] = useState(currentUrl);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Web gets its API URL from the serving host's /config.json — this
  // screen is a native-only concept. (After all hooks, per hooks rules.)
  const isWeb = Platform.OS === "web";

  const handleConnect = useCallback(async () => {
    const normalized = normalizeServerUrl(input);
    if (!normalized) {
      setError(t("serverSetup.invalidUrl"));
      return;
    }

    setChecking(true);
    setError(null);
    try {
      // Verify this is actually a reachable Toqui backend before saving.
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), 8000);
      let ok = false;
      try {
        const res = await fetch(`${normalized}/healthz`, {
          signal: controller.signal,
        });
        const body: unknown = res.ok ? await res.json() : null;
        ok =
          !!body &&
          typeof body === "object" &&
          (body as { status?: string }).status === "ok";
      } finally {
        clearTimeout(timeout);
      }
      if (!ok) {
        setError(t("serverSetup.unreachable"));
        return;
      }

      // Switching servers invalidates the current session — tokens from
      // one server mean nothing to another.
      if (!firstRun && accessToken) {
        await logout();
      }
      await setServerUrl(normalized);
      router.replace("/");
    } catch {
      setError(t("serverSetup.unreachable"));
    } finally {
      setChecking(false);
    }
  }, [input, firstRun, accessToken, logout, router, t]);

  if (isWeb) {
    return <Redirect href="/" />;
  }

  return (
    <AuthShell
      title={t("serverSetup.headline")}
      subtitle={t("serverSetup.subtitle")}
      titleTestID="server-setup-headline"
    >
      <Field
        label={t("serverSetup.urlLabel")}
        value={input}
        onChangeText={(v) => {
          setInput(v);
          setError(null);
        }}
        placeholder="https://toqui.example.com"
        autoCapitalize="none"
        autoCorrect={false}
        keyboardType="url"
        testID="server-setup-input"
        editable={!checking}
        returnKeyType="go"
        onSubmitEditing={checking ? undefined : handleConnect}
        style={error ? { borderColor: colors.error } : undefined}
      />

      <AuthError message={error} testID="server-setup-error" />
      {!firstRun && accessToken ? (
        <Text style={[styles.warning, { color: colors.textSecondary }]}>
          {t("serverSetup.switchWarning")}
        </Text>
      ) : null}

      <Button
        label={t("serverSetup.connect")}
        icon={
          checking
            ? (color) => <ActivityIndicator size="small" color={color} />
            : undefined
        }
        onPress={handleConnect}
        disabled={checking || !input.trim()}
        testID="server-setup-connect"
      />
      {!firstRun && (
        <Button
          variant="outline"
          label={t("common.cancel")}
          onPress={() => router.back()}
          testID="server-setup-cancel"
        />
      )}
    </AuthShell>
  );
}

const styles = StyleSheet.create({
  warning: { fontSize: 13, lineHeight: 19 },
});
