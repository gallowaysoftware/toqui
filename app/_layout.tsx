import { useEffect, useState } from "react";
import { View, StyleSheet } from "react-native";
import { Stack, usePathname } from "expo-router";
import { useTranslation } from "react-i18next";
import { StatusBar } from "expo-status-bar";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { AuthProvider } from "@/lib/auth";
import { TransportProvider } from "@/lib/transport";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import { I18nProvider } from "@/lib/i18n";
import { ThemeProvider, useTheme } from "@/lib/theme";
import { AIDisclaimerGate } from "@/components/auth/AIDisclaimerGate";
import { SessionReturn } from "@/components/auth/SessionReturn";
import { OfflineBanner } from "@/components/OfflineBanner";
import { HeaderBack } from "@/components/shell/HeaderBack";
import { SideRail } from "@/components/shell/SideRail";
import { loadConfig, onConfigChange } from "@/lib/config";
import { CONTENT_MAX_WIDTH, fonts } from "@/lib/design";
import { useAppFonts } from "@/lib/fonts";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { isEdgeToEdge, useShowRail } from "@/lib/hooks/useShowRail";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 1000 * 60,
      retry: 1,
    },
  },
});

function Shell() {
  const { colors, isDark } = useTheme();
  const { t } = useTranslation();
  const isWide = useIsWide();
  const showRail = useShowRail();
  const insets = useSafeAreaInsets();
  const fullBleed = isEdgeToEdge(usePathname());

  return (
    <View
      style={[layoutStyles.shell, { backgroundColor: colors.surfaceSecondary }]}
    >
      <StatusBar style={isDark ? "light" : "dark"} />
      <SessionReturn />
      {showRail && (
        // The rail is dark in both themes; under the status bar it would hide the clock on a tablet.
        <View style={[layoutStyles.railSlot, { paddingTop: insets.top }]}>
          <SideRail />
        </View>
      )}
      {/* The limit sits outside the navigator so the gutters take the page colour, not the navigator's own. */}
      <View style={layoutStyles.stage}>
        <View
          style={[
            layoutStyles.content,
            isWide && !fullBleed && layoutStyles.wideContent,
            // No header here on a wide screen, and a dark panel that would hide the clock under the status bar.
            isWide && fullBleed && { paddingTop: insets.top },
          ]}
        >
          <Stack
            screenOptions={{
              headerStyle: { backgroundColor: colors.surfaceSecondary },
              headerTintColor: colors.textPrimary,
              headerTitleStyle: { fontFamily: fonts.display, fontSize: 20 },
              headerShadowVisible: false,
              contentStyle: { backgroundColor: colors.surfaceSecondary },
              headerLeft: () => <HeaderBack fallback="/" />,
            }}
          >
            <Stack.Screen name="(tabs)" options={{ headerShown: false }} />
            <Stack.Screen
              name="trips/[tripId]"
              options={{ headerShown: false }}
            />
            <Stack.Screen
              name="trips/new"
              options={{ title: t("nav.newTrip") }}
            />
            <Stack.Screen
              name="trips/invite"
              options={{ title: t("nav.invite") }}
            />
            <Stack.Screen
              name="auth/callback"
              options={{ headerShown: false }}
            />
            <Stack.Screen
              name="auth/email-login"
              options={{ title: t("nav.signIn"), headerShown: !isWide }}
            />
            <Stack.Screen
              name="auth/email-register"
              options={{ title: t("nav.createAccount"), headerShown: !isWide }}
            />
            <Stack.Screen
              name="shared/[token]"
              options={{ headerShown: false }}
            />
            <Stack.Screen
              name="privacy"
              options={{ title: "Privacy Policy" }}
            />
            <Stack.Screen
              name="terms"
              options={{ title: "Terms of Service" }}
            />
            <Stack.Screen name="onboarding" options={{ headerShown: false }} />
            <Stack.Screen
              name="server-setup"
              options={{ headerShown: false }}
            />
          </Stack>
        </View>
      </View>
    </View>
  );
}

export default function RootLayout() {
  const [configLoaded, setConfigLoaded] = useState(false);
  // Bumped when the user switches servers (native bring-your-own-server).
  // Keying the provider tree on it remounts everything, so the ConnectRPC
  // transports are rebuilt against the new API URL.
  const [configEpoch, setConfigEpoch] = useState(0);
  const fontsReady = useAppFonts();

  useEffect(() => {
    loadConfig().then(() => {
      setConfigLoaded(true);
    });
  }, []);

  useEffect(() => onConfigChange(() => setConfigEpoch((n) => n + 1)), []);

  if (!configLoaded || !fontsReady) return null;

  return (
    <ThemeProvider key={configEpoch}>
      <I18nProvider>
        <QueryClientProvider client={queryClient}>
          <AuthProvider>
            <TransportProvider>
              <AIDisclaimerGate>
                <ErrorBoundary>
                  <View style={layoutStyles.root}>
                    <OfflineBanner />
                    <Shell />
                  </View>
                </ErrorBoundary>
              </AIDisclaimerGate>
            </TransportProvider>
          </AuthProvider>
        </QueryClientProvider>
      </I18nProvider>
    </ThemeProvider>
  );
}

const layoutStyles = StyleSheet.create({
  root: {
    flex: 1,
  },
  shell: {
    flex: 1,
    flexDirection: "row",
  },
  railSlot: {
    flexDirection: "row",
  },
  stage: {
    flex: 1,
    alignItems: "center",
  },
  content: {
    flex: 1,
    width: "100%",
  },
  wideContent: {
    maxWidth: CONTENT_MAX_WIDTH,
  },
});
