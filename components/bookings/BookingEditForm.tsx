import { useState } from "react";
import { StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { Code, ConnectError } from "@connectrpc/connect";
import { DatePicker } from "@/components/DatePicker";
import { TimeField, readClock } from "@/components/TimeField";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { Notice } from "@/components/ui/Notice";
import { Text } from "@/components/ui/Text";
import {
  addressOf,
  splitLocal,
  timeLabels,
  type ShownBooking,
} from "@/lib/bookingFacts";
import { space } from "@/lib/design";
import { useUpdateBooking } from "@/lib/hooks/useBookings";
import { parsePrice, priceText } from "@/lib/money";
import { useTheme } from "@/lib/theme";

type Props = {
  tripId: string;
  booking: ShownBooking;
  onDone: () => void;
};

const localOf = (date: string, time: string) =>
  time ? `${date}T${time}` : date;

/** Correct what was read from a confirmation. Only what was changed is sent: later mails leave that alone. */
export function BookingEditForm({ tripId, booking, onDone }: Props) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const update = useUpdateBooking();
  // As it was when the form opened, so a refetch under it is no edit.
  const [was] = useState(() => {
    const start = splitLocal(booking.localStart);
    const end = splitLocal(booking.localEnd);
    return {
      title: booking.title,
      code: booking.confirmationCode,
      address: addressOf(booking),
      price: priceText(booking.priceCents ?? 0n, booking.currency ?? ""),
      currency: booking.currency ?? "",
      startDate: start.date,
      startTime: start.time,
      endDate: end.date,
      endTime: end.time,
    };
  });
  const [now, setNow] = useState(was);
  const [failed, setFailed] = useState<string | null>(null);
  const set = (field: keyof typeof was) => (value: string) => {
    setFailed(null);
    setNow((current) => ({ ...current, [field]: value }));
  };

  const labels = timeLabels(booking.type);
  // It can arrive by a clock behind the one it left by; the server compares the instants.
  const rides = labels.end === "bookings.arrives";
  const currency = now.currency.trim().toUpperCase();
  const startClock = now.startTime ? readClock(now.startTime) : "";
  const endClock = now.endTime ? readClock(now.endTime) : "";
  const start = now.startDate ? localOf(now.startDate, startClock ?? "") : "";
  const end = now.endDate ? localOf(now.endDate, endClock ?? "") : "";
  const priceEdited =
    now.price.trim() !== was.price ||
    (!!now.price.trim() && currency !== was.currency);
  const price = now.price.trim() ? parsePrice(now.price, currency) : 0n;

  const problem =
    !now.title.trim() && was.title
      ? t("bookings.edit.needsTitle")
      : startClock === null || endClock === null
        ? t("bookings.edit.badTime")
        : (was.startDate && !now.startDate) ||
            (now.startTime && !now.startDate) ||
            (now.endTime && !now.endDate)
          ? t("bookings.edit.needsDate")
          : start &&
              end &&
              (now.endDate < now.startDate ||
                (!rides && !!startClock && !!endClock && end < start))
            ? t("bookings.edit.endsFirst")
            : priceEdited &&
                (price === null || (price > 0n && !/^[A-Z]{3}$/.test(currency)))
              ? t("bookings.edit.badPrice")
              : null;

  const startEdited = start !== localOf(was.startDate, was.startTime);
  const endEdited = end !== localOf(was.endDate, was.endTime);

  const save = () => {
    if (problem || update.isPending) return;
    const changed = (field: "title" | "code" | "address") =>
      now[field].trim() !== was[field].trim() ? now[field].trim() : "";
    const emptied = (field: "code" | "address") =>
      !now[field].trim() && !!was[field].trim();
    const request = {
      id: booking.id,
      title: changed("title"),
      confirmationCode: changed("code"),
      address: changed("address"),
      priceCents: priceEdited ? (price ?? 0n) : 0n,
      currency: priceEdited && now.price.trim() ? currency : "",
      localStart: startEdited ? start : "",
      localEnd: endEdited ? end : "",
      clear: [
        emptied("code") && "confirmation_code",
        emptied("address") && "address",
        !!was.endDate && !now.endDate && "end_time",
        !!was.price && !now.price.trim() && "price",
      ].filter((field): field is string => !!field),
    };
    const { id: _id, clear, ...fields } = request;
    if (clear.length === 0 && Object.values(fields).every((value) => !value)) {
      onDone();
      return;
    }
    update.mutate(
      { ...request, tripId },
      {
        onSuccess: onDone,
        onError: (err) => {
          const code = err instanceof ConnectError ? err.code : undefined;
          setFailed(
            code === Code.NotFound
              ? t("bookings.edit.gone")
              : code === Code.InvalidArgument && (startEdited || endEdited)
                ? t("bookings.edit.endsFirst")
                : t("bookings.edit.failed"),
          );
        },
      },
    );
  };

  return (
    <View style={styles.form} testID="booking-edit-form">
      <Field
        label={t("bookings.edit.title")}
        value={now.title}
        onChangeText={set("title")}
        maxLength={200}
        testID="edit-title"
      />
      {booking.timesEditable ? (
        <>
          <View style={styles.pair}>
            <View style={styles.half}>
              <DatePicker
                label={t(labels.start)}
                value={now.startDate}
                onChange={set("startDate")}
              />
            </View>
            <View style={styles.half}>
              <TimeField
                label={t("bookings.edit.timeOf", { what: t(labels.start) })}
                value={now.startTime}
                onChange={set("startTime")}
                testID="edit-start-time"
              />
            </View>
          </View>
          <View style={styles.pair}>
            <View style={styles.half}>
              <DatePicker
                label={t(labels.end)}
                value={now.endDate}
                onChange={set("endDate")}
              />
            </View>
            <View style={styles.half}>
              <TimeField
                label={t("bookings.edit.timeOf", { what: t(labels.end) })}
                value={now.endTime}
                onChange={set("endTime")}
                testID="edit-end-time"
              />
            </View>
          </View>
          {/* A phone's date picker cannot be emptied, nor can Safari's. */}
          {now.endDate ? (
            <Button
              variant="outline"
              label={t("bookings.edit.removeEnd")}
              onPress={() => {
                setFailed(null);
                setNow((current) => ({ ...current, endDate: "", endTime: "" }));
              }}
              style={styles.start}
              testID="edit-remove-end"
            />
          ) : null}
          <Text style={[styles.hint, { color: colors.textSecondary }]}>
            {booking.closedToMails
              ? t("bookings.localTimes")
              : t("bookings.edit.timesHint")}
          </Text>
        </>
      ) : (
        <Text style={[styles.hint, { color: colors.textSecondary }]}>
          {t(
            booking.closedToMails
              ? "bookings.edit.timesClosed"
              : "bookings.edit.timesFromMail",
          )}
        </Text>
      )}
      <Field
        label={t("bookings.code")}
        value={now.code}
        onChangeText={set("code")}
        autoCapitalize="characters"
        autoCorrect={false}
        maxLength={100}
        testID="edit-code"
      />
      <Field
        label={t("bookings.address")}
        value={now.address}
        onChangeText={set("address")}
        maxLength={500}
        testID="edit-address"
      />
      <View style={styles.pair}>
        <View style={styles.half}>
          <Field
            label={t("bookings.fact.price")}
            value={now.price}
            onChangeText={set("price")}
            keyboardType="decimal-pad"
            maxLength={16}
            testID="edit-price"
          />
        </View>
        <View style={styles.half}>
          <Field
            label={t("bookings.edit.currency")}
            value={now.currency}
            onChangeText={set("currency")}
            placeholder="CAD"
            autoCapitalize="characters"
            autoCorrect={false}
            maxLength={3}
            testID="edit-currency"
          />
        </View>
      </View>
      {problem || failed ? (
        <Notice
          tone="error"
          message={problem ?? failed ?? ""}
          testID="edit-problem"
        />
      ) : null}
      <View style={styles.actions}>
        <Button
          label={
            update.isPending ? t("tripSettings.saving") : t("tripSettings.save")
          }
          onPress={save}
          disabled={!!problem || update.isPending}
          testID="edit-save"
        />
        <Button
          label={t("common.cancel")}
          variant="outline"
          onPress={onDone}
          disabled={update.isPending}
          testID="edit-cancel"
        />
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  form: { gap: space.lg },
  pair: { flexDirection: "row", flexWrap: "wrap", gap: space.md },
  half: { flexGrow: 1, flexBasis: 140, minWidth: 0 },
  start: { alignSelf: "flex-start" },
  hint: { fontSize: 13, lineHeight: 18 },
  actions: { flexDirection: "row", flexWrap: "wrap", gap: space.sm },
});
