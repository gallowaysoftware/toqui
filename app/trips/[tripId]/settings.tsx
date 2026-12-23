import { useRef, useState } from "react";
import { ActivityIndicator, ScrollView, StyleSheet, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import { useQueryClient } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react-native";
import { DatePicker } from "@/components/DatePicker";
import { TripSharingSection } from "@/components/trips/TripSharingSection";
import {
  SettingsLink,
  SettingsSection,
} from "@/components/settings/SettingsSection";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { Notice } from "@/components/ui/Notice";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import { confirmDestructive } from "@/lib/confirm";
import { fonts, READING_WIDTH, space } from "@/lib/design";
import { useCollaborators } from "@/lib/hooks/useCollaborators";
import { useDeleteTrip, useTrip, useUpdateTrip } from "@/lib/hooks/useTrips";
import { useTheme } from "@/lib/theme";
import type { Trip } from "@gen/toqui/v1/trip_pb";

export default function TripSettingsScreen() {
  const { tripId } = useLocalSearchParams<{ tripId: string }>();
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const { user } = useAuth();
  const queryClient = useQueryClient();
  const { trip, isLoading } = useTrip(tripId!);
  const people = useCollaborators(tripId!);

  if (isLoading) {
    return (
      <View style={styles.center}>
        <ActivityIndicator size="large" color={colors.accent} />
      </View>
    );
  }

  // A failed background refetch still has the trip; swapping the form out would lose what is typed.
  if (!trip) {
    return (
      <View style={styles.center}>
        <Text
          accessibilityRole="header"
          aria-level={2}
          style={[styles.missingTitle, { color: colors.textPrimary }]}
        >
          {t("tripSettings.loadError")}
        </Text>
        <Text style={[styles.note, { color: colors.textSecondary }]}>
          {t("tripSettings.loadErrorSubtitle")}
        </Text>
        <Button
          label={t("common.retry")}
          icon={(color) => <RefreshCw color={color} size={16} />}
          onPress={() =>
            void queryClient.invalidateQueries({ queryKey: ["trip", tripId] })
          }
          testID="trip-settings-retry"
        />
      </View>
    );
  }

  const isOwner = user != null && trip.userId === user.id;
  // Nothing is said until the list is read: a viewer is never shown it, and "nobody else" would be a guess.
  const joined =
    people.isLoading || people.isError
      ? undefined
      : people.collaborators.filter((c) => c.acceptedAt).length + 1;

  return (
    <ScrollView
      style={{ backgroundColor: colors.surfaceSecondary }}
      contentContainerStyle={styles.content}
    >
      <View style={styles.column}>
        {/* Keyed so the form starts over for another trip but keeps what is typed when this one refetches. */}
        <TripDetails key={trip.id} trip={trip} canEdit={isOwner} />

        {/* A viewer is not shown the list, so the link would lead to a page saying so. */}
        {people.isForbidden ? null : (
          <SettingsSection
            title={t("tripSettings.people")}
            description={
              joined === undefined
                ? undefined
                : t("tripSettings.peopleCount", { count: joined })
            }
          >
            <View>
              <SettingsLink
                label={
                  isOwner
                    ? t("tripSettings.managePeople")
                    : t("tripSettings.seePeople")
                }
                onPress={() =>
                  router.push(`/trips/${trip.id}/members` as never)
                }
                testID="trip-settings-people"
              />
            </View>
          </SettingsSection>
        )}

        {/* The server tells only the owner whether a trip is shared, and lets nobody else change it. */}
        {isOwner ? <TripSharingSection tripId={trip.id} /> : null}

        {isOwner ? <DeleteTrip tripId={trip.id} /> : null}
      </View>
    </ScrollView>
  );
}

function TripDetails({ trip, canEdit }: { trip: Trip; canEdit: boolean }) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const update = useUpdateTrip();
  const [title, setTitle] = useState(trip.title);
  const [description, setDescription] = useState(trip.description);
  // A date the person has not edited is the trip's own, which its bookings
  // can move while this form is open. Dates are sent only once one is edited:
  // a date a save changes is the person's, and bookings stop setting it.
  const [startEdit, setStartEdit] = useState<string | null>(null);
  const [endEdit, setEndEdit] = useState<string | null>(null);
  const startDate = startEdit ?? trip.startDate;
  const endDate = endEdit ?? trip.endDate;
  const [outcome, setOutcome] = useState<"saved" | "failed" | null>(null);
  // "Changes saved" beside an edit made while the save was out would be untrue of that edit.
  const editedSinceSave = useRef(false);

  // An emptied date is not sent, so the server keeps the one it has. ISO dates compare as text.
  const start = startDate || trip.startDate;
  const end = endDate || trip.endDate;
  const datesReversed = !!start && !!end && end < start;
  const canSave = !!title.trim() && !datesReversed && !update.isPending;

  const edit =
    <T,>(set: (value: T) => void) =>
    (value: T) => {
      editedSinceSave.current = true;
      setOutcome(null);
      set(value);
    };

  // The native picker reports a cancel as a choice of the date it showed.
  const editDate =
    (set: (value: string | null) => void, tripDate: string) =>
    (value: string) =>
      edit(set)(value === tripDate ? null : value);

  const save = () => {
    if (!canSave) return;
    setOutcome(null);
    editedSinceSave.current = false;
    const sent = { title, description, startEdit, endEdit };
    // Both or neither, so the server measures the pair this form measured.
    const datesEdited = startEdit !== null || endEdit !== null;
    // The server keeps the old value where it is sent an empty one, so a field
    // shows what the server holds now, unless it was edited while the save was out.
    const settle =
      <T,>(was: T, now: T) =>
      (current: T) =>
        current === was ? now : current;
    update.mutate(
      {
        id: trip.id,
        title: title.trim(),
        description: description.trim(),
        startDate: datesEdited ? startDate : "",
        endDate: datesEdited ? endDate : "",
      },
      {
        onSuccess: (saved) => {
          if (saved) {
            setTitle(settle(sent.title, saved.title));
            setDescription(settle(sent.description, saved.description));
            setStartEdit(settle(sent.startEdit, null));
            setEndEdit(settle(sent.endEdit, null));
          }
          if (!editedSinceSave.current) setOutcome("saved");
        },
        onError: () => setOutcome("failed"),
      },
    );
  };

  return (
    <SettingsSection
      title={t("tripSettings.details")}
      description={canEdit ? undefined : t("tripSettings.ownerOnly")}
    >
      <Field
        label={t("tripSettings.editTitle")}
        value={title}
        onChangeText={edit(setTitle)}
        editable={canEdit}
        maxLength={512}
        testID="trip-settings-title"
      />
      <Field
        label={t("tripSettings.editDescription")}
        value={description}
        onChangeText={edit(setDescription)}
        editable={canEdit}
        multiline
        maxLength={5000}
        style={styles.description}
        testID="trip-settings-description"
      />
      {canEdit ? (
        <View style={styles.dates}>
          <View style={styles.date}>
            <DatePicker
              label={t("tripSettings.editStartDate")}
              value={startDate}
              onChange={editDate(setStartEdit, trip.startDate)}
              placeholder="YYYY-MM-DD"
            />
          </View>
          <View style={styles.date}>
            <DatePicker
              label={t("tripSettings.editEndDate")}
              value={endDate}
              onChange={editDate(setEndEdit, trip.endDate)}
              placeholder="YYYY-MM-DD"
            />
          </View>
        </View>
      ) : (
        <Text style={[styles.readOnlyDates, { color: colors.textSecondary }]}>
          {startDate || endDate
            ? `${startDate || "…"} → ${endDate || "…"}`
            : t("tripSettings.noDates")}
        </Text>
      )}
      {datesReversed ? (
        <Notice
          tone="error"
          message={t("tripSettings.datesReversed")}
          testID="trip-settings-dates-error"
        />
      ) : null}
      {outcome === "saved" ? (
        <Notice
          tone="success"
          message={t("tripSettings.saved")}
          testID="trip-settings-saved"
        />
      ) : null}
      {outcome === "failed" ? (
        <Notice
          tone="error"
          message={t("tripSettings.saveError")}
          testID="trip-settings-save-error"
        />
      ) : null}
      {canEdit ? (
        <Button
          label={
            update.isPending ? t("tripSettings.saving") : t("tripSettings.save")
          }
          onPress={save}
          disabled={!canSave}
          style={styles.start}
          testID="trip-settings-save"
        />
      ) : null}
    </SettingsSection>
  );
}

function DeleteTrip({ tripId }: { tripId: string }) {
  const { t } = useTranslation();
  const router = useRouter();
  const remove = useDeleteTrip();
  // A second press while the phone's confirmation is still up would stack another.
  const asking = useRef(false);

  const handleDelete = async () => {
    if (asking.current) return;
    asking.current = true;
    try {
      const confirmed = await confirmDestructive({
        title: t("tripSettings.deleteTrip"),
        message: t("tripSettings.deleteWarning"),
        confirmLabel: t("tripSettings.deleteConfirm"),
        cancelLabel: t("common.cancel"),
      });
      if (!confirmed) return;
      try {
        // Awaited, not a per-call callback: those are dropped if this section has
        // left the screen by then, and deleting takes the trip out of the cache.
        await remove.mutateAsync(tripId);
      } catch {
        return;
      }
      router.replace("/(tabs)" as never);
    } finally {
      asking.current = false;
    }
  };

  return (
    <SettingsSection
      danger
      title={t("tripSettings.deleteTrip")}
      description={t("tripSettings.deleteDescription")}
    >
      {remove.isError ? (
        <Notice
          tone="error"
          message={t("tripSettings.deleteError")}
          testID="trip-settings-delete-error"
        />
      ) : null}
      <Button
        variant="danger"
        label={
          remove.isPending
            ? t("tripSettings.deleting")
            : t("tripSettings.deleteTrip")
        }
        onPress={() => void handleDelete()}
        disabled={remove.isPending}
        style={styles.start}
        testID="trip-settings-delete"
      />
    </SettingsSection>
  );
}

const styles = StyleSheet.create({
  center: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    padding: space.xl,
    gap: space.md,
  },
  missingTitle: { fontFamily: fonts.displaySemibold, fontSize: 18 },
  content: { padding: space.lg, paddingBottom: space.xxxl },
  column: { width: "100%", maxWidth: READING_WIDTH, gap: space.lg },
  description: { minHeight: 96, textAlignVertical: "top" },
  dates: { flexDirection: "row", gap: space.md },
  date: { flex: 1 },
  readOnlyDates: { fontFamily: fonts.mono, fontSize: 14 },
  note: { fontSize: 14, lineHeight: 20, textAlign: "center" },
  start: { alignSelf: "flex-start" },
});
