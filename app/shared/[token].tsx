import type { ReactNode } from "react";
import {
  ActivityIndicator,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { Link, useLocalSearchParams, useRouter } from "expo-router";
import Head from "expo-router/head";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react-native";
import { useTranslation } from "react-i18next";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { DayTimeline, ItineraryItemRow } from "@/components/trips/DayTimeline";
import { tripDatesLabel } from "@/components/trips/tripDatesLabel";
import { BrandMark } from "@/components/ui/BrandMark";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import { getConfig, getPublicUrl } from "@/lib/config";
import { fonts, radius, space } from "@/lib/design";
import { HttpError } from "@/lib/hooks/useCollaborators";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { countryName, fetchSharedTrip } from "@/lib/sharedTrip";
import { useTheme } from "@/lib/theme";
import { tripLengthDays } from "@/lib/tripDates";
import { dayBlocks, tripDays } from "@/lib/tripDays";

const COLUMN_WIDTH = 860;
const PREVIEW_IMAGE = "https://toqui.travel/og-default.png";

const gone = (error: unknown) =>
  error instanceof HttpError && error.status === 404;

/** A trip as anyone holding its link sees it: what it is, when, and the plan day by day. */
export default function SharedTripScreen() {
  const { token } = useLocalSearchParams<{ token: string }>();
  const { t, i18n } = useTranslation();
  const { colors } = useTheme();
  const { accessToken, isLoading: readingSession } = useAuth();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const isWide = useIsWide();

  const query = useQuery({
    queryKey: ["shared-trip", token],
    queryFn: () => fetchSharedTrip(getConfig().apiUrl, token),
    enabled: !!token,
    // A link that opens nothing will not start to on a second try.
    retry: (failures, error) => !gone(error) && failures < 1,
  });

  const goHome = () => router.push("/" as never);
  const openApp = () => {
    if (accessToken) {
      router.push("/trips/new" as never);
      return;
    }
    // The callback of a sign-in through a provider reads this and comes back here.
    // Storage can be closed to the page; the way to the front door must not be.
    try {
      if (Platform.OS === "web")
        sessionStorage.setItem("toqui_post_login_redirect", `/shared/${token}`);
    } catch {}
    goHome();
  };

  const frame = (children: ReactNode) => (
    <ScrollView
      style={styles.scroll}
      contentContainerStyle={[
        styles.page,
        isWide && styles.pageWide,
        {
          paddingTop: insets.top + space.lg,
          paddingBottom: insets.bottom + space.xxxl,
        },
      ]}
    >
      <View style={styles.column}>
        <Link href="/" asChild>
          <Pressable
            accessibilityRole="link"
            accessibilityLabel={t("sharedTrip.home")}
            style={styles.brand}
          >
            <BrandMark
              color={colors.textPrimary}
              backdrop={colors.surfaceSecondary}
            />
          </Pressable>
        </Link>
        {children}
      </View>
    </ScrollView>
  );

  const trip = query.data;
  if (!trip) {
    if (!token || gone(query.error))
      return frame(
        <Message
          testID="shared-gone"
          title={t("sharedTrip.goneTitle")}
          body={t("sharedTrip.goneBody")}
          action={t("sharedTrip.openApp")}
          onAction={goHome}
        />,
      );
    if (query.isError)
      return frame(
        <Message
          testID="shared-error"
          title={t("sharedTrip.errorTitle")}
          body={t("sharedTrip.errorBody")}
          action={t("common.retry")}
          onAction={() => void query.refetch()}
        />,
      );
    return frame(
      <ActivityIndicator
        color={colors.accent}
        accessibilityLabel={t("sharedTrip.loading")}
        style={styles.waiting}
      />,
    );
  }

  const { days, unscheduled } = tripDays(trip, trip.itinerary);
  const hasPlan =
    unscheduled.length > 0 || days.some((day) => day.items.length > 0);
  const length = tripLengthDays(trip);
  const place = countryName(trip.country, i18n.language);
  const pageTitle = t("sharedTrip.pageTitle", { title: trip.title });
  const summary = trip.description || t("sharedTrip.summary");

  return frame(
    <>
      <Head>
        <title>{pageTitle}</title>
        <meta property="og:title" content={pageTitle} />
        <meta property="og:description" content={summary} />
        <meta property="og:image" content={PREVIEW_IMAGE} />
        <meta property="og:url" content={getPublicUrl(`/shared/${token}`)} />
        <meta property="og:type" content="website" />
        <meta property="og:site_name" content="Toqui" />
        <meta name="twitter:card" content="summary_large_image" />
      </Head>

      <View style={styles.head}>
        <Eyebrow>
          {[t("sharedTrip.eyebrow"), place].filter(Boolean).join(" · ")}
        </Eyebrow>
        <Text
          role="heading"
          aria-level={1}
          style={[
            styles.title,
            isWide && styles.titleWide,
            { color: colors.textPrimary },
          ]}
        >
          {trip.title}
        </Text>
        <Text style={[styles.meta, { color: colors.textSecondary }]}>
          {[
            tripDatesLabel(trip, t, i18n.language, { weekday: true }),
            length === null ? null : t("tripsHome.days", { count: length }),
          ]
            .filter(Boolean)
            .join(" · ")}
        </Text>
        {trip.description ? (
          <Text style={[styles.body, { color: colors.textPrimary }]}>
            {trip.description}
          </Text>
        ) : null}
      </View>

      {!hasPlan && (
        <View
          style={[styles.empty, { borderColor: colors.borderStrong }]}
          testID="shared-empty"
        >
          <Text style={[styles.meta, { color: colors.textSecondary }]}>
            {t("sharedTrip.empty")}
          </Text>
        </View>
      )}

      {hasPlan && days.length > 0 && (
        <View style={styles.section}>
          <Eyebrow role="heading" aria-level={2}>
            {t("tripPage.dayByDay")}
          </Eyebrow>
          <DayTimeline blocks={dayBlocks(days)} />
        </View>
      )}

      {unscheduled.length > 0 && (
        <View style={styles.section}>
          <Eyebrow role="heading" aria-level={2}>
            {t("tripPage.unscheduled")}
          </Eyebrow>
          {unscheduled.map((item) => (
            <ItineraryItemRow key={item.id} item={item} showClock={false} />
          ))}
        </View>
      )}

      <View
        style={[
          styles.closing,
          { backgroundColor: colors.surface, borderColor: colors.border },
        ]}
      >
        <View style={styles.closingText}>
          <Text
            role="heading"
            aria-level={2}
            style={[styles.closingTitle, { color: colors.textPrimary }]}
          >
            {t("sharedTrip.closingTitle")}
          </Text>
          <Text style={[styles.meta, { color: colors.textSecondary }]}>
            {t("sharedTrip.closingBody")}
          </Text>
        </View>
        {/* Which of the two it offers depends on a session that is still being read on arrival. */}
        {!readingSession && (
          <Button
            testID="shared-open"
            label={
              accessToken ? t("sharedTrip.planOwn") : t("sharedTrip.openApp")
            }
            icon={(color) => <ArrowRight color={color} size={16} />}
            onPress={openApp}
          />
        )}
      </View>
    </>,
  );
}

function Message({
  title,
  body,
  action,
  onAction,
  testID,
}: {
  title: string;
  body: string;
  action: string;
  onAction: () => void;
  testID: string;
}) {
  const { colors } = useTheme();
  return (
    <View
      testID={testID}
      style={[
        styles.message,
        { backgroundColor: colors.surface, borderColor: colors.border },
      ]}
    >
      <Text
        role="heading"
        aria-level={1}
        style={[styles.closingTitle, { color: colors.textPrimary }]}
      >
        {title}
      </Text>
      <Text style={[styles.meta, { color: colors.textSecondary }]}>{body}</Text>
      <Button label={action} variant="outline" onPress={onAction} />
    </View>
  );
}

const styles = StyleSheet.create({
  scroll: { flex: 1 },
  page: { paddingHorizontal: space.lg, alignItems: "center" },
  pageWide: { paddingHorizontal: space.xl },
  column: { width: "100%", maxWidth: COLUMN_WIDTH, gap: space.xxl },
  brand: { alignSelf: "flex-start" },
  waiting: { paddingVertical: space.xxxl },
  head: { gap: space.md },
  title: {
    fontFamily: fonts.display,
    fontSize: 40,
    lineHeight: 44,
    letterSpacing: -1,
  },
  titleWide: { fontSize: 56, lineHeight: 60, letterSpacing: -1.5 },
  meta: { fontFamily: fonts.body, fontSize: 15, lineHeight: 22 },
  body: { fontFamily: fonts.body, fontSize: 17, lineHeight: 26 },
  section: { gap: space.lg },
  empty: {
    borderWidth: 1.5,
    borderStyle: "dashed",
    borderRadius: radius.row,
    padding: space.lg,
  },
  closing: {
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.xl,
    gap: space.lg,
    flexDirection: "row",
    flexWrap: "wrap",
    alignItems: "center",
    justifyContent: "space-between",
  },
  closingText: { flexGrow: 1, flexShrink: 1, flexBasis: 260, gap: space.xs },
  closingTitle: {
    fontFamily: fonts.display,
    fontSize: 22,
    letterSpacing: -0.3,
  },
  message: {
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.xl,
    gap: space.md,
    alignItems: "flex-start",
  },
});
