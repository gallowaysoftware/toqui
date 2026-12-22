import { useState, useCallback } from "react";
import {
  View,
  Pressable,
  StyleSheet,
  KeyboardAvoidingView,
  Platform,
  ScrollView,
  ActivityIndicator,
} from "react-native";
import { Text, TextInput } from "@/components/ui/Text";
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
      const server = err instanceof PasskeyError && err.reason === "rejected" ? err.cause : err;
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

  const styles = StyleSheet.create({
    container: { flex: 1, backgroundColor: colors.surfaceSecondary },
    scroll: { flexGrow: 1, justifyContent: "center", padding: 24 },
    title: { fontSize: 28, fontWeight: "700", color: colors.textPrimary, marginBottom: 6 },
    subtitle: { fontSize: 15, color: colors.textSecondary, marginBottom: 24 },
    label: { fontSize: 14, fontWeight: "600", color: colors.textPrimary, marginBottom: 6 },
    input: {
      borderWidth: 1,
      borderColor: colors.inputBorder,
      backgroundColor: colors.inputBg,
      color: colors.textPrimary,
      borderRadius: 8,
      paddingHorizontal: 12,
      paddingVertical: 12,
      fontSize: 16,
      marginBottom: 16,
    },
    error: {
      color: colors.error,
      fontSize: 14,
      marginBottom: 12,
    },
    primaryButton: {
      backgroundColor: colors.accent,
      borderRadius: 8,
      paddingVertical: 14,
      paddingHorizontal: 24,
      flexDirection: "row",
      alignItems: "center",
      justifyContent: "center",
      gap: 8,
    },
    disabledButton: { opacity: 0.5 },
    buttonText: { color: "#fff", fontSize: 16, fontWeight: "600" },
    secondaryButton: {
      borderWidth: 1,
      borderColor: colors.accent,
      borderRadius: 8,
      paddingVertical: 14,
      paddingHorizontal: 24,
      flexDirection: "row",
      alignItems: "center",
      justifyContent: "center",
      gap: 8,
    },
    secondaryButtonText: { color: colors.accent, fontSize: 16, fontWeight: "600" },
    divider: { flexDirection: "row", alignItems: "center", gap: 12, marginVertical: 20 },
    dividerLine: { flex: 1, height: 1, backgroundColor: colors.border },
    dividerText: { color: colors.textTertiary, fontSize: 13 },
    switchRow: {
      flexDirection: "row",
      justifyContent: "center",
      alignItems: "center",
      marginTop: 20,
      gap: 6,
    },
    switchText: { color: colors.textSecondary, fontSize: 14 },
    switchLink: { color: colors.accent, fontSize: 14, fontWeight: "600" },
  });

  // With two ways to finish the form the message sits above both of them.
  const errorNode = error ? (
    <Text style={styles.error} testID="email-register-error" accessibilityLiveRegion="assertive">
      {error}
    </Text>
  ) : null;

  return (
    <KeyboardAvoidingView
      style={styles.container}
      behavior={Platform.OS === "ios" ? "padding" : undefined}
    >
      <ScrollView
        contentContainerStyle={styles.scroll}
        keyboardShouldPersistTaps="handled"
      >
        <Text style={styles.title} testID="email-register-title">
          {t("auth.register.title")}
        </Text>
        <Text style={styles.subtitle}>
          {showPasskey ? t("auth.passkey.registerSubtitle") : t("auth.register.subtitle")}
        </Text>
        {showPasskey ? errorNode : null}

        <Text style={styles.label}>{t("auth.register.nameLabel")}</Text>
        <TextInput
          testID="email-register-name"
          style={styles.input}
          value={name}
          onChangeText={setName}
          placeholder={t("auth.register.namePlaceholder")}
          placeholderTextColor={colors.textTertiary}
          autoCapitalize="words"
          autoComplete="name"
          textContentType="name"
          editable={!submitting}
        />

        <Text style={styles.label}>{t("auth.register.emailLabel")}</Text>
        <TextInput
          testID="email-register-email"
          style={styles.input}
          value={email}
          onChangeText={setEmail}
          placeholder={t("auth.register.emailPlaceholder")}
          placeholderTextColor={colors.textTertiary}
          autoCapitalize="none"
          autoCorrect={false}
          autoComplete="email"
          keyboardType="email-address"
          textContentType="emailAddress"
          editable={!submitting}
        />

        {showPasskey ? (
          <>
            <Pressable
              testID="passkey-register"
              style={[styles.primaryButton, submitting && styles.disabledButton]}
              onPress={handlePasskey}
              disabled={submitting}
              accessibilityRole="button"
            >
              {pending === "passkey" ? <ActivityIndicator color="#fff" size="small" /> : <KeyRound color="#fff" size={18} />}
              <Text style={styles.buttonText}>
                {pending === "passkey" ? t("auth.passkey.waiting") : t("auth.passkey.create")}
              </Text>
            </Pressable>
            <View style={styles.divider}>
              <View style={styles.dividerLine} />
              <Text style={styles.dividerText}>{t("auth.passkey.orUsePassword")}</Text>
              <View style={styles.dividerLine} />
            </View>
          </>
        ) : null}

        <Text style={styles.label}>{t("auth.register.passwordLabel")}</Text>
        <TextInput
          testID="email-register-password"
          style={styles.input}
          value={password}
          onChangeText={setPassword}
          placeholder={t("auth.register.passwordPlaceholder")}
          placeholderTextColor={colors.textTertiary}
          secureTextEntry
          autoComplete="new-password"
          textContentType="newPassword"
          editable={!submitting}
        />

        {showPasskey ? null : errorNode}

        <Pressable
          testID="email-register-submit"
          style={[showPasskey ? styles.secondaryButton : styles.primaryButton, submitting && styles.disabledButton]}
          onPress={handleSubmit}
          disabled={submitting}
          accessibilityRole="button"
        >
          {pending === "password" ? <ActivityIndicator color={showPasskey ? colors.accent : "#fff"} size="small" /> : null}
          <Text style={showPasskey ? styles.secondaryButtonText : styles.buttonText}>
            {pending === "password" ? t("auth.register.submitting") : t("auth.register.submit")}
          </Text>
        </Pressable>

        <View style={styles.switchRow}>
          <Text style={styles.switchText}>{t("auth.register.haveAccount")}</Text>
          <Link href="/auth/email-login" replace testID="email-register-login-link">
            <Text style={styles.switchLink}>{t("auth.register.loginLink")}</Text>
          </Link>
        </View>
      </ScrollView>
    </KeyboardAvoidingView>
  );
}
