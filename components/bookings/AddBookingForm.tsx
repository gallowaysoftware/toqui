import { useEffect, useRef, useState } from "react";
import { Image, Platform, StyleSheet, View } from "react-native";
import { useTranslation } from "react-i18next";
import { Code, ConnectError } from "@connectrpc/connect";
import { ImagePlus, Plus, X } from "lucide-react-native";
import { Button } from "@/components/ui/Button";
import { Field } from "@/components/ui/Field";
import { IconButton } from "@/components/ui/IconButton";
import { Notice } from "@/components/ui/Notice";
import { radius, space } from "@/lib/design";
import { useIngestBooking } from "@/lib/hooks/useBookings";
import {
  MAX_PICTURES,
  onPicturesGiven,
  openFiles,
  pickPictures,
  type Opened,
  type Picture,
} from "@/lib/pictures";
import { useTheme } from "@/lib/theme";
import { BookingType } from "@gen/toqui/v1/booking_pb";

// IngestBookingRequest.raw_text's own limit.
const MAX_TEXT = 50000;

type Outcome =
  | {
      kind: "read";
      bookings: { said: keyof typeof SAID; title: string }[];
      conflicts: string[];
      leftOut: boolean;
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
  /** A booking can be prepared but not sent (offline). */
  disabled?: boolean;
};

/** Paste a confirmation or add pictures of it; the server reads the booking out of them. */
export function AddBookingForm({ tripId, autoFocus, disabled }: Props) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const ingest = useIngestBooking();
  const [text, setText] = useState("");
  const [pictures, setPictures] = useState<Picture[]>([]);
  const [pictureProblem, setPictureProblem] = useState("");
  const [opening, setOpening] = useState(0);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const held = useRef(pictures);
  const queue = useRef(Promise.resolve());
  const queued = useRef(0);
  const form = useRef<View>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  // isPending only changes on the next render; two presses in one tick would add it twice.
  const sending = useRef(false);

  const keep = (pictures: Picture[]) => {
    held.current = pictures;
    setPictures(pictures);
  };

  // One after the other, so what is pasted while others open is not lost.
  const addPictures = (open: (room: number) => Promise<Opened>) => {
    setOpening((n) => n + 1);
    if (queued.current++ === 0) setPictureProblem("");
    const say = (problem: string) =>
      setPictureProblem((said) => [said, problem].filter(Boolean).join(" "));
    queue.current = queue.current.then(async () => {
      try {
        const opened = await open(MAX_PICTURES - held.current.length);
        keep([...held.current, ...opened.pictures]);
        say(
          [
            opened.refused.length &&
              t("bookings.pictures.unreadable", {
                name: opened.refused.join(", "),
              }),
            opened.tooMany &&
              t("bookings.pictures.tooMany", { count: MAX_PICTURES }),
          ]
            .filter(Boolean)
            .join(" "),
        );
      } catch {
        say(t("bookings.pictures.failed"));
      } finally {
        queued.current--;
        setOpening((n) => n - 1);
      }
    });
  };

  const addFiles = (files: File[]) =>
    addPictures((room) => openFiles(files, room));

  const given = useRef(addFiles);
  useEffect(() => {
    given.current = addFiles;
  });
  useEffect(
    () => onPicturesGiven(form.current, (files) => given.current(files)),
    [],
  );

  const failure = (err: unknown) => {
    const code = err instanceof ConnectError ? err.code : undefined;
    if (code === Code.PermissionDenied) return t("bookings.addNotAllowed");
    if (code === Code.InvalidArgument) {
      return pictures.length
        ? t("bookings.pictures.notABooking")
        : t("bookings.addNotABooking");
    }
    // The server's one answer for what it could not read and for a model that is busy or down.
    if (code === Code.Unavailable) {
      return pictures.length
        ? t("bookings.pictures.addError")
        : t("bookings.addError");
    }
    // A file the server cannot use, which only a phone app sends as it is.
    if (code === Code.FailedPrecondition) return t("bookings.pictures.refused");
    if (code === Code.DeadlineExceeded && pictures.length) {
      return t("bookings.pictures.tooSlow");
    }
    return t("bookings.addFailed");
  };

  const add = async () => {
    const rawText = text.trim();
    if ((!rawText && !pictures.length) || opening || sending.current) return;
    sending.current = true;
    setOutcome(null);
    setPictureProblem("");
    try {
      const result = await ingest.mutateAsync({
        tripId,
        type: BookingType.UNSPECIFIED,
        rawText,
        pictures: pictures.map((picture) => picture.data),
      });
      setText("");
      // One added meanwhile was not sent.
      keep(held.current.filter((picture) => !pictures.includes(picture)));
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
        leftOut: result.leftOut,
      });
    } catch (err) {
      setOutcome({ kind: "error", message: failure(err) });
    } finally {
      sending.current = false;
    }
  };

  return (
    <View style={styles.form} ref={form}>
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
      {pictures.length ? (
        <View style={styles.pictures}>
          {pictures.map((picture, i) => (
            <View
              key={i}
              style={[styles.picture, { borderColor: colors.border }]}
              testID="booking-picture"
            >
              <Image
                source={{ uri: picture.preview }}
                style={[
                  styles.preview,
                  { backgroundColor: colors.surfaceTertiary },
                ]}
                resizeMode="cover"
                accessibilityLabel={picture.name}
              />
              <IconButton
                label={t("bookings.pictures.remove", { name: picture.name })}
                icon={() => <X color={colors.textSecondary} size={18} />}
                onPress={() => {
                  keep(held.current.filter((one) => one !== picture));
                  setPictureProblem("");
                }}
                disabled={ingest.isPending}
                testID={`booking-picture-remove-${i}`}
              />
            </View>
          ))}
        </View>
      ) : null}
      {pictureProblem ? (
        <Notice
          tone="error"
          message={pictureProblem}
          testID="booking-picture-problem"
        />
      ) : null}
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
      {outcome?.kind === "read" && outcome.leftOut ? (
        <Notice
          tone="warning"
          message={t("bookings.pictures.leftOut")}
          testID="booking-left-out"
        />
      ) : null}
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
      <View style={styles.actions}>
        <Button
          label={
            ingest.isPending ? t("bookings.adding") : t("bookings.addBooking")
          }
          icon={(color) => <Plus color={color} size={16} />}
          onPress={() => void add()}
          disabled={
            (!text.trim() && !pictures.length) ||
            opening > 0 ||
            ingest.isPending ||
            disabled
          }
          testID="booking-add"
        />
        <Button
          variant="outline"
          label={
            opening ? t("bookings.pictures.opening") : t("bookings.pictures.add")
          }
          icon={(color) => <ImagePlus color={color} size={16} />}
          onPress={() =>
            Platform.OS === "web"
              ? fileInput.current?.click()
              : addPictures(pickPictures)
          }
          disabled={
            opening > 0 ||
            ingest.isPending ||
            pictures.length >= MAX_PICTURES
          }
          testID="booking-add-picture"
        />
      </View>
      {Platform.OS === "web" ? (
        <input
          ref={fileInput}
          type="file"
          multiple
          accept="image/*"
          style={{ display: "none" }}
          onChange={(e) => {
            const files = Array.from(e.target.files ?? []);
            // Else the same picture could not be picked again.
            e.target.value = "";
            if (files.length) addFiles(files);
          }}
          data-testid="booking-picture-input"
        />
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  form: { gap: space.md },
  text: { minHeight: 120, textAlignVertical: "top" },
  actions: { flexDirection: "row", flexWrap: "wrap", gap: space.sm },
  pictures: { flexDirection: "row", flexWrap: "wrap", gap: space.sm },
  picture: {
    flexDirection: "row",
    alignItems: "center",
    borderWidth: 1,
    borderRadius: radius.control,
    overflow: "hidden",
  },
  preview: { width: 72, height: 72 },
});
