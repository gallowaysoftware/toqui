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

export default function EmailRegisterScreen() {
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const { registerWithEmail, registerWithPasskey } = useAuth();
  const { data: authProviders } = useAuthProviders();
  const showPasskey = authProviders?.passkeys === true && passkeysSupported();

  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState<"passkey" | "password" | null>(null);
  const submitting = pending !== null;

  const handleSubmit = useCallback(async () => {
    setError(null);
    const trimmedName = name.trim();
    const trimmedEmail = email.trim();
    if (!trimmedName || !trimmedEmail || !password) {
      setError(t("auth.register.errors.missingFields"));
      return;
    }
    setPending("password");
    try {
      await registerWithEmail(trimmedEmail, password, trimmedName);
      router.replace("/(tabs)" as never);
    } catch (err) {
      if (err instanceof ConnectError && err.code === Code.AlreadyExists) {
        setError(t("auth.register.errors.alreadyExists"));
      } else if (
        err instanceof ConnectError &&
        err.code === Code.InvalidArgument
      ) {
        setError(t("auth.register.errors.invalidArgument"));
      } else {
        setError(t("auth.register.errors.generic"));
      }
    } finally {
      setPending(null);
    }
  }, [name, email, password, registerWithEmail, router, t]);

  const handlePasskey = useCallback(async () => {
    setError(null);
    const trimmedName = name.trim();
    const trimmedEmail = email.trim();
    if (!trimmedName || !trimmedEmail) {
      setError(t("auth.passkey.errors.missingFields"));
      return;
    }
    setPending("passkey");
    try {
      await registerWithPasskey(trimmedEmail, trimmedName);
      router.replace("/(tabs)" as never);
    } catch (err) {
      if (err instanceof PasskeyError && err.reason === "cancelled") return;
      // "rejected" wraps the server's answer to the finished passkey; only a
      // lost race for the email is worth telling apart there.
      const server =
        err instanceof PasskeyError && err.reason === "rejected"
          ? err.cause
          : err;
      const code = server instanceof ConnectError ? server.code : undefined;
      if (code === Code.AlreadyExists) {
        setError(t("auth.register.errors.alreadyExists"));
      } else if (err instanceof PasskeyError) {
        setError(t("auth.passkey.errors.createFailed"));
      } else if (code === Code.PermissionDenied) {
        setError(t("auth.passkey.errors.domainNotAllowed"));
      } else if (code === Code.InvalidArgument) {
        setError(t("auth.passkey.errors.invalidDetails"));
      } else {
        setError(t("auth.passkey.errors.createFailed"));
      }
    } finally {
      setPending(null);
    }
  }, [name, email, registerWithPasskey, router, t]);

  const spinner = (color: string) => (
    <ActivityIndicator color={color} size="small" />
  );
  const errorNode = <AuthError message={error} testID="email-register-error" />;

  return (
    <AuthShell
      homeLink
      title={t("auth.register.title")}
      subtitle={
        showPasskey
          ? t("auth.passkey.registerSubtitle")
          : t("auth.register.subtitle")
      }
      titleTestID="email-register-title"
    >
      {showPasskey ? errorNode : null}

      <Field
        testID="email-register-name"
        label={t("auth.register.nameLabel")}
        value={name}
        onChangeText={setName}
        placeholder={t("auth.register.namePlaceholder")}
        autoCapitalize="words"
        autoComplete="name"
        textContentType="name"
        editable={!submitting}
      />
      <Field
        testID="email-register-email"
        label={t("auth.register.emailLabel")}
        value={email}
        onChangeText={setEmail}
        placeholder={t("auth.register.emailPlaceholder")}
        autoCapitalize="none"
        autoCorrect={false}
        autoComplete="email"
        keyboardType="email-address"
        textContentType="emailAddress"
        editable={!submitting}
      />

      {showPasskey ? (
        <>
          <Button
            testID="passkey-register"
            label={
              pending === "passkey"
                ? t("auth.passkey.waiting")
                : t("auth.passkey.create")
            }
            icon={
              pending === "passkey"
                ? spinner
                : (color) => <KeyRound color={color} size={18} />
            }
            onPress={handlePasskey}
            disabled={submitting}
          />
          <AuthDivider label={t("auth.passkey.orUsePassword")} />
        </>
      ) : null}

      <Field
        testID="email-register-password"
        label={t("auth.register.passwordLabel")}
        value={password}
        onChangeText={setPassword}
        placeholder={t("auth.register.passwordPlaceholder")}
        secureTextEntry
        autoComplete="new-password"
        textContentType="newPassword"
        editable={!submitting}
        returnKeyType="go"
        // The button is disabled while a request is out; Enter has to be too.
        onSubmitEditing={submitting ? undefined : handleSubmit}
      />

      {showPasskey ? null : errorNode}

      <Button
        testID="email-register-submit"
        variant={showPasskey ? "outline" : "primary"}
        label={
          pending === "password"
            ? t("auth.register.submitting")
            : t("auth.register.submit")
        }
        icon={pending === "password" ? spinner : undefined}
        onPress={handleSubmit}
        disabled={submitting}
      />

      <AuthSwitch prompt={t("auth.register.haveAccount")}>
        <Link
          href="/auth/email-login"
          replace
          testID="email-register-login-link"
        >
          <Text style={[styles.link, { color: colors.accent }]}>
            {t("auth.register.loginLink")}
          </Text>
        </Link>
      </AuthSwitch>
    </AuthShell>
  );
}

const styles = StyleSheet.create({
  link: { fontFamily: fonts.bodySemibold, fontSize: 14 },
});
