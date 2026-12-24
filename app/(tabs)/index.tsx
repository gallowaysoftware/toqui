import { useEffect } from "react";
import {
  ActivityIndicator,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { useQueryClient } from "@tanstack/react-query";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { AlertCircle, Plane, Plus, RefreshCw } from "lucide-react-native";
import { OIDCSignInButton } from "@/components/auth/OIDCSignInButton";
import { NextTripCard } from "@/components/trips/NextTripCard";
import { StartTripCard } from "@/components/trips/StartTripCard";
import { TemplateBrowser } from "@/components/trips/TemplateBrowser";
import { TripCard } from "@/components/trips/TripCard";
import { Button } from "@/components/ui/Button";
import { Notice } from "@/components/ui/Notice";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import { needsServerSetup } from "@/lib/config";
import { fonts, radius, space } from "@/lib/design";
import { useGoogleAuth } from "@/lib/google-auth";
import { useAuthProviders } from "@/lib/hooks/useAuthProviders";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { needsOnboarding, useOnboarding } from "@/lib/hooks/useOnboarding";
import { useTrips } from "@/lib/hooks/useTrips";
import { useTheme } from "@/lib/theme";
import { localToday, nextTrip, orderTrips } from "@/lib/tripDates";

export default function TripsScreen() {
  const { t } = useTranslation();
  const { accessToken, user, endedUserId, isLoading: authLoading } = useAuth();
  const router = useRouter();
  const { signIn, isReady: authReady } = useGoogleAuth();
  const queryClient = useQueryClient();
  const { trips, isLoading: tripsLoading, isError: tripsError } = useTrips();
  const { colors } = useTheme();
  const isWide = useIsWide();
  const insets = useSafeAreaInsets();
  const { isOnboardingComplete, isLoading: onboardingLoading } =
    useOnboarding();
  const { data: authProviders } = useAuthProviders();
  // Hide the Google button unless the server explicitly reports it as
  // available. Treat the unknown / loading state as "off" so we never
  // flash a button that fails as soon as the user taps it. Self-hosted
  // operators without Google credentials get the email-only experience.
  const googleEnabled = authProviders?.googleOauth === true;
  // Same guard for the operator's OIDC/SSO provider (Authelia et al.). The
  // button lives in its own component so its discovery hook only runs when
  // enabled here.
  const oidcEnabled = authProviders?.oidc?.enabled === true;

  // Bring-your-own-server first run (native): no server configured yet —
  // nothing else can work until one is chosen.
  useEffect(() => {
    if (needsServerSetup()) {
      router.replace("/server-setup" as never);
    }
  }, [router]);

  const shouldOnboard = needsOnboarding({
    signedIn: !!accessToken && !authLoading,
    onboardingComplete: onboardingLoading ? null : isOnboardingComplete,
    tripsLoaded: !tripsLoading && !tripsError,
    tripCount: trips.length,
  });
  useEffect(() => {
    if (shouldOnboard) {
      router.replace("/onboarding" as never);
    }
  }, [shouldOnboard, router]);

  const page = { backgroundColor: colors.surfaceSecondary };

  if (authLoading) {
    return (
      <View style={[styles.center, page]}>
        <ActivityIndicator size="large" color={colors.accent} />
      </View>
    );
  }

  if (!accessToken) {
    return (
      <ScrollView
        style={[styles.fill, page]}
        contentContainerStyle={[
          styles.signInContent,
          { paddingTop: insets.top + space.xl },
        ]}
      >
        {endedUserId !== null ? (
          <Notice
            tone="warning"
            message={t("home.signedOut")}
            testID="signed-out-notice"
          />
        ) : null}
        <Plane color={colors.accent} size={48} style={styles.signInIcon} />
        <Text style={[styles.signInTitle, { color: colors.accent }]}>
          {t("common.appName")}
        </Text>
        <Text style={[styles.signInTagline, { color: colors.textSecondary }]}>
          {t("common.tagline")}
        </Text>

        <View style={styles.valueProps}>
          {(["experts", "itineraries", "export", "free"] as const).map(
            (key) => (
              <Text
                key={key}
                style={[styles.valueProp, { color: colors.textSecondary }]}
              >
                {t(`home.valueProps.${key}`)}
              </Text>
            ),
          )}
        </View>

        <Button
          label={t("common.signInWithEmail")}
          onPress={() => router.push("/auth/email-login" as never)}
          style={styles.signInButton}
          testID="signin-email"
        />

        {googleEnabled ? (
          <>
            <View style={styles.authSeparator}>
              <View
                style={[
                  styles.authSeparatorLine,
                  { backgroundColor: colors.border },
                ]}
              />
              <Text
                style={[
                  styles.authSeparatorText,
                  { color: colors.textTertiary },
                ]}
              >
                {t("common.or")}
              </Text>
              <View
                style={[
                  styles.authSeparatorLine,
                  { backgroundColor: colors.border },
                ]}
              />
            </View>
            <Button
              label={t("common.getStarted")}
              variant="outline"
              onPress={signIn}
              disabled={!authReady}
              style={styles.signInButton}
              testID="signin-google"
            />
          </>
        ) : null}

        {oidcEnabled ? (
          <OIDCSignInButton showSeparator={!googleEnabled} />
        ) : null}

        <Pressable
          onPress={() => router.push("/auth/email-register" as never)}
          accessibilityRole="link"
          testID="signin-create-account"
        >
          <Text style={[styles.createAccountLink, { color: colors.accent }]}>
            {t("common.createAccount")}
          </Text>
        </Pressable>

        <Text style={[styles.signInNote, { color: colors.textTertiary }]}>
          {t("home.signInNote")}
        </Text>

        {/* Escape hatch: a saved-but-now-dead server URL would otherwise
            strand a signed-out user here with no way to fix it (the
            first-run gate only fires when NO server is configured, and
            Settings requires auth). Native-only, like server setup. */}
        {Platform.OS !== "web" && (
          <Pressable
            onPress={() => router.push("/server-setup" as never)}
            accessibilityRole="link"
            testID="signin-change-server"
          >
            <Text
              style={[styles.changeServerLink, { color: colors.textTertiary }]}
            >
              {t("serverSetup.changeServer")}
            </Text>
          </Pressable>
        )}
      </ScrollView>
    );
  }

  if (tripsLoading || shouldOnboard) {
    return (
      <View style={[styles.center, page]}>
        <ActivityIndicator size="large" color={colors.accent} />
      </View>
    );
  }

  if (tripsError) {
    return (
      <View style={[styles.center, page]}>
        <View style={[styles.errorCard, { backgroundColor: colors.errorBg }]}>
          <AlertCircle color={colors.error} size={40} />
          <Text
            style={[styles.errorTitle, { color: colors.textPrimary }]}
            accessibilityLiveRegion="assertive"
          >
            {t("trips.loadError")}
          </Text>
          <Text style={[styles.errorSubtitle, { color: colors.textSecondary }]}>
            {t("trips.loadErrorSubtitle")}
          </Text>
          <Button
            label={t("common.retry")}
            icon={(color) => <RefreshCw color={color} size={16} />}
            onPress={() =>
              void queryClient.invalidateQueries({ queryKey: ["trips"] })
            }
          />
        </View>
      </View>
    );
  }

  const today = localToday();
  const next = nextTrip(trips, today);
  const others = orderTrips(trips, today).filter(
    (trip) => trip.id !== next?.id,
  );
  const startTrip = (destination: string) =>
    router.push({
      pathname: "/trips/new" as never,
      params: destination ? { destination } : {},
    });
  const openTrip = (id: string) => router.push(`/trips/${id}` as never);

  return (
    <ScrollView
      style={[styles.fill, page]}
      // Without these the first tap on "Start planning" only closes the keyboard, and the field can sit under it.
      keyboardShouldPersistTaps="handled"
      automaticallyAdjustKeyboardInsets
      contentContainerStyle={[
        styles.page,
        isWide && styles.pageWide,
        { paddingTop: insets.top + (isWide ? space.xxxl : space.xl) },
      ]}
    >
      <View style={styles.header}>
        <Text
          style={[
            styles.heading,
            isWide && styles.headingWide,
            { color: colors.textPrimary },
          ]}
          accessibilityRole="header"
        >
          {t("nav.trips")}
        </Text>
        <Button
          label={t("nav.newTrip")}
          icon={(color) => <Plus color={color} size={18} />}
          onPress={() => router.push("/trips/new" as never)}
          testID="new-trip"
        />
      </View>

      {trips.length === 0 && (
        <View style={styles.welcome}>
          <Text style={[styles.welcomeTitle, { color: colors.textPrimary }]}>
            {t("home.welcomeTitle")}
          </Text>
          <Text
            style={[styles.welcomeSubtitle, { color: colors.textSecondary }]}
          >
            {t("home.welcomeSubtitle")}
          </Text>
        </View>
      )}

      {next && (
        <NextTripCard
          trip={next}
          today={today}
          onOpen={() => openTrip(next.id)}
          onPlan={() => router.push(`/trips/${next.id}/chat` as never)}
        />
      )}

      <View style={styles.grid}>
        {others.map((trip) => (
          <TripCard
            key={trip.id}
            trip={trip}
            isShared={!!user && trip.userId !== user.id}
            onPress={() => openTrip(trip.id)}
          />
        ))}
        <StartTripCard onStart={startTrip} />
      </View>

      <View>
        <Text
          style={[styles.sectionTitle, { color: colors.textPrimary }]}
          accessibilityRole="header"
        >
          {t("trips.templates.title")}
        </Text>
        <Text style={[styles.sectionSubtitle, { color: colors.textSecondary }]}>
          {t("trips.templates.subtitle")}
        </Text>
        <TemplateBrowser compact={trips.length > 0} />
      </View>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  fill: { flex: 1 },
  center: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    padding: space.xl,
  },
  page: { paddingHorizontal: space.lg, paddingBottom: 56, gap: 28 },
  pageWide: { paddingHorizontal: space.xxxl },
  header: {
    flexDirection: "row",
    alignItems: "flex-end",
    justifyContent: "space-between",
    gap: space.lg,
  },
  heading: {
    fontFamily: fonts.display,
    fontSize: 34,
    lineHeight: 38,
    letterSpacing: -1,
  },
  headingWide: { fontSize: 48, lineHeight: 50, letterSpacing: -1.4 },
  welcome: { gap: 6 },
  welcomeTitle: { fontFamily: fonts.display, fontSize: 24, lineHeight: 30 },
  welcomeSubtitle: { fontSize: 15 },
  grid: { flexDirection: "row", flexWrap: "wrap", gap: 20 },
  sectionTitle: { fontFamily: fonts.display, fontSize: 22, marginBottom: 4 },
  sectionSubtitle: { fontSize: 14, marginBottom: space.lg },
  signInContent: {
    flexGrow: 1,
    justifyContent: "center",
    padding: space.xl,
    alignItems: "center",
  },
  signInIcon: { marginTop: space.xxl, marginBottom: space.lg },
  signInTitle: { fontFamily: fonts.display, fontSize: 36, marginBottom: 4 },
  signInTagline: { fontSize: 17, textAlign: "center", marginBottom: 28 },
  valueProps: { marginBottom: space.xxl, width: "100%" },
  valueProp: {
    fontSize: 14,
    textAlign: "center",
    lineHeight: 24,
    marginBottom: 6,
  },
  signInButton: { width: "100%", maxWidth: 320 },
  signInNote: { fontSize: 12, textAlign: "center", marginTop: space.md },
  createAccountLink: { fontSize: 14, fontWeight: "600", marginTop: space.lg },
  changeServerLink: {
    fontSize: 13,
    marginTop: 20,
    textDecorationLine: "underline",
  },
  authSeparator: {
    flexDirection: "row",
    alignItems: "center",
    width: "100%",
    maxWidth: 320,
    marginVertical: 14,
    gap: space.sm,
  },
  authSeparatorLine: { flex: 1, height: 1 },
  authSeparatorText: { fontSize: 12, textTransform: "uppercase" },
  errorCard: {
    borderRadius: radius.card,
    padding: space.xl,
    alignItems: "center",
    maxWidth: 320,
    width: "100%",
    gap: space.sm,
  },
  errorTitle: { fontSize: 18, fontWeight: "600", textAlign: "center" },
  errorSubtitle: { fontSize: 14, textAlign: "center", marginBottom: space.md },
});
