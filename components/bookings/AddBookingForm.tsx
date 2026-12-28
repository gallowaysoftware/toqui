import { useRef, useState } from "react";
import { StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { Code, ConnectError } from "@connectrpc/connect";
import { Plus } from "lucide-react-native";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { Notice } from "@/components/ui/Notice";
import { space } from "@/lib/design";
import { useIngestBooking } from "@/lib/hooks/useBookings";
import { BookingType } from "@gen/toqui/v1/booking_pb";

// IngestBookingRequest.raw_text's own limit.
const MAX_TEXT = 50000;

type Outcome =
  | {
      kind: "read";
      bookings: { said: keyof typeof SAID; title: string }[];
      conflicts: string[];
    }
  | { kind: "error"; message: string };

const SAID = {
  added: "bookings.added",
  updated: "bookings.updated",
  kept: "bookings.alreadyThere",
  closed: "bookings.closedAlready",
} as const;

type Props = {
  tripId: string;
  autoFocus?: boolean;
  /** The text can be typed but not sent (offline). */
  disabled?: boolean;
};

/** Paste a confirmation; the server reads the booking out of it. */
export function AddBookingForm({ tripId, autoFocus, disabled }: Props) {
  const { t } = useTranslation();
  const ingest = useIngestBooking();
  const [text, setText] = useState("");
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  // isPending only changes on the next render; two presses in one tick would add it twice.
  const sending = useRef(false);

  const failure = (err: unknown) => {
    const code = err instanceof ConnectError ? err.code : undefined;
    if (code === Code.PermissionDenied) return t("bookings.addNotAllowed");
    if (code === Code.InvalidArgument) return t("bookings.addNotABooking");
    // The server's one answer for text it could not read and for a model that is busy or down.
    if (code === Code.Unavailable) return t("bookings.addError");
    return t("bookings.addFailed");
  };

  const add = async () => {
    const rawText = text.trim();
    if (!rawText || sending.current) return;
    sending.current = true;
    setOutcome(null);
    try {
      const result = await ingest.mutateAsync({
        tripId,
        type: BookingType.UNSPECIFIED,
        rawText,
      });
      setText("");
      setOutcome({
        kind: "read",
        bookings: result.ingested.map((one) => ({
          said: one.wasUpdated
            ? "updated"
            : !one.matchedExisting
              ? "added"
              : one.booking?.closedToMails
                ? "closed"
                : "kept",
          title:
            one.booking?.title ||
            one.booking?.provider ||
            t("bookings.untitled"),
        })),
        // Two clashes of one kind carry the same sentence.
        conflicts: [
          ...new Set(result.conflicts.map((c) => c.message).filter(Boolean)),
        ],
      });
    } catch (err) {
      setOutcome({ kind: "error", message: failure(err) });
    } finally {
      sending.current = false;
    }
  };

  return (
    <View style={styles.form}>
      <Field
        label={t("bookings.pasteLabel")}
        placeholder={t("bookings.pastePlaceholder")}
        value={text}
        onChangeText={setText}
        editable={!ingest.isPending}
        multiline
        maxLength={MAX_TEXT}
        hint={text.length >= MAX_TEXT ? t("bookings.tooLong") : undefined}
        autoFocus={autoFocus}
        style={styles.text}
        testID="booking-text"
      />
      {outcome?.kind === "error" ? (
        <Notice
          tone="error"
          message={outcome.message}
          testID="booking-add-error"
        />
      ) : null}
      {outcome?.kind === "read"
        ? outcome.bookings.map((one, i) => (
            <Notice
              key={i}
              tone="success"
              message={t(SAID[one.said], { title: one.title })}
              testID="booking-added"
            />
          ))
        : null}
      {outcome?.kind === "read"
        ? outcome.conflicts.map((message) => (
            <Notice
              key={message}
              tone="warning"
              message={message}
              testID="booking-conflict"
            />
          ))
        : null}
      <Button
        label={
          ingest.isPending ? t("bookings.adding") : t("bookings.addBooking")
        }
        icon={(color) => <Plus color={color} size={16} />}
        onPress={() => void add()}
        disabled={!text.trim() || ingest.isPending || disabled}
        style={styles.start}
        testID="booking-add"
      />
    </View>
  );
}

const styles = StyleSheet.create({
  form: { gap: space.md },
  text: { minHeight: 120, textAlignVertical: "top" },
  start: { alignSelf: "flex-start" },
});
