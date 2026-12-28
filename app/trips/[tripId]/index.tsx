import {
  ActivityIndicator,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import { Stack, useLocalSearchParams, useRouter } from "expo-router";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { useQueryClient } from "@tanstack/react-query";
import AsyncStorage from "@react-native-async-storage/async-storage";
import {
  AlertCircle,
  CalendarDays,
  CheckCircle,
  ChevronLeft,
  ChevronRight,
  FileText,
  MessageCircle,
  Navigation,
  Play,
  Plus,
  RefreshCw,
  Send,
  Settings,
  Share2,
  Users,
} from "lucide-react-native";
import { ItineraryMap, mapMarkers } from "@/components/map/ItineraryMap";
import { ShareNudgeBanner } from "@/components/share/ShareNudgeBanner";
import { AskCard } from "@/components/trips/AskCard";
import { BookingList } from "@/components/trips/BookingList";
import {
  DayTimeline,
  ItineraryItemRow,
  daysLabel,
} from "@/components/trips/DayTimeline";
import { RouteCard } from "@/components/trips/RouteCard";
import { tripDatesLabel } from "@/components/trips/tripDatesLabel";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { IconButton } from "@/components/ui/IconButton";
import { Pill } from "@/components/ui/Pill";
import { SectionTabs } from "@/components/ui/SectionTabs";
import { Text } from "@/components/ui/Text";
import { WeatherCard } from "@/components/weather/WeatherCard";
import { useAuth } from "@/lib/auth";
import { fonts, radius, space } from "@/lib/design";
import { hasCalendarDays } from "@/lib/export/calendar-export";
import { exportItineraryPDF } from "@/lib/export/pdf-export";
import { useBookings } from "@/lib/hooks/useBookings";
import { useCollaborators } from "@/lib/hooks/useCollaborators";
import { useDestinationGuide } from "@/lib/hooks/useDestinationGuide";
import { useIsWide } from "@/lib/hooks/useIsWide";
import { useItinerary } from "@/lib/hooks/useItinerary";
import { useShareTrip, useTripSharing } from "@/lib/hooks/useTripSharing";
import { useCalendarExport } from "@/lib/hooks/useCalendarExport";
import { useTrip, useUpdateTrip } from "@/lib/hooks/useTrips";
import { useWeather } from "@/lib/hooks/useWeather";
import { useOfflineSync, useOfflineTrip } from "@/lib/offline";
import { hasTime } from "@/lib/itineraryTime";
import { useTheme } from "@/lib/theme";
import { localToday, tripLengthDays, tripPhase } from "@/lib/tripDates";
import { dayBlocks, tripDays } from "@/lib/tripDays";
import type { TripDay } from "@/lib/tripDays";
import { routeTimeline } from "@/lib/tripRoute";
import { tripStats } from "@/lib/tripStats";
import { TripStatus, type ItineraryItem } from "@gen/toqui/v1/trip_pb";

const SUGGESTION_CHIPS = [
  { key: "buildItinerary", labelKey: "tripDetail.emptyState.buildItinerary" },
  { key: "findFlights", labelKey: "tripDetail.emptyState.findFlights" },
  { key: "whereToStay", labelKey: "tripDetail.emptyState.whereToStay" },
] as const;

type Section = "itinerary" | "bookings" | "map";

// Below this the side rail, a readable plan and the side cards do not fit abreast.
const TWO_COLUMN_BREAKPOINT = 1200;
const ASIDE_BOOKINGS = 4;
const MAP_HEIGHT = 420;
const ASIDE_MAP_HEIGHT = 200;

export default function TripDetailScreen() {
  const { t, i18n } = useTranslation();
  const { tripId } = useLocalSearchParams<{ tripId: string }>();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const isWide = useIsWide();
  const twoColumn = useIsWide(TWO_COLUMN_BREAKPOINT);
  const [section, setSection] = useState<Section>("itinerary");
  const { colors } = useTheme();
  const { user } = useAuth();
  const queryClient = useQueryClient();

  const {
    trip: networkTrip,
    isLoading: isNetworkLoading,
    error: tripError,
  } = useTrip(tripId!);
  const { itinerary: networkItinerary, isLoading: isNetworkItineraryLoading } =
    useItinerary(tripId!);
  const bookingsQuery = useBookings(tripId!);
  const membersQuery = useCollaborators(tripId!);

  const { isOffline, saved } = useOfflineTrip(tripId);
  useOfflineSync(tripId);
  const offlineCopy = isOffline ? saved : null;
  const trip = networkTrip ?? offlineCopy?.trip;
  const isLoading = isNetworkLoading && !offlineCopy;
  const itinerary = networkItinerary ?? offlineCopy?.itinerary;
  const listedBookings = bookingsQuery.hasData
    ? bookingsQuery.bookings
    : offlineCopy?.bookings;
  const isItineraryLoading = isNetworkItineraryLoading && !offlineCopy;

  const updateTrip = useUpdateTrip();
  const { guide } = useDestinationGuide(trip?.destinationCountry || undefined);
  // Only the owner can share a trip, so nobody else is offered it.
  const isOwner = !!user && !!trip && trip.userId === user.id;
  const { share, isSharing } = useShareTrip(tripId!, trip?.title ?? "");
  const sharing = useTripSharing(tripId!, isOwner);
  const calendar = useCalendarExport(trip);
  const [shareNudgeDismissed, setShareNudgeDismissed] = useState(false);

  const firstLocation =
    itinerary?.days?.flatMap((d) => d.items).find((item) => item.location)
      ?.location ?? null;
  const { weather, isClimate } = useWeather(
    firstLocation?.latitude ?? null,
    firstLocation?.longitude ?? null,
    trip?.startDate || null,
    trip?.endDate || null,
  );

  const shareNudgeKey = `toqui_share_nudge_dismissed_${tripId}`;
  useEffect(() => {
    void AsyncStorage.getItem(shareNudgeKey).then((val) => {
      if (val === "true") setShareNudgeDismissed(true);
    });
  }, [shareNudgeKey]);
  const dismissShareNudge = () => {
    setShareNudgeDismissed(true);
    void AsyncStorage.setItem(shareNudgeKey, "true");
  };

  const pageStyle = { backgroundColor: colors.surfaceSecondary };

  if (isLoading) {
    return (
      <View style={[styles.center, pageStyle]}>
        <Stack.Screen options={{ headerShown: true, title: "" }} />
        <ActivityIndicator size="large" color={colors.accent} />
      </View>
    );
  }

  // Offline the read fails by itself; the saved copy is still worth showing.
  if (!trip || (tripError && !offlineCopy)) {
    return (
      <View style={[styles.center, pageStyle]}>
        <Stack.Screen options={{ headerShown: true, title: "" }} />
        <View style={[styles.errorCard, { backgroundColor: colors.errorBg }]}>
          <AlertCircle color={colors.error} size={40} />
          <Text style={[styles.errorTitle, { color: colors.textPrimary }]}>
            {t("tripDetail.loadError")}
          </Text>
          <Text style={[styles.errorSubtitle, { color: colors.textSecondary }]}>
            {t("tripDetail.loadErrorSubtitle")}
          </Text>
          <Button
            label={t("common.retry")}
            icon={(color) => <RefreshCw color={color} size={16} />}
            onPress={() =>
              void queryClient.invalidateQueries({ queryKey: ["trip", tripId] })
            }
          />
        </View>
      </View>
    );
  }

  const openBooking = ({ id }: { id: string }) =>
    router.push(`/trips/${tripId}/booking/${id}` as never);
  // A member may see another copy of the reservation than the one on the plan.
  const openItem = ({ bookingId: id }: ItineraryItem) =>
    listedBookings?.some((booking) => booking.id === id)
      ? () => openBooking({ id })
      : undefined;
  const openChat = (suggestedPrompt?: string) =>
    router.push(
      suggestedPrompt
        ? {
            pathname: `/trips/${tripId}/chat` as never,
            params: { suggestedPrompt },
          }
        : (`/trips/${tripId}/chat` as never),
    );
  // Day numbers, not dates: the prompt travels in the chat screen's URL.
  const ideasPrompt = (days: TripDay[]) => {
    const first = days[0].dayNumber;
    const last = days[days.length - 1].dayNumber;
    return first === last
      ? t("tripPage.ideasPromptDay", { day: first })
      : t("tripPage.ideasPromptDays", { first, last });
  };

  const phase = tripPhase(trip, localToday());
  const countdown =
    phase.kind === "ahead"
      ? t("tripPage.daysToGo", { count: phase.days })
      : phase.kind === "underway"
        ? t("tripPage.dayOf", { day: phase.day, total: phase.total })
        : null;

  const { days, unscheduled } = tripDays(trip, itinerary);
  const hasPlan =
    unscheduled.length > 0 || days.some((day) => day.items.length > 0);
  // The calendar is the server's file, so there is none to offer from a saved copy.
  const offersCalendar =
    !!itinerary && hasPlan && !isOffline && hasCalendarDays(trip, itinerary);
  // An undated trip whose plan has nothing on a day yet has no days to list.
  const onlyUnscheduled = hasPlan && days.length === 0;
  const totalDays = tripLengthDays(trip);
  const stats = tripStats({
    bookings: bookingsQuery.bookings,
    totalDays,
    plannedDays: 0,
    otherMembers:
      membersQuery.isLoading || membersQuery.isError
        ? null
        : membersQuery.collaborators.filter(
            (c) => c.role !== "owner" && c.acceptedAt,
          ).length,
  });
  // The head count leans on bookings and members; until both are read it would be a guess.
  const travellers =
    bookingsQuery.hasData && !membersQuery.isLoading ? stats.travellers : null;
  const meta = [
    tripDatesLabel(trip, t, i18n.language, { weekday: true }),
    totalDays === null ? null : t("tripsHome.days", { count: totalDays }),
    travellers === null
      ? null
      : `${travellers} ${t("tripsHome.travellers", { count: travellers })}`,
  ]
    .filter(Boolean)
    .join(" · ");

  const blocks = dayBlocks(days);
  // Until the plan is read every day looks open, which would be a guess.
  const openBlocks =
    itinerary === undefined
      ? []
      : blocks.flatMap((block) => (block.kind === "open" ? [block.days] : []));
  const openDayCount = openBlocks.reduce((sum, run) => sum + run.length, 0);
  const askPrompts = [
    ...openBlocks.slice(0, 2).map((run) => ({
      label: t("tripPage.ask.ideasFor", {
        dates: daysLabel(run, t, i18n.language),
      }),
      prompt: ideasPrompt(run),
    })),
    { label: t("tripPage.ask.missing"), prompt: t("tripPage.ask.missing") },
  ];
  const placesOnMap = itinerary ? mapMarkers(itinerary).length : 0;
  const sections = [
    { key: "itinerary" as const, label: t("tripPage.tabs.itinerary") },
    {
      key: "bookings" as const,
      label: t("tripPage.tabs.bookings"),
      count: bookingsQuery.hasData ? bookingsQuery.bookings.length : undefined,
    },
    { key: "map" as const, label: t("tripPage.tabs.map") },
  ];

  // What stands in for the plan while it is unread; null once it has been read.
  const planPending = isItineraryLoading ? (
    <ActivityIndicator color={colors.accent} style={styles.pending} />
  ) : itinerary === undefined ? (
    <View style={[styles.notice, { borderColor: colors.border }]}>
      <Text style={[styles.meta, { color: colors.textSecondary }]}>
        {t("tripPage.planUnavailable")}
      </Text>
      <Button
        label={t("common.retry")}
        variant="outline"
        onPress={() =>
          void queryClient.invalidateQueries({
            queryKey: ["itinerary", tripId],
          })
        }
      />
    </View>
  ) : null;

  const stops = routeTimeline(bookingsQuery.bookings);
  const goBack = () =>
    router.canGoBack() ? router.back() : router.replace("/");

  return (
    <ScrollView
      style={pageStyle}
      contentContainerStyle={[
        styles.content,
        isWide && styles.contentWide,
        {
          paddingTop: insets.top + space.sm,
          paddingBottom: insets.bottom + space.xxxl,
        },
      ]}
    >
      <Stack.Screen options={{ headerShown: false, title: trip.title }} />

      <View style={styles.topBar}>
        {isWide ? (
          <View style={styles.crumbs}>
            <Pressable
              onPress={() => router.replace("/")}
              accessibilityRole="link"
              style={styles.crumbLink}
            >
              <Text style={[styles.crumb, { color: colors.textSecondary }]}>
                {t("nav.trips")}
              </Text>
            </Pressable>
            <ChevronRight color={colors.textTertiary} size={14} />
            <Text
              style={[styles.crumb, { color: colors.textPrimary }]}
              numberOfLines={1}
            >
              {trip.title}
            </Text>
          </View>
        ) : (
          <IconButton
            label={t("tripPage.back")}
            icon={(color) => <ChevronLeft color={color} size={24} />}
            onPress={goBack}
            testID="trip-back"
          />
        )}
        {countdown && <Pill label={countdown} tone="accent" />}
      </View>

      <View style={styles.heading}>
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
          {meta}
        </Text>
        {trip.description ? (
          <Text style={[styles.description, { color: colors.textSecondary }]}>
            {trip.description}
          </Text>
        ) : null}
      </View>

      <View style={styles.actions}>
        <Button
          label={t("tripPage.planInChat")}
          icon={(color) => <MessageCircle color={color} size={18} />}
          onPress={() => openChat()}
          testID="trip-chat"
        />
        <Button
          label={t("tripPage.addBooking")}
          variant="outline"
          icon={(color) => <Plus color={color} size={18} />}
          onPress={() =>
            router.push({
              pathname: `/trips/${tripId}/bookings` as never,
              params: { add: "1" },
            })
          }
          testID="trip-add-booking"
        />
        {/* A viewer is not shown the list of people. */}
        {membersQuery.isForbidden ? null : (
          <IconButton
            label={t("collaborators.membersButton")}
            outlined
            icon={(color) => <Users color={color} size={18} />}
            onPress={() => router.push(`/trips/${tripId}/members` as never)}
            testID="trip-members"
          />
        )}
        {isOwner ? (
          <IconButton
            label={t("share.button")}
            outlined
            disabled={isSharing}
            icon={(color) =>
              isSharing ? (
                <ActivityIndicator size="small" color={color} />
              ) : (
                <Share2 color={color} size={18} />
              )
            }
            onPress={() => void share()}
            testID="trip-share"
          />
        ) : null}
        <IconButton
          label={t("tripDetail.settings")}
          outlined
          icon={(color) => <Settings color={color} size={18} />}
          onPress={() => router.push(`/trips/${tripId}/settings` as never)}
          testID="trip-settings"
        />
      </View>

      {/* The nudge is for a trip not yet shared; until that is read it would be a guess. */}
      {isOwner &&
        hasPlan &&
        sharing.data?.link === null &&
        !shareNudgeDismissed && (
          <ShareNudgeBanner
            onShare={() => void share()}
            onDismiss={dismissShareNudge}
          />
        )}

      {stops.length >= 2 && (
        <View style={styles.section}>
          <Eyebrow role="heading" aria-level={2}>
            {t("tripPage.route")}
          </Eyebrow>
          <RouteCard stops={stops} />
        </View>
      )}

      <SectionTabs
        label={t("tripPage.sections")}
        tabs={sections}
        active={section}
        onChange={setSection}
      />
      <View style={twoColumn ? styles.columns : styles.stack}>
        <View
          role="tabpanel"
          // Web only: on Android a labelled container can be read in place of what is in it.
          aria-label={
            Platform.OS === "web"
              ? sections.find((tab) => tab.key === section)?.label
              : undefined
          }
          style={[styles.stack, twoColumn && styles.main]}
        >
          {section === "itinerary" && (
            <>
              {!onlyUnscheduled && (
                <View style={styles.section}>
                  <Eyebrow role="heading" aria-level={2}>
                    {t("tripPage.dayByDay")}
                  </Eyebrow>
                  {planPending ??
                    (hasPlan ? (
                      <DayTimeline
                        openItem={openItem}
                        blocks={blocks}
                        onAskIdeas={(run) => openChat(ideasPrompt(run))}
                      />
                    ) : (
                      <View
                        style={[
                          styles.empty,
                          { borderColor: colors.borderStrong },
                        ]}
                        testID="empty-trip-cta"
                      >
                        <Text
                          style={[
                            styles.emptyTitle,
                            { color: colors.textPrimary },
                          ]}
                        >
                          {t("tripDetail.emptyState.headline")}
                        </Text>
                        <Text
                          style={[styles.meta, { color: colors.textSecondary }]}
                        >
                          {t("tripDetail.emptyState.subtitle")}
                        </Text>
                        <Button
                          label={t("tripDetail.emptyState.startPlanning")}
                          icon={(color) => <Send color={color} size={16} />}
                          onPress={() => openChat()}
                          testID="empty-trip-start-planning"
                        />
                        <View style={styles.chips}>
                          {SUGGESTION_CHIPS.map((chip) => (
                            <Pressable
                              key={chip.key}
                              style={[
                                styles.chip,
                                {
                                  backgroundColor: colors.surface,
                                  borderColor: colors.border,
                                },
                              ]}
                              onPress={() => openChat(t(chip.labelKey))}
                              accessibilityRole="button"
                              testID={`suggestion-chip-${chip.key}`}
                            >
                              <Text
                                style={[
                                  styles.chipText,
                                  { color: colors.textPrimary },
                                ]}
                              >
                                {t(chip.labelKey)}
                              </Text>
                            </Pressable>
                          ))}
                        </View>
                      </View>
                    ))}
                </View>
              )}

              {unscheduled.length > 0 && (
                <View style={styles.section}>
                  <Eyebrow role="heading" aria-level={2}>
                    {t("tripPage.unscheduled")}
                  </Eyebrow>
                  {unscheduled.map((item) => (
                    <ItineraryItemRow
                      key={item.id}
                      item={item}
                      onOpen={openItem(item)}
                      showClock={unscheduled.some(hasTime)}
                    />
                  ))}
                </View>
              )}
            </>
          )}
          {section === "bookings" && (
            <View style={styles.section}>
              {listedBookings ? (
                listedBookings.length > 0 ? (
                  <BookingList
                    bookings={listedBookings}
                    onOpen={openBooking}
                  />
                ) : (
                  <View style={[styles.notice, { borderColor: colors.border }]}>
                    <Text
                      style={[styles.meta, { color: colors.textSecondary }]}
                    >
                      {t("tripsHome.nothingBooked")}
                    </Text>
                  </View>
                )
              ) : bookingsQuery.isLoading ? (
                <ActivityIndicator
                  color={colors.accent}
                  style={styles.pending}
                />
              ) : (
                <View style={[styles.notice, { borderColor: colors.border }]}>
                  <Text style={[styles.meta, { color: colors.textSecondary }]}>
                    {t("tripPage.bookingsUnavailable")}
                  </Text>
                  <Button
                    label={t("common.retry")}
                    variant="outline"
                    onPress={() =>
                      void queryClient.invalidateQueries({
                        queryKey: ["bookings", tripId],
                      })
                    }
                  />
                </View>
              )}
              <Button
                label={t("tripPage.manageBookings")}
                variant="outline"
                style={styles.selfStart}
                onPress={() =>
                  router.push(`/trips/${tripId}/bookings` as never)
                }
                testID="manage-bookings"
              />
            </View>
          )}
          {section === "map" &&
            (planPending ??
              (itinerary && placesOnMap > 0 ? (
                <ItineraryMap itinerary={itinerary} height={MAP_HEIGHT} />
              ) : (
                <View style={[styles.notice, { borderColor: colors.border }]}>
                  <Text style={[styles.meta, { color: colors.textSecondary }]}>
                    {t("tripPage.mapEmpty")}
                  </Text>
                </View>
              )))}
        </View>
        <View style={[styles.stack, twoColumn && styles.aside]}>
          {twoColumn && (
            <AskCard
              note={
                openDayCount > 0
                  ? t("tripPage.ask.openDays", { count: openDayCount })
                  : t("tripPage.ask.knows")
              }
              prompts={askPrompts}
              onAsk={openChat}
            />
          )}
          {twoColumn && section !== "map" && itinerary && placesOnMap > 0 && (
            <View
              style={[
                styles.card,
                styles.sideCard,
                { backgroundColor: colors.surface, borderColor: colors.border },
              ]}
              testID="map-card"
            >
              <Eyebrow role="heading" aria-level={2}>
                {t("tripPage.tabs.map")}
              </Eyebrow>
              <ItineraryMap itinerary={itinerary} height={ASIDE_MAP_HEIGHT} />
              <Text style={[styles.meta, { color: colors.textSecondary }]}>
                {t("tripPage.placesOnMap", { count: placesOnMap })}
              </Text>
              <Button
                label={t("tripPage.openMap")}
                variant="outline"
                onPress={() => setSection("map")}
              />
            </View>
          )}
          {twoColumn &&
            section !== "bookings" &&
            bookingsQuery.bookings.length > 0 && (
              <View
                style={[
                  styles.card,
                  styles.sideCard,
                  {
                    backgroundColor: colors.surface,
                    borderColor: colors.border,
                  },
                ]}
                testID="bookings-card"
              >
                <Eyebrow role="heading" aria-level={2}>
                  {t("tripDetail.bookings")}
                </Eyebrow>
                <BookingList
                  bookings={bookingsQuery.bookings}
                  limit={ASIDE_BOOKINGS}
                  onOpen={openBooking}
                />
                {bookingsQuery.bookings.length > ASIDE_BOOKINGS && (
                  <Button
                    label={t("tripPage.seeAllBookings", {
                      count: bookingsQuery.bookings.length,
                    })}
                    variant="outline"
                    onPress={() => setSection("bookings")}
                  />
                )}
              </View>
            )}

          {weather && weather.length > 0 && (
            <WeatherCard weather={weather} isClimate={isClimate} />
          )}

          {guide && (
            <View
              style={[
                styles.card,
                { backgroundColor: colors.surface, borderColor: colors.border },
              ]}
            >
              <Text style={[styles.cardTitle, { color: colors.textPrimary }]}>
                {t("tripDetail.travelGuide", {
                  destination: guide.destination,
                })}
              </Text>
              <Text
                style={[styles.meta, { color: colors.textSecondary }]}
                numberOfLines={3}
              >
                {guide.excerpt}
              </Text>
              {guide.persona_name ? (
                <Text style={[styles.cardNote, { color: colors.textPrimary }]}>
                  {t("tripDetail.guideAuthor", {
                    name: guide.persona_name,
                    specialty: guide.persona_specialty,
                  })}
                </Text>
              ) : null}
            </View>
          )}

          <Pressable
            style={[
              styles.card,
              styles.companion,
              { backgroundColor: colors.surface, borderColor: colors.border },
            ]}
            onPress={() =>
              router.push({
                pathname: "/(tabs)/companion",
                params: { tripId },
              } as never)
            }
            accessibilityRole="button"
            accessibilityLabel={t("tripDetail.companion.title")}
            testID="companion-entry-card"
          >
            <Navigation color={colors.teal} size={22} />
            <View style={styles.companionText}>
              <Text style={[styles.cardTitle, { color: colors.textPrimary }]}>
                {t("tripDetail.companion.title")}
              </Text>
              <Text style={[styles.meta, { color: colors.textSecondary }]}>
                {t("tripDetail.companion.subtitle")}
              </Text>
            </View>
            <ChevronRight color={colors.textTertiary} size={18} />
          </Pressable>
        </View>
      </View>

      <View style={styles.actions}>
        {itinerary && hasPlan && (
          <>
            <Button
              label={t("tripDetail.exportPdf")}
              variant="outline"
              icon={(color) => <FileText color={color} size={16} />}
              onPress={() => void exportItineraryPDF(trip, itinerary)}
            />
            {offersCalendar ? (
              <Button
                label={t("tripDetail.exportCalendar")}
                variant="outline"
                icon={(color) => <CalendarDays color={color} size={16} />}
                disabled={calendar.isPending}
                onPress={calendar.start}
              />
            ) : null}
          </>
        )}
        {trip.status === TripStatus.PLANNING && (
          <Button
            label={t("tripDetail.startTrip")}
            variant="inverse"
            icon={(color) => <Play color={color} size={16} />}
            disabled={updateTrip.isPending}
            onPress={() =>
              updateTrip.mutate({ id: tripId!, status: TripStatus.ACTIVE })
            }
          />
        )}
        {trip.status === TripStatus.ACTIVE && (
          <Button
            label={t("tripDetail.completeTrip")}
            variant="inverse"
            icon={(color) => <CheckCircle color={color} size={16} />}
            disabled={updateTrip.isPending}
            onPress={() =>
              updateTrip.mutate({ id: tripId!, status: TripStatus.COMPLETED })
            }
          />
        )}
      </View>
      {offersCalendar && calendar.problem ? (
        <Text
          accessibilityRole="alert"
          style={[
            styles.meta,
            {
              color:
                calendar.problem === "failed"
                  ? colors.error
                  : colors.textSecondary,
            },
          ]}
        >
          {t(
            calendar.problem === "failed"
              ? "tripDetail.calendarFailed"
              : "tripDetail.calendarEmpty",
          )}
        </Text>
      ) : null}
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  center: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    padding: space.xl,
  },
  content: { padding: space.lg, gap: space.xl },
  contentWide: { paddingHorizontal: space.xxl },
  topBar: {
    minHeight: 44,
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: space.md,
  },
  crumbs: {
    flex: 1,
    minWidth: 0,
    flexDirection: "row",
    alignItems: "center",
    gap: space.sm,
  },
  crumbLink: { minHeight: 44, justifyContent: "center" },
  crumb: { fontFamily: fonts.bodyMedium, fontSize: 14, flexShrink: 1 },
  heading: { gap: space.sm },
  title: {
    fontFamily: fonts.display,
    fontSize: 40,
    lineHeight: 44,
    letterSpacing: -1,
  },
  titleWide: { fontSize: 56, lineHeight: 60, letterSpacing: -1.5 },
  meta: { fontFamily: fonts.body, fontSize: 14, lineHeight: 20 },
  description: {
    fontFamily: fonts.body,
    fontSize: 15,
    lineHeight: 22,
    maxWidth: 640,
  },
  actions: {
    flexDirection: "row",
    flexWrap: "wrap",
    alignItems: "center",
    gap: space.sm,
  },
  section: { gap: space.md },
  stack: { gap: space.xl },
  columns: { flexDirection: "row", alignItems: "flex-start", gap: space.xxl },
  main: { flex: 1, minWidth: 0 },
  aside: { width: 340 },
  selfStart: { alignSelf: "flex-start" },
  sideCard: { gap: space.md },
  pending: { paddingVertical: space.xl },
  notice: {
    borderWidth: 1,
    borderRadius: radius.row,
    padding: space.lg,
    gap: space.md,
    alignItems: "flex-start",
  },
  empty: {
    borderWidth: 1.5,
    borderStyle: "dashed",
    borderRadius: radius.card,
    padding: space.xl,
    gap: space.md,
    alignItems: "flex-start",
  },
  emptyTitle: { fontFamily: fonts.display, fontSize: 24, letterSpacing: -0.3 },
  chips: { flexDirection: "row", flexWrap: "wrap", gap: space.sm },
  chip: {
    minHeight: 44,
    justifyContent: "center",
    borderWidth: 1,
    borderRadius: radius.pill,
    paddingHorizontal: space.lg,
  },
  chipText: { fontFamily: fonts.bodyMedium, fontSize: 14 },
  card: {
    borderWidth: 1,
    borderRadius: radius.card,
    padding: space.lg,
    gap: space.sm,
  },
  cardTitle: { fontFamily: fonts.bodySemibold, fontSize: 16 },
  cardNote: { fontFamily: fonts.bodyMedium, fontSize: 13 },
  companion: { flexDirection: "row", alignItems: "center", gap: 14 },
  companionText: { flex: 1, minWidth: 0, gap: 2 },
  errorCard: {
    borderRadius: radius.card,
    padding: space.xl,
    alignItems: "center",
    gap: space.md,
    maxWidth: 340,
    width: "100%",
  },
  errorTitle: {
    fontFamily: fonts.bodySemibold,
    fontSize: 18,
    textAlign: "center",
  },
  errorSubtitle: { fontFamily: fonts.body, fontSize: 14, textAlign: "center" },
});
