import { useEffect, useRef, useState } from "react";
import { ActivityIndicator, ScrollView, StyleSheet, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { RefreshCw, Trash2 } from "lucide-react-native";
import { AddBookingForm } from "@/components/bookings/AddBookingForm";
import { SettingsSection } from "@/components/settings/SettingsSection";
import {
  BookingList,
  type ListedBooking,
} from "@/components/trips/BookingList";
import { Button } from "@/components/ui/Button";
import { IconButton } from "@/components/ui/IconButton";
import { Notice } from "@/components/ui/Notice";
import { useAuth } from "@/lib/auth";
import { confirmDestructive } from "@/lib/confirm";
import { READING_WIDTH, space } from "@/lib/design";
import { useBookings, useDeleteBooking } from "@/lib/hooks/useBookings";
import { useOfflineTrip } from "@/lib/offline";
import { useTheme } from "@/lib/theme";

export default function BookingsScreen() {
  const { tripId, add } = useLocalSearchParams<{
    tripId: string;
    add?: string;
  }>();
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const {
    bookings: fromServer,
    hasData,
    error,
    refetch,
  } = useBookings(tripId!);
  const remove = useDeleteBooking();
  const [removeFailed, setRemoveFailed] = useState<string | null>(null);
  // A second press while the phone's confirmation is still up would stack another.
  const asking = useRef(false);
  const {
    isOffline,
    saved: savedTrip,
    isLoadingCache,
  } = useOfflineTrip(tripId);
  const { accessToken, isLoading: readingSession } = useAuth();
  const signedOut = !readingSession && !accessToken;

  const saved = isOffline && !signedOut ? (savedTrip?.bookings ?? null) : null;
  const fromSaved = !hasData && saved != null;
  // Signed out, a list read earlier in the session is someone's who has left.
  const bookings = signedOut ? null : hasData ? fromServer : saved;
  const nothingSaved =
    isOffline && !bookings && !isLoadingCache && !readingSession;
  const failed = !bookings && !signedOut && !nothingSaved && error != null;
  const waiting = !bookings && !signedOut && !nothingSaved && !failed;

  // A load that failed while offline is not retried by itself on a phone.
  const wasOffline = useRef(isOffline);
  useEffect(() => {
    if (wasOffline.current && !isOffline && !signedOut) void refetch();
    wasOffline.current = isOffline;
  }, [isOffline, signedOut, refetch]);

  const titleOf = (booking: ListedBooking) =>
    booking.title || booking.provider || t("bookings.untitled");

  const handleRemove = async (booking: ListedBooking) => {
    if (asking.current) return;
    asking.current = true;
    try {
      const title = titleOf(booking);
      const confirmed = await confirmDestructive({
        title: t("bookings.deleteTitle"),
        message: t("bookings.deleteConfirm", { title }),
        confirmLabel: t("common.delete"),
        cancelLabel: t("common.cancel"),
      });
      if (!confirmed) return;
      setRemoveFailed(null);
      remove.mutate(
        { id: booking.id, tripId: tripId! },
        { onError: () => setRemoveFailed(title) },
      );
    } finally {
      asking.current = false;
    }
  };

  return (
    <ScrollView
      style={{ backgroundColor: colors.surfaceSecondary }}
      contentContainerStyle={styles.content}
      keyboardShouldPersistTaps="handled"
    >
      <View style={styles.column}>
        {isOffline ? (
          <Notice
            tone="warning"
            message={t("bookings.offline")}
            testID="bookings-offline-notice"
          />
        ) : null}

        {/* Outside the list's states, so what is typed survives the list loading or failing. */}
        <SettingsSection
          title={t("bookings.addTitle")}
          description={t("bookings.addDescription")}
          testID="bookings-add"
        >
          <AddBookingForm
            tripId={tripId!}
            autoFocus={add === "1"}
            disabled={isOffline || signedOut}
          />
        </SettingsSection>

        <SettingsSection
          title={
            !bookings
              ? t("bookings.listUnknown")
              : bookings.length === 0
                ? t("bookings.emptyTitle")
                : t("bookings.listTitle", { count: bookings.length })
          }
          description={
            fromSaved
              ? t("bookings.savedCopy")
              : bookings?.length === 0 && !isOffline
                ? t("bookings.emptySubtitle")
                : undefined
          }
          testID="bookings-list"
        >
          {waiting ? <ActivityIndicator color={colors.accent} /> : null}
          {signedOut ? (
            <Notice
              tone="warning"
              message={t("bookings.signedOut")}
              testID="bookings-signed-out"
            />
          ) : null}
          {nothingSaved && !signedOut ? (
            <Notice
              tone="warning"
              message={t("bookings.notSaved")}
              testID="bookings-not-saved"
            />
          ) : null}
          {failed ? (
            <Notice
              tone="error"
              message={t("bookings.loadErrorSubtitle")}
              testID="bookings-load-error"
            >
              <Button
                variant="outline"
                label={t("common.retry")}
                icon={(color) => <RefreshCw color={color} size={16} />}
                onPress={() => void refetch()}
                style={styles.start}
                testID="bookings-retry"
              />
            </Notice>
          ) : null}
          {bookings && bookings.length > 0 ? (
            <BookingList
              bookings={bookings}
              onOpen={(booking) =>
                router.push(`/trips/${tripId}/booking/${booking.id}` as never)
              }
              action={(booking) =>
                booking.addedByOther ? null : (
                  <IconButton
                    label={t("bookings.deleteLabel", {
                      title: titleOf(booking),
                    })}
                    icon={() => (
                      <Trash2 color={colors.textSecondary} size={18} />
                    )}
                    onPress={() => void handleRemove(booking)}
                    disabled={isOffline || remove.isPending}
                    testID={`booking-delete-${booking.id}`}
                  />
                )
              }
            />
          ) : null}
          {removeFailed ? (
            <Notice
              tone="error"
              message={t("bookings.deleteError", { title: removeFailed })}
              testID="bookings-delete-error"
            />
          ) : null}
        </SettingsSection>
      </View>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  content: { padding: space.lg, paddingBottom: space.xxxl },
  column: { width: "100%", maxWidth: READING_WIDTH, gap: space.lg },
  start: { alignSelf: "flex-start" },
});
