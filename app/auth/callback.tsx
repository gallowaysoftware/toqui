import { View, StyleSheet, ActivityIndicator } from "react-native";
import { Text } from "@/components/ui/Text";
import { useEffect, useState } from "react";
import { Platform } from "react-native";
import { useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/Button";
import { space } from "@/lib/design";
import { useTheme } from "@/lib/theme";
import * as WebBrowser from "expo-web-browser";
import { useAuth } from "@/lib/auth";
import { OIDC_PENDING_KEY } from "@/lib/oidc-auth";

// Attempt to complete the auth session via the popup postMessage flow.
// If window.opener is available (popup not severed by COOP), this resolves
// the promptAsync() promise in the parent window and we're done.
WebBrowser.maybeCompleteAuthSession();

export default function AuthCallbackScreen() {
  const { login, loginWithOIDC } = useAuth();
  const router = useRouter();
  const { t } = useTranslation();
  const { colors } = useTheme();
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    // Fallback for when the popup flow fails (e.g. Google's COOP headers
    // sever window.opener). In that case maybeCompleteAuthSession() above
    // couldn't post the result back, so the popup stays open showing this
    // page. We extract the auth code from the URL and complete login here.
    if (Platform.OS !== "web") return;

    const params = new URLSearchParams(window.location.search);
    const code = params.get("code");

    // Google and OIDC share this callback URI; a marker set before the OIDC
    // redirect tells us which exchange to run. Read AND clear it up front —
    // even when there's no code (consent denied / errored) — so an abandoned
    // OIDC attempt can't misroute a subsequent Google login on this tab.
    let oidcPending = false;
    try {
      oidcPending = sessionStorage.getItem(OIDC_PENDING_KEY) === "1";
      sessionStorage.removeItem(OIDC_PENDING_KEY);
    } catch {
      /* sessionStorage unavailable (private mode / disabled) */
    }

    if (!code) return;

    // If maybeCompleteAuthSession() already handled it (popup closed), this
    // page won't be visible anyway. So it's safe to always attempt login.
    const redirectUri = `${window.location.origin}/auth/callback`;

    // No PKCE on web (see useOIDCAuth).
    const completeLogin = oidcPending
      ? loginWithOIDC(code, redirectUri, "")
      : login(code, redirectUri);

    completeLogin
      .then(() => {
        // signup_completed / signin_completed analytics events removed —
        // the backend's trackNativeSignup fires signup_completed server-side
        // with auth_provider so the frontend duplicate isn't necessary.
        // Check for post-login redirect (e.g., back to shared trip page)
        const postLoginRedirect = sessionStorage.getItem("toqui_post_login_redirect");
        if (postLoginRedirect) {
          sessionStorage.removeItem("toqui_post_login_redirect");
          router.replace(postLoginRedirect as never);
        } else {
          router.replace("/");
        }
      })
      .catch((err) => {
        console.error("OAuth callback login failed:", err);
        setFailed(true);
      });
  }, [login, loginWithOIDC, router]);

  if (failed) {
    return (
      <View style={styles.container}>
        <Text
          style={[styles.text, { color: colors.error }]}
          accessibilityLiveRegion="assertive"
        >
          {t("auth.callback.failed")}
        </Text>
        <Button
          variant="outline"
          label={t("auth.callback.home")}
          onPress={() => router.replace("/")}
        />
      </View>
    );
  }

  return (
    <View style={styles.container}>
      <ActivityIndicator size="large" color={colors.accent} />
      <Text style={[styles.text, { color: colors.textSecondary }]}>
        {t("auth.callback.signingIn")}
      </Text>
    </View>
  );
}

const styles = StyleSheet.create({
  container: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    gap: space.lg,
    padding: space.xl,
  },
  text: { fontSize: 16, textAlign: "center" },
});
