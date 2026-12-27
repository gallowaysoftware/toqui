import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  ActivityIndicator,
  Linking,
  ScrollView,
  StyleSheet,
  View,
} from "react-native";
import * as Clipboard from "expo-clipboard";
import { useLocalSearchParams, useRouter } from "expo-router";
import { useTranslation } from "react-i18next";
import {
  Check,
  Copy,
  MapPin,
  Pencil,
  Phone,
  RefreshCw,
  Trash2,
} from "lucide-react-native";
import { BookingEditForm } from "@/components/bookings/BookingEditForm";
import { bookingKind } from "@/components/bookings/bookingKind";
import { SettingsSection } from "@/components/settings/SettingsSection";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { IconButton } from "@/components/ui/IconButton";
import { Notice } from "@/components/ui/Notice";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import {
  addressOf,
  bookingFacts,
  flightLegs,
  formatLocal,
  legFacts,
  phoneOf,
  timeLabels,
  type ShownBooking,
} from "@/lib/bookingFacts";
import { confirmDestructive } from "@/lib/confirm";
import { fonts, READING_WIDTH, space } from "@/lib/design";
import { useBookings, useDeleteBooking } from "@/lib/hooks/useBookings";
import { useOfflineTrip } from "@/lib/offline";
import { useTheme } from "@/lib/theme";

export default function BookingScreen() {
  const { tripId, bookingId } = useLocalSearchParams<{
    tripId: string;
    bookingId: string;
  }>();
  const { t } = useTranslation();
  const router = useRouter();
  const { colors } = useTheme();
  const { bookings, hasData, error, refetch } = useBookings(tripId!);
  const { isOffline, saved, isLoadingCache } = useOfflineTrip(tripId);
  const { accessToken, isLoading: readingSession } = useAuth();
  const [editing, setEditing] = useState(false);
  const signedOut = !readingSession && !accessToken;

  const listed: ShownBooking[] | null = signedOut
    ? null
    : hasData
      ? bookings
      : isOffline
        ? (saved?.bookings ?? null)
        : null;
  const booking = listed?.find((one) => one.id === bookingId);
  const toList = () => router.replace(`/trips/${tripId}/bookings` as never);

  if (!booking) {
    const nothingSaved =
      isOffline && !listed && !isLoadingCache && !readingSession;
    const failed = !listed && !nothingSaved && error != null;
    const waiting = !listed && !signedOut && !nothingSaved && !failed;
    return (
      <View style={styles.center}>
        {waiting ? (
          <ActivityIndicator size="large" color={colors.accent} />
        ) : (
          <>
            <Text
              style={[styles.missing, { color: colors.textPrimary }]}
              testID="booking-missing"
            >
              {signedOut
                ? t("bookings.signedOut")
                : nothingSaved
                  ? t("bookings.notSaved")
                  : failed
                    ? t("bookings.loadErrorSubtitle")
                    : t("bookings.notFound")}
            </Text>
            {failed ? (
              <Button
                variant="outline"
                label={t("common.retry")}
                icon={(color) => <RefreshCw color={color} size={16} />}
                onPress={() => void refetch()}
              />
            ) : listed ? (
              <Button
                variant="outline"
                label={t("bookings.backToList")}
                onPress={toList}
              />
            ) : null}
          </>
        )}
      </View>
    );
  }

  const canChange = !booking.addedByOther;
  return (
    <ScrollView
      style={{ backgroundColor: colors.surfaceSecondary }}
      contentContainerStyle={styles.content}
      keyboardShouldPersistTaps="handled"
    >
      <View style={styles.column}>
        <Heading booking={booking} />
        {isOffline ? (
          <Notice tone="warning" message={t("bookings.offline")} />
        ) : null}
        {editing ? (
          <SettingsSection title={t("bookings.editTitle")}>
            <BookingEditForm
              key={booking.id}
              tripId={tripId!}
              booking={booking}
              onDone={() => setEditing(false)}
            />
          </SettingsSection>
        ) : (
          <>
            <When booking={booking} />
            <Details booking={booking} />
            {canChange ? (
              <View style={styles.actions}>
                <Button
                  label={t("bookings.editButton")}
                  icon={(color) => <Pencil color={color} size={16} />}
                  onPress={() => setEditing(true)}
                  disabled={isOffline}
                  testID="booking-edit"
                />
                <DeleteButton
                  tripId={tripId!}
                  booking={booking}
                  disabled={isOffline}
                  onDeleted={toList}
                />
              </View>
            ) : null}
            {booking.rawSource ? <Mail text={booking.rawSource} /> : null}
          </>
        )}
      </View>
    </ScrollView>
  );
}

function Heading({ booking }: { booking: ShownBooking }) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const { labelKey, Icon } = bookingKind(booking.type);
  return (
    <View style={styles.heading}>
      <View style={styles.kind}>
        <Icon color={colors.teal} size={18} />
        <Eyebrow>
          {[t(labelKey), booking.addedByOther && t("bookings.addedByOther")]
            .filter(Boolean)
            .join(" · ")}
        </Eyebrow>
      </View>
      <Text
        role="heading"
        aria-level={2}
        style={[styles.title, { color: colors.textPrimary }]}
        selectable
      >
        {booking.title || booking.provider || t("bookings.untitled")}
      </Text>
    </View>
  );
}

function Row({
  label,
  value,
  mono,
  children,
}: {
  label: string;
  value: string;
  mono?: boolean;
  children?: ReactNode;
}) {
  const { colors } = useTheme();
  return (
    <View style={styles.row}>
      <View style={styles.rowText}>
        <Text style={[styles.label, { color: colors.textSecondary }]}>
          {label}
        </Text>
        <Text
          style={[
            mono ? styles.mono : styles.value,
            { color: colors.textPrimary },
          ]}
          selectable
        >
          {value}
        </Text>
      </View>
      {children}
    </View>
  );
}

function When({ booking }: { booking: ShownBooking }) {
  const { t, i18n } = useTranslation();
  const { colors } = useTheme();
  const labels = timeLabels(booking.type);
  const legs = flightLegs(booking);
  const start = formatLocal(booking.localStart, i18n.language);
  const end = formatLocal(booking.localEnd, i18n.language);
  const several =
    booking.timesEditable === false &&
    legs.length === 0 &&
    booking.bookingDetails?.case !== "flightDetails";
  return (
    <SettingsSection
      title={
        start || end || legs.length > 0
          ? t("bookings.when")
          : t("bookings.noTimes")
      }
      testID="booking-when"
    >
      {legs.length > 0
        ? legs.map((leg, i) => (
            <View
              key={i}
              style={[
                styles.leg,
                i > 0 && { borderTopWidth: 1, borderTopColor: colors.border },
              ]}
              testID="booking-leg"
            >
              <Text style={[styles.legTitle, { color: colors.textPrimary }]}>
                {[
                  leg.flightNumber,
                  [leg.departureAirport, leg.arrivalAirport]
                    .filter(Boolean)
                    .join(" → "),
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </Text>
              {leg.departureTime ? (
                <Row
                  label={t("bookings.departs")}
                  value={
                    formatLocal(leg.departureTime, i18n.language) ||
                    leg.departureTime
                  }
                  mono
                />
              ) : null}
              {leg.arrivalTime ? (
                <Row
                  label={t("bookings.arrives")}
                  value={
                    formatLocal(leg.arrivalTime, i18n.language) ||
                    leg.arrivalTime
                  }
                  mono
                />
              ) : null}
              {legFacts(booking, i, t).map((fact) => (
                <Row key={fact.key} label={fact.label} value={fact.value} />
              ))}
            </View>
          ))
        : null}
      {legs.length === 0 && start ? (
        <Row label={t(labels.start)} value={start} mono />
      ) : null}
      {legs.length === 0 && end ? (
        <Row label={t(labels.end)} value={end} mono />
      ) : null}
      {start || end || legs.length > 0 ? (
        <Text style={[styles.note, { color: colors.textSecondary }]}>
          {[
            t("bookings.localTimes"),
            several && t("bookings.severalParts"),
            booking.closedToMails && t("bookings.closedToMails"),
          ]
            .filter(Boolean)
            .join(" ")}
        </Text>
      ) : null}
    </SettingsSection>
  );
}

function Details({ booking }: { booking: ShownBooking }) {
  const { t, i18n } = useTranslation();
  const code = booking.confirmationCode.trim();
  const address = addressOf(booking);
  const phone = phoneOf(booking);
  const facts = bookingFacts(booking, t, i18n.language);
  if (!code && !address && !phone && facts.length === 0) return null;
  return (
    <SettingsSection title={t("bookings.details")} testID="booking-details">
      {code ? (
        <Row label={t("bookings.code")} value={code} mono>
          <CopyButton text={code} label={t("bookings.copyCode")} />
        </Row>
      ) : null}
      {address ? (
        <>
          <Row label={t("bookings.address")} value={address}>
            <CopyButton text={address} label={t("bookings.copyAddress")} />
          </Row>
          <Button
            variant="outline"
            label={t("bookings.openMaps")}
            icon={(color) => <MapPin color={color} size={16} />}
            onPress={() =>
              void Linking.openURL(
                `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(address)}`,
              )
            }
            style={styles.start}
            testID="booking-maps"
          />
        </>
      ) : null}
      {phone ? (
        <Row label={t("bookings.phone")} value={phone}>
          <IconButton
            label={t("bookings.call", { number: phone })}
            icon={(color) => <Phone color={color} size={18} />}
            onPress={() =>
              void Linking.openURL(`tel:${phone.replace(/[^\d+]/g, "")}`)
            }
          />
        </Row>
      ) : null}
      {facts.map((fact) => (
        <Row key={fact.key} label={fact.label} value={fact.value} />
      ))}
    </SettingsSection>
  );
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(timer);
  }, [copied]);
  const Icon = copied ? Check : Copy;
  return (
    <IconButton
      label={copied ? t("bookings.copied") : label}
      icon={(color) => <Icon color={color} size={18} />}
      onPress={() =>
        void Clipboard.setStringAsync(text).then(
          () => setCopied(true),
          () => undefined,
        )
      }
    />
  );
}

function DeleteButton({
  tripId,
  booking,
  disabled,
  onDeleted,
}: {
  tripId: string;
  booking: ShownBooking;
  disabled: boolean;
  onDeleted: () => void;
}) {
  const { t } = useTranslation();
  const remove = useDeleteBooking();
  const [failed, setFailed] = useState(false);
  // A second press while the phone's confirmation is still up would stack another.
  const asking = useRef(false);
  const title = booking.title || booking.provider || t("bookings.untitled");
  const press = async () => {
    if (asking.current) return;
    asking.current = true;
    try {
      const confirmed = await confirmDestructive({
        title: t("bookings.deleteTitle"),
        message: t("bookings.deleteConfirm", { title }),
        confirmLabel: t("common.delete"),
        cancelLabel: t("common.cancel"),
      });
      if (!confirmed) return;
      setFailed(false);
      remove.mutate(
        { id: booking.id, tripId },
        { onSuccess: onDeleted, onError: () => setFailed(true) },
      );
    } finally {
      asking.current = false;
    }
  };
  return (
    <>
      <Button
        variant="outline"
        label={t("bookings.deleteButton")}
        icon={(color) => <Trash2 color={color} size={16} />}
        onPress={() => void press()}
        disabled={disabled || remove.isPending}
        testID="booking-delete"
      />
      {failed ? (
        <Notice tone="error" message={t("bookings.deleteError", { title })} />
      ) : null}
    </>
  );
}

function Mail({ text }: { text: string }) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const [open, setOpen] = useState(false);
  return (
    <SettingsSection title={t("bookings.mailTitle")} testID="booking-mail">
      <Button
        variant="outline"
        label={open ? t("bookings.mailHide") : t("bookings.mailShow")}
        onPress={() => setOpen(!open)}
        style={styles.start}
        testID="booking-mail-toggle"
      />
      {open ? (
        <Text style={[styles.mail, { color: colors.textSecondary }]} selectable>
          {text}
        </Text>
      ) : null}
    </SettingsSection>
  );
}

const styles = StyleSheet.create({
  content: { padding: space.lg, paddingBottom: space.xxxl },
  column: { width: "100%", maxWidth: READING_WIDTH, gap: space.lg },
  center: {
    flex: 1,
    alignItems: "center",
    justifyContent: "center",
    padding: space.xl,
    gap: space.lg,
  },
  missing: { fontSize: 16, lineHeight: 22, textAlign: "center" },
  heading: { gap: space.xs },
  kind: { flexDirection: "row", alignItems: "center", gap: space.sm },
  title: {
    fontFamily: fonts.display,
    fontSize: 26,
    lineHeight: 32,
    letterSpacing: -0.4,
  },
  row: { flexDirection: "row", alignItems: "center", gap: space.md },
  rowText: { flex: 1, minWidth: 0, gap: 2 },
  label: { fontSize: 13, lineHeight: 18 },
  value: { fontSize: 16, lineHeight: 22 },
  mono: { fontFamily: fonts.mono, fontSize: 15, lineHeight: 22 },
  leg: { gap: space.sm, paddingTop: space.sm },
  legTitle: { fontFamily: fonts.bodySemibold, fontSize: 15, lineHeight: 20 },
  note: { fontSize: 13, lineHeight: 18 },
  mail: { fontSize: 13, lineHeight: 19 },
  start: { alignSelf: "flex-start" },
  actions: { flexDirection: "row", flexWrap: "wrap", gap: space.sm },
});
