import { useState, useCallback } from "react";
import { ActivityIndicator, StyleSheet, View } from "react-native";
import { useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { AuthShell } from "@/components/auth/AuthShell";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { Field } from "@/components/ui/Field";
import { Pill } from "@/components/ui/Pill";
import { Text } from "@/components/ui/Text";
import { space } from "@/lib/design";
import { useTheme } from "@/lib/theme";
import { useOnboarding } from "@/lib/hooks/useOnboarding";
import { useCreateTrip } from "@/lib/hooks/useTrips";

const SAMPLE_PERSONAS = [
  "tokyo-food",
  "paris-architecture",
  "bali-adventure",
  "rome-history",
] as const;

function formatDate(date: Date): string {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, "0");
  const d = String(date.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

export default function OnboardingScreen() {
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const { completeOnboarding } = useOnboarding();
  const createTrip = useCreateTrip();
  const [destination, setDestination] = useState("");

  // In-app screens — a self-hosted server shouldn't send users to
  // toqui.travel for its legal text.
  const openTerms = useCallback(() => {
    router.push("/terms" as never);
  }, [router]);

  const openPrivacy = useCallback(() => {
    router.push("/privacy" as never);
  }, [router]);

  const handleStartPlanning = useCallback(async () => {
    if (!destination.trim()) return;

    // Implicit terms acceptance on primary CTA press.
    await completeOnboarding();

    try {
      const startDate = new Date();
      startDate.setDate(startDate.getDate() + 14);
      const endDate = new Date(startDate);
      endDate.setDate(endDate.getDate() + 6);

      const trip = await createTrip.mutateAsync({
        title: destination.trim(),
        startDate: formatDate(startDate),
        endDate: formatDate(endDate),
      });

      if (trip) {
        // An empty chat is a poor first screen; the chat asks this once it has loaded.
        // The prompt travels in the chat's URL, so it does not name the destination.
        router.replace({
          pathname: `/trips/${trip.id}/chat` as never,
          params: { suggestedPrompt: t("onboarding.welcome.firstPrompt") },
        });
      }
    } catch {
      // Fall back to new trip form on error
      router.replace({
        pathname: "/trips/new" as never,
        params: { destination: destination.trim() },
      });
    }
  }, [completeOnboarding, createTrip, destination, router, t]);

  const handleBrowseIdeas = useCallback(async () => {
    // Implicit terms acceptance on secondary CTA press as well.
    await completeOnboarding();
    router.replace("/(tabs)" as never);
  }, [completeOnboarding, router]);

  const isDisabled = !destination.trim() || createTrip.isPending;

  return (
    <AuthShell
      title={t("onboarding.welcome.headline")}
      subtitle={t("onboarding.welcome.valueProp")}
      titleTestID="onboarding-headline"
    >
      <View style={styles.experts} testID="onboarding-experts-section">
        <Eyebrow>{t("onboarding.welcome.meetExperts")}</Eyebrow>
        <Text style={[styles.expertsLine, { color: colors.textSecondary }]}>
          {t("onboarding.welcome.meetExpertsSubtitle")}
        </Text>
        <View style={styles.personas}>
          {SAMPLE_PERSONAS.map((id) => (
            <View key={id} testID={`persona-card-${id}`}>
              <Pill label={t(`onboarding.welcome.personas.${id}`)} />
            </View>
          ))}
        </View>
      </View>

      <Field
        label={t("onboarding.welcome.destinationLabel")}
        placeholder={t("onboarding.welcome.destinationPlaceholder")}
        value={destination}
        onChangeText={setDestination}
        autoFocus
        returnKeyType="go"
        onSubmitEditing={isDisabled ? undefined : handleStartPlanning}
        testID="onboarding-destination-input"
      />

      {/* Above the buttons: pressing either one is the agreement, and the keyboard covers what is below them. */}
      <Text
        style={[styles.terms, { color: colors.textSecondary }]}
        testID="onboarding-terms-notice"
      >
        {t("onboarding.welcome.termsNoticePrefix")}
        <Text
          style={[styles.termsLink, { color: colors.accent }]}
          onPress={openTerms}
          accessibilityRole="link"
          testID="onboarding-terms-link"
        >
          {t("onboarding.welcome.termsLink")}
        </Text>
        {t("onboarding.welcome.termsNoticeSeparator")}
        <Text
          style={[styles.termsLink, { color: colors.accent }]}
          onPress={openPrivacy}
          accessibilityRole="link"
          testID="onboarding-privacy-link"
        >
          {t("onboarding.welcome.privacyLink")}
        </Text>
        {t("onboarding.welcome.termsNoticeSuffix")}
      </Text>

      <Button
        label={t("onboarding.welcome.startPlanning")}
        icon={
          createTrip.isPending
            ? (color) => <ActivityIndicator color={color} size="small" />
            : undefined
        }
        onPress={handleStartPlanning}
        disabled={isDisabled}
        testID="onboarding-start-planning"
      />
      <Button
        variant="outline"
        label={t("onboarding.welcome.browseIdeas")}
        onPress={handleBrowseIdeas}
        testID="onboarding-browse-ideas"
      />
    </AuthShell>
  );
}

const styles = StyleSheet.create({
  experts: { gap: space.sm },
  expertsLine: { fontSize: 14, lineHeight: 20 },
  personas: { flexDirection: "row", flexWrap: "wrap", gap: space.sm },
  terms: { fontSize: 13, lineHeight: 19, textAlign: "center" },
  termsLink: { textDecorationLine: "underline" },
});
