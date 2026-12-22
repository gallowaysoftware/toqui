import { useState, useCallback } from "react";
import { ActivityIndicator, StyleSheet } from "react-native";
import {
  AuthDivider,
  AuthError,
  AuthShell,
  AuthSwitch,
} from "@/components/auth/AuthShell";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { Text } from "@/components/ui/Text";
import { fonts } from "@/lib/design";
import { useRouter, Link } from "expo-router";
import { useTranslation } from "react-i18next";
import { Code, ConnectError } from "@connectrpc/connect";
import { KeyRound } from "lucide-react-native";
import { useAuth } from "@/lib/auth";
import { useTheme } from "@/lib/theme";
import { useAuthProviders } from "@/lib/hooks/useAuthProviders";
import { PasskeyError, passkeysSupported } from "@/lib/passkeys";

export default function EmailLoginScreen() {
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const { loginWithEmail, loginWithPasskey } = useAuth();
  const { data: authProviders } = useAuthProviders();
  const showPasskey = authProviders?.passkeys === true && passkeysSupported();

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState<"passkey" | "password" | null>(null);
  const submitting = pending !== null;

  const handleSubmit = useCallback(async () => {
    setError(null);
    const trimmed = email.trim();
    if (!trimmed || !password) {
      setError(t("auth.login.errors.missingFields"));
      return;
    }
    setPending("password");
    try {
      await loginWithEmail(trimmed, password);
      router.replace("/(tabs)" as never);
    } catch (err) {
      // Map ConnectRPC error codes to friendly messages. Anything we don't
      // recognise falls back to the generic copy — we don't surface raw
      // server messages to the user.
      if (err instanceof ConnectError && err.code === Code.Unauthenticated) {
        setError(t("auth.login.errors.invalidCredentials"));
      } else if (
        err instanceof ConnectError &&
        err.code === Code.InvalidArgument
      ) {
        setError(t("auth.login.errors.invalidCredentials"));
      } else {
        setError(t("auth.login.errors.generic"));
      }
    } finally {
      setPending(null);
    }
  }, [email, password, loginWithEmail, router, t]);

  const handlePasskey = useCallback(async () => {
    setError(null);
    setPending("passkey");
    try {
      await loginWithPasskey();
      router.replace("/(tabs)" as never);
    } catch (err) {
      // Closing the browser's passkey prompt is a choice, not an error.
      if (err instanceof PasskeyError && err.reason === "cancelled") return;
      if (err instanceof ConnectError && err.code === Code.ResourceExhausted) {
        setError(t("auth.passkey.errors.tooManyAttempts"));
      } else {
        setError(t("auth.passkey.errors.signInFailed"));
      }
    } finally {
      setPending(null);
    }
  }, [loginWithPasskey, router, t]);

  const spinner = (color: string) => (
    <ActivityIndicator color={color} size="small" />
  );
  // With two ways to sign in the message sits above both of them.
  const errorNode = <AuthError message={error} testID="email-login-error" />;

  return (
    <AuthShell
      homeLink
      title={t("auth.login.title")}
      subtitle={t("auth.login.subtitle")}
      titleTestID="email-login-title"
    >
      {showPasskey ? (
        <>
          {errorNode}
          <Button
            testID="passkey-login"
            label={
              pending === "passkey"
                ? t("auth.passkey.waiting")
                : t("auth.passkey.signIn")
            }
            icon={
              pending === "passkey"
                ? spinner
                : (color) => <KeyRound color={color} size={18} />
            }
            onPress={handlePasskey}
            disabled={submitting}
          />
          <AuthDivider label={t("auth.passkey.orPassword")} />
        </>
      ) : null}

      <Field
        testID="email-login-email"
        label={t("auth.login.emailLabel")}
        value={email}
        onChangeText={setEmail}
        placeholder={t("auth.login.emailPlaceholder")}
        autoCapitalize="none"
        autoCorrect={false}
        autoComplete="email"
        keyboardType="email-address"
        textContentType="emailAddress"
        editable={!submitting}
      />
      <Field
        testID="email-login-password"
        label={t("auth.login.passwordLabel")}
        value={password}
        onChangeText={setPassword}
        placeholder={t("auth.login.passwordPlaceholder")}
        secureTextEntry
        autoComplete="password"
        textContentType="password"
        editable={!submitting}
        returnKeyType="go"
        // The button is disabled while a request is out; Enter has to be too.
        onSubmitEditing={submitting ? undefined : handleSubmit}
      />

      {showPasskey ? null : errorNode}

      <Button
        testID="email-login-submit"
        variant={showPasskey ? "outline" : "primary"}
        label={
          pending === "password"
            ? t("auth.login.submitting")
            : t("auth.login.submit")
        }
        icon={pending === "password" ? spinner : undefined}
        onPress={handleSubmit}
        disabled={submitting}
      />

      <AuthSwitch prompt={t("auth.login.noAccount")}>
        <Link
          href="/auth/email-register"
          replace
          testID="email-login-register-link"
        >
          <Text style={[styles.link, { color: colors.accent }]}>
            {t("auth.login.registerLink")}
          </Text>
        </Link>
      </AuthSwitch>
    </AuthShell>
  );
}

const styles = StyleSheet.create({
  link: { fontFamily: fonts.bodySemibold, fontSize: 14 },
});
