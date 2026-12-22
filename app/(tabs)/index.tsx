import { useEffect } from "react";
import { View, StyleSheet, Pressable, FlatList, ActivityIndicator, ScrollView, Platform } from "react-native";
import { Text } from "@/components/ui/Text";
import { useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { Plus, MapPin, ChevronRight, Crown, Plane, AlertCircle, RefreshCw, Users, Calendar, Globe, MapPinned } from "lucide-react-native";
import { useQueryClient } from "@tanstack/react-query";
import { useAuth } from "@/lib/auth";
import { useGoogleAuth } from "@/lib/google-auth";
import { useTrips } from "@/lib/hooks/useTrips";
import { useOnboarding } from "@/lib/hooks/useOnboarding";
import { needsServerSetup } from "@/lib/config";
import { useAuthProviders } from "@/lib/hooks/useAuthProviders";
import { OIDCSignInButton } from "@/components/auth/OIDCSignInButton";
import { useTheme } from "@/lib/theme";
import { TemplateBrowser } from "@/components/trips/TemplateBrowser";
import { TripStatus } from "@gen/toqui/v1/trip_pb";
import type { Trip } from "@gen/toqui/v1/trip_pb";

const DESTINATIONS = [
  { key: "tokyo", flag: "\u{1F1EF}\u{1F1F5}", title: "Tokyo" },
  { key: "paris", flag: "\u{1F1EB}\u{1F1F7}", title: "Paris" },
  { key: "rome", flag: "\u{1F1EE}\u{1F1F9}", title: "Rome" },
  { key: "bali", flag: "\u{1F1EE}\u{1F1E9}", title: "Bali" },
  { key: "newYork", flag: "\u{1F1FA}\u{1F1F8}", title: "New York" },
] as const;

function TripCard({ trip, onPress, isShared }: { trip: Trip; onPress: () => void; isShared?: boolean }) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const statusConfig: Record<number, { labelKey: string; color: string }> = {
    [TripStatus.PLANNING]: { labelKey: "trips.status.planning", color: colors.info },
    [TripStatus.ACTIVE]: { labelKey: "trips.status.active", color: colors.success },
    [TripStatus.COMPLETED]: { labelKey: "trips.status.completed", color: colors.textTertiary },
  };
  const { labelKey, color: statusColor } = statusConfig[trip.status] ?? { labelKey: "trips.status.planning", color: colors.textTertiary };
  const statusLabel = t(labelKey);

  return (
    <Pressable
      style={{
        backgroundColor: colors.surface,
        borderRadius: 12,
        padding: 16,
        marginBottom: 12,
        flexDirection: "row",
        alignItems: "center",
        borderWidth: 1,
        borderColor: colors.border,
      }}
      onPress={onPress}
      accessibilityLabel={`Open trip: ${trip.title}`}
      accessibilityRole="button"
    >
      <View style={{ flex: 1 }}>
        <View style={{ flexDirection: "row", alignItems: "center", gap: 8, marginBottom: 4 }}>
          <Text style={{ fontSize: 16, fontWeight: "600", color: colors.textPrimary, flex: 1 }} numberOfLines={1}>{trip.title}</Text>
          <View style={{ paddingHorizontal: 8, paddingVertical: 2, borderRadius: 10, backgroundColor: statusColor }}>
            <Text style={{ fontSize: 11, fontWeight: "600", color: "#fff", textTransform: "capitalize" }}>{statusLabel}</Text>
          </View>
          {trip.isUnlocked && (
            <View style={{ flexDirection: "row", alignItems: "center", gap: 3, backgroundColor: colors.accent, paddingHorizontal: 7, paddingVertical: 2, borderRadius: 10 }}>
              <Crown color="#fff" size={10} />
              <Text style={{ fontSize: 11, fontWeight: "700", color: "#fff" }}>{t("trips.proBadge")}</Text>
            </View>
          )}
          {isShared && (
            <View style={{ flexDirection: "row", alignItems: "center", gap: 3, backgroundColor: colors.info, paddingHorizontal: 7, paddingVertical: 2, borderRadius: 10 }}>
              <Users color="#fff" size={10} />
              <Text style={{ fontSize: 11, fontWeight: "600", color: "#fff" }}>{t("trips.sharedBadge")}</Text>
            </View>
          )}
        </View>
        {trip.description ? (
          <Text style={{ fontSize: 14, color: colors.textSecondary, marginBottom: 8 }} numberOfLines={2}>{trip.description}</Text>
        ) : null}
        {trip.destinationCountry ? (
          <View style={{ flexDirection: "row", alignItems: "center", gap: 4 }}>
            <MapPin color={colors.textTertiary} size={14} />
            <Text style={{ fontSize: 12, color: colors.textTertiary }}>{trip.destinationCountry}</Text>
          </View>
        ) : null}
      </View>
      <ChevronRight color={colors.border} size={20} />
    </Pressable>
  );
}

const QUICK_START_CARDS = [
  { key: "weekend", duration: 3, Icon: Calendar },
  { key: "week", duration: 7, Icon: Globe },
  { key: "multiCity", duration: 14, Icon: MapPinned },
] as const;

export default function TripsScreen() {
  const { t } = useTranslation();
  const { accessToken, isLoading: authLoading } = useAuth();
  const router = useRouter();
  const { signIn, isReady: authReady } = useGoogleAuth();
  const queryClient = useQueryClient();
  const { trips, isLoading: tripsLoading, isError: tripsError } = useTrips();
  const { user } = useAuth();
  const { colors } = useTheme();
  const { isOnboardingComplete, isLoading: onboardingLoading } = useOnboarding();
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

  // Redirect to onboarding if user is authenticated but hasn't completed it
  useEffect(() => {
    if (accessToken && !authLoading && !onboardingLoading && isOnboardingComplete === false) {
      router.replace("/onboarding" as never);
    }
  }, [accessToken, authLoading, onboardingLoading, isOnboardingComplete, router]);

  const styles = StyleSheet.create({
    container: { flex: 1, backgroundColor: colors.surfaceSecondary },
    center: { flex: 1, justifyContent: "center", alignItems: "center", padding: 24 },
    signInContent: { flexGrow: 1, justifyContent: "center", padding: 24, alignItems: "center" },
    signInTitle: { fontSize: 36, fontWeight: "bold", color: colors.accent, marginBottom: 4 },
    signInTagline: { fontSize: 17, color: colors.textSecondary, textAlign: "center", marginBottom: 28 },
    valueProps: { marginBottom: 32, width: "100%" },
    valueProp: { fontSize: 14, color: colors.textSecondary, textAlign: "center", lineHeight: 24, marginBottom: 6 },
    signInNote: { fontSize: 12, color: colors.textTertiary, textAlign: "center", marginTop: 12 },
    welcomeContent: { padding: 24, alignItems: "center" },
    welcomeIcon: { marginTop: 32, marginBottom: 16 },
    welcomeTitle: { fontSize: 24, fontWeight: "bold", color: colors.textPrimary, marginBottom: 6, textAlign: "center" },
    welcomeSubtitle: { fontSize: 15, color: colors.textSecondary, textAlign: "center", marginBottom: 28 },
    destinationList: { width: "100%", marginBottom: 24 },
    destinationCard: {
      flexDirection: "row",
      alignItems: "center",
      backgroundColor: colors.surface,
      borderRadius: 12,
      padding: 14,
      marginBottom: 10,
      borderWidth: 1,
      borderColor: colors.border,
    },
    destinationFlag: { fontSize: 28, marginRight: 12 },
    destinationInfo: { flex: 1 },
    destinationName: { fontSize: 16, fontWeight: "600", color: colors.textPrimary },
    destinationHook: { fontSize: 13, color: colors.textTertiary, marginTop: 2 },
    primaryButton: {
      backgroundColor: colors.accent,
      borderRadius: 8,
      paddingVertical: 14,
      paddingHorizontal: 24,
      flexDirection: "row",
      alignItems: "center",
      gap: 8,
    },
    primaryButtonBlock: {
      backgroundColor: colors.accent,
      borderRadius: 8,
      paddingVertical: 14,
      paddingHorizontal: 24,
      flexDirection: "row",
      alignItems: "center",
      justifyContent: "center",
      gap: 8,
      width: "100%",
      maxWidth: 320,
    },
    secondaryButtonBlock: {
      backgroundColor: colors.surface,
      borderRadius: 8,
      paddingVertical: 14,
      paddingHorizontal: 24,
      flexDirection: "row",
      alignItems: "center",
      justifyContent: "center",
      gap: 8,
      borderWidth: 1,
      borderColor: colors.borderStrong,
      width: "100%",
      maxWidth: 320,
    },
    secondaryButtonText: { color: colors.textPrimary, fontSize: 16, fontWeight: "600" },
    createAccountLink: { color: colors.accent, fontSize: 14, fontWeight: "600", marginTop: 16 },
    changeServerLink: { color: colors.textTertiary, fontSize: 13, marginTop: 20, textDecorationLine: "underline" },
    authSeparator: {
      flexDirection: "row",
      alignItems: "center",
      width: "100%",
      maxWidth: 320,
      marginVertical: 14,
      gap: 8,
    },
    authSeparatorLine: { flex: 1, height: 1, backgroundColor: colors.border },
    authSeparatorText: { color: colors.textTertiary, fontSize: 12, textTransform: "uppercase" },
    disabledButton: { opacity: 0.5 },
    buttonText: { color: "#fff", fontSize: 16, fontWeight: "600" },
    listContent: { padding: 16 },
    newTripButton: {
      flexDirection: "row",
      alignItems: "center",
      justifyContent: "center",
      gap: 8,
      padding: 14,
      backgroundColor: colors.surface,
      borderRadius: 12,
      borderWidth: 1,
      borderColor: colors.accent,
      borderStyle: "dashed",
      marginBottom: 12,
    },
    newTripText: { color: colors.accent, fontSize: 16, fontWeight: "600" },
    errorCard: {
      backgroundColor: colors.errorBg,
      borderRadius: 16,
      padding: 24,
      alignItems: "center",
      maxWidth: 320,
      width: "100%",
    },
    errorIcon: { marginBottom: 12 },
    errorTitle: { fontSize: 18, fontWeight: "600", color: colors.textPrimary, marginBottom: 6, textAlign: "center" },
    errorSubtitle: { fontSize: 14, color: colors.textSecondary, textAlign: "center", marginBottom: 20 },
    retryButton: {
      backgroundColor: colors.accent,
      borderRadius: 8,
      paddingVertical: 12,
      paddingHorizontal: 28,
      flexDirection: "row",
      alignItems: "center",
      gap: 8,
    },
    retryButtonText: { color: "#fff", fontSize: 15, fontWeight: "600" },
  });

  if (authLoading) {
    return (
      <View style={styles.center}>
        <ActivityIndicator size="large" color={colors.accent} />
      </View>
    );
  }

  if (!accessToken) {
    return (
      <ScrollView style={styles.container} contentContainerStyle={styles.signInContent}>
        <Plane color={colors.accent} size={48} style={styles.welcomeIcon} />
        <Text style={styles.signInTitle}>{t("common.appName")}</Text>
        <Text style={styles.signInTagline}>{t("common.tagline")}</Text>

        <View style={styles.valueProps}>
          <Text style={styles.valueProp}>{t("home.valueProps.experts")}</Text>
          <Text style={styles.valueProp}>{t("home.valueProps.itineraries")}</Text>
          <Text style={styles.valueProp}>{t("home.valueProps.export")}</Text>
          <Text style={styles.valueProp}>{t("home.valueProps.free")}</Text>
        </View>

        <Pressable
          style={styles.primaryButtonBlock}
          onPress={() => router.push("/auth/email-login" as never)}
          accessibilityRole="button"
          testID="signin-email"
        >
          <Text style={styles.buttonText}>{t("common.signInWithEmail")}</Text>
        </Pressable>

        {googleEnabled ? (
          <>
            <View style={styles.authSeparator}>
              <View style={styles.authSeparatorLine} />
              <Text style={styles.authSeparatorText}>{t("common.or")}</Text>
              <View style={styles.authSeparatorLine} />
            </View>
            <Pressable
              style={[styles.secondaryButtonBlock, !authReady && styles.disabledButton]}
              onPress={signIn}
              disabled={!authReady}
              accessibilityRole="button"
              testID="signin-google"
            >
              <Text style={styles.secondaryButtonText}>{t("common.getStarted")}</Text>
            </Pressable>
          </>
        ) : null}

        {oidcEnabled ? <OIDCSignInButton showSeparator={!googleEnabled} /> : null}

        <Pressable
          onPress={() => router.push("/auth/email-register" as never)}
          accessibilityRole="link"
          testID="signin-create-account"
        >
          <Text style={styles.createAccountLink}>{t("common.createAccount")}</Text>
        </Pressable>

        <Text style={styles.signInNote}>{t("home.signInNote")}</Text>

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
            <Text style={styles.changeServerLink}>{t("serverSetup.changeServer")}</Text>
          </Pressable>
        )}
      </ScrollView>
    );
  }

  if (tripsLoading) {
    return (
      <View style={styles.center}>
        <ActivityIndicator size="large" color={colors.accent} />
      </View>
    );
  }

  if (tripsError) {
    return (
      <View style={styles.center}>
        <View style={styles.errorCard}>
          <AlertCircle color={colors.error} size={40} style={styles.errorIcon as object} />
          <Text style={styles.errorTitle} accessibilityLiveRegion="assertive">{t("trips.loadError")}</Text>
          <Text style={styles.errorSubtitle}>{t("trips.loadErrorSubtitle")}</Text>
          <Pressable
            style={styles.retryButton}
            onPress={() => void queryClient.invalidateQueries({ queryKey: ["trips"] })}
          >
            <RefreshCw color="#fff" size={16} />
            <Text style={styles.retryButtonText}>{t("common.retry")}</Text>
          </Pressable>
        </View>
      </View>
    );
  }

  if (!trips || trips.length === 0) {
    return (
      <ScrollView style={styles.container} contentContainerStyle={styles.welcomeContent}>
        <Plane color={colors.accent} size={40} style={styles.welcomeIcon} />
        <Text style={styles.welcomeTitle}>{t("home.welcomeTitle")}</Text>
        <Text style={styles.welcomeSubtitle}>{t("home.welcomeSubtitle")}</Text>

        <View style={styles.destinationList}>
          {QUICK_START_CARDS.map((card) => (
            <Pressable
              key={card.key}
              style={styles.destinationCard}
              onPress={() =>
                router.push({
                  pathname: "/trips/new" as never,
                  params: { duration: String(card.duration) },
                })
              }
              accessibilityLabel={t(`trips.quickStart.${card.key}.title`)}
              accessibilityRole="button"
              testID={`quick-start-${card.key}`}
            >
              <View style={{
                width: 44,
                height: 44,
                borderRadius: 22,
                backgroundColor: colors.accentSoft,
                justifyContent: "center",
                alignItems: "center",
                marginRight: 12,
              }}>
                <card.Icon color={colors.accent} size={22} />
              </View>
              <View style={styles.destinationInfo}>
                <Text style={styles.destinationName}>
                  {t(`trips.quickStart.${card.key}.title`)}
                </Text>
                <Text style={styles.destinationHook}>
                  {t(`trips.quickStart.${card.key}.description`)}
                </Text>
              </View>
              <ChevronRight color={colors.border} size={18} />
            </Pressable>
          ))}
        </View>

        <Pressable
          style={styles.primaryButton}
          onPress={() => router.push("/trips/new" as never)}
          accessibilityLabel={t("trips.quickStart.customTrip")}
          accessibilityRole="button"
        >
          <Plus color="#fff" size={18} />
          <Text style={styles.buttonText}>{t("trips.quickStart.customTrip")}</Text>
        </Pressable>

        <View style={{ marginTop: 32, width: "100%" }}>
          <Text style={{ fontSize: 22, fontWeight: "700", color: colors.textPrimary, marginBottom: 4 }}>{t("trips.templates.title")}</Text>
          <Text style={{ fontSize: 14, color: colors.textSecondary, marginBottom: 16 }}>{t("trips.templates.subtitle")}</Text>
          <TemplateBrowser />
        </View>
      </ScrollView>
    );
  }

  return (
    <View style={styles.container}>
      <FlatList
        data={trips}
        keyExtractor={(item) => item.id}
        renderItem={({ item }) => (
          <TripCard
            trip={item}
            isShared={!!user && item.userId !== user.id}
            onPress={() => router.push(`/trips/${item.id}` as never)}
          />
        )}
        contentContainerStyle={styles.listContent}
        ListHeaderComponent={
          <Pressable
            style={styles.newTripButton}
            onPress={() => router.push("/trips/new" as never)}
            accessibilityLabel="New Trip"
            accessibilityRole="button"
          >
            <Plus color={colors.accent} size={18} />
            <Text style={styles.newTripText}>{t("trips.newTrip")}</Text>
          </Pressable>
        }
        ListFooterComponent={
          <View style={{ marginTop: 20, paddingBottom: 16 }}>
            <Text style={{ fontSize: 18, fontWeight: "700", color: colors.textPrimary, marginBottom: 4 }}>{t("trips.templates.title")}</Text>
            <Text style={{ fontSize: 13, color: colors.textSecondary, marginBottom: 12 }}>{t("trips.templates.subtitle")}</Text>
            <TemplateBrowser compact />
          </View>
        }
      />
    </View>
  );
}
