import { View, Pressable, StyleSheet, Platform } from "react-native";
import { Text, TextInput } from "@/components/ui/Text";
import { useState, useCallback, useRef, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { ArrowRight, Paperclip, X } from "lucide-react-native";
import { READING_WIDTH, radius, space } from "@/lib/design";
import { useTheme } from "@/lib/theme";

interface AttachmentFile {
  filename: string;
  mediaType: string;
  data: Uint8Array;
}

interface ChatInputProps {
  onSend: (message: string, attachments?: AttachmentFile[]) => void;
  disabled?: boolean;
  placeholder?: string;
}

const MAX_FILE_SIZE = 10 * 1024 * 1024; // 10MB
const ALLOWED_TYPES = [
  "image/jpeg", "image/png", "image/gif", "image/webp",
  "application/pdf", "text/plain", "text/csv",
];

function readFileAsUint8Array(file: File): Promise<Uint8Array> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer));
    reader.onerror = reject;
    reader.readAsArrayBuffer(file);
  });
}

/** The i18n key of what is wrong with a file, or null. */
function fileProblem(file: File): "tooLarge" | "unsupported" | null {
  if (file.size > MAX_FILE_SIZE) return "tooLarge";
  if (!ALLOWED_TYPES.includes(file.type) && !file.name.match(/\.(jpg|jpeg|png|gif|webp|pdf|txt|csv)$/i)) {
    return "unsupported";
  }
  return null;
}

export function ChatInput({ onSend, disabled, placeholder }: ChatInputProps) {
  const { t } = useTranslation();
  const { colors } = useTheme();
  const [text, setText] = useState("");
  const [attachments, setAttachments] = useState<AttachmentFile[]>([]);
  const [isDragging, setIsDragging] = useState(false);
  const [error, setError] = useState("");
  const fileInputRef = useRef<HTMLInputElement>(null);

  const addFiles = useCallback(async (files: FileList | File[]) => {
    setError("");
    const newAttachments: AttachmentFile[] = [];
    for (const file of Array.from(files)) {
      if (attachments.length + newAttachments.length >= 5) {
        setError(t("chat.files.tooMany"));
        break;
      }
      const problem = fileProblem(file);
      if (problem) {
        setError(t(`chat.files.${problem}`, { name: file.name }));
        continue;
      }
      const data = await readFileAsUint8Array(file);
      newAttachments.push({
        filename: file.name,
        mediaType: file.type || "application/octet-stream",
        data,
      });
    }
    if (newAttachments.length > 0) {
      setAttachments((prev) => [...prev, ...newAttachments]);
    }
  }, [attachments.length, t]);

  const removeAttachment = useCallback((index: number) => {
    setAttachments((prev) => prev.filter((_, i) => i !== index));
  }, []);

  const handleSend = useCallback(() => {
    const trimmed = text.trim();
    if ((!trimmed && attachments.length === 0) || disabled) return;
    onSend(trimmed, attachments.length > 0 ? attachments : undefined);
    setText("");
    setAttachments([]);
    setError("");
  }, [text, attachments, disabled, onSend]);

  // Web: Enter sends, Shift+Enter inserts newline
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const textInputRef = useRef<any>(null);

  useEffect(() => {
    if (Platform.OS !== "web") return;
    // On web, RN TextInput renders as a <textarea>. Attach a native keydown
    // listener so we can call preventDefault() to stop the newline insertion.
    const node = textInputRef.current as HTMLTextAreaElement | null;
    if (!node) return;
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Enter" && !e.shiftKey) {
        e.preventDefault();
        handleSend();
      }
    };
    node.addEventListener("keydown", handler);
    return () => node.removeEventListener("keydown", handler);
  }, [handleSend]);

  const handleFileSelect = useCallback(() => {
    if (Platform.OS === "web") {
      fileInputRef.current?.click();
    } else {
      // Native: use expo-document-picker
      void (async () => {
        const { getDocumentAsync } = await import("expo-document-picker");
        const result = await getDocumentAsync({
          multiple: true,
          type: ALLOWED_TYPES,
        });
        if (result.canceled || !result.assets) return;
        const files: AttachmentFile[] = [];
        for (const asset of result.assets) {
          if (asset.size && asset.size > MAX_FILE_SIZE) {
            setError(t("chat.files.tooLarge", { name: asset.name }));
            continue;
          }
          const ExpoFS = await import("expo-file-system");
          const base64 = await ExpoFS.default.readAsStringAsync(asset.uri, { encoding: "base64" as const });
          const binary = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
          files.push({
            filename: asset.name,
            mediaType: asset.mimeType || "application/octet-stream",
            data: binary,
          });
        }
        if (files.length > 0) {
          setAttachments((prev) => [...prev, ...files].slice(0, 5));
        }
      })();
    }
  }, [t]);

  // Web-only drag-and-drop handlers
  const webDragProps = Platform.OS === "web" ? {
    onDragOver: (e: React.DragEvent) => { e.preventDefault(); setIsDragging(true); },
    onDragLeave: () => setIsDragging(false),
    onDrop: (e: React.DragEvent) => {
      e.preventDefault();
      setIsDragging(false);
      if (e.dataTransfer.files.length > 0) {
        void addFiles(e.dataTransfer.files);
      }
    },
  } as Record<string, unknown> : {};

  const styles = StyleSheet.create({
    wrapper: {
      backgroundColor: colors.surfaceSecondary,
      borderTopWidth: 1,
      borderTopColor: colors.border,
    },
    column: { width: "100%", maxWidth: READING_WIDTH, alignSelf: "center" },
    container: {
      flexDirection: "row",
      paddingVertical: 10,
      paddingHorizontal: space.lg,
      gap: space.sm,
      alignItems: "flex-end",
    },
    dragging: {
      backgroundColor: colors.accentSoft,
    },
    input: {
      flex: 1,
      borderWidth: 1,
      borderColor: colors.inputBorder,
      borderRadius: radius.row,
      paddingHorizontal: 14,
      paddingVertical: 11,
      minHeight: 44,
      fontSize: 15,
      maxHeight: 120,
      color: colors.textPrimary,
      backgroundColor: colors.inputBg,
    },
    attachButton: {
      width: 44,
      height: 44,
      justifyContent: "center",
      alignItems: "center",
    },
    sendButton: {
      backgroundColor: colors.accent,
      borderRadius: radius.row,
      width: 44,
      height: 44,
      justifyContent: "center",
      alignItems: "center",
    },
    disabledButton: {
      opacity: 0.4,
    },
    attachmentRow: {
      flexDirection: "row",
      flexWrap: "wrap",
      gap: 6,
      paddingHorizontal: space.lg,
      paddingTop: space.sm,
    },
    attachmentChip: {
      flexDirection: "row",
      alignItems: "center",
      gap: 6,
      backgroundColor: colors.surfaceTertiary,
      borderRadius: radius.control,
      paddingHorizontal: 10,
      paddingVertical: 5,
      maxWidth: 200,
    },
    attachmentName: {
      fontSize: 12,
      color: colors.textSecondary,
      flex: 1,
    },
    errorText: {
      fontSize: 12,
      color: colors.error,
      paddingHorizontal: space.lg,
      paddingTop: space.xs,
    },
  });

  return (
    <View style={styles.wrapper}>
     <View style={styles.column}>
      {attachments.length > 0 && (
        <View style={styles.attachmentRow}>
          {attachments.map((a, i) => (
            <View key={`${a.filename}-${i}`} style={styles.attachmentChip}>
              <Text style={styles.attachmentName} numberOfLines={1}>{a.filename}</Text>
              <Pressable
                onPress={() => removeAttachment(i)}
                hitSlop={8}
                accessibilityLabel={t("chat.files.remove", { name: a.filename })}
                accessibilityRole="button"
              >
                <X color={colors.textSecondary} size={14} />
              </Pressable>
            </View>
          ))}
        </View>
      )}
      {error ? <Text style={styles.errorText} accessibilityLiveRegion="polite">{error}</Text> : null}
      <View
        style={[styles.container, isDragging && styles.dragging]}
        {...webDragProps}
      >
        <Pressable
          style={styles.attachButton}
          onPress={handleFileSelect}
          disabled={disabled}
          accessibilityLabel={t("chat.attach")}
          accessibilityRole="button"
        >
          <Paperclip color={disabled ? colors.borderStrong : colors.textSecondary} size={20} />
        </Pressable>
        <TextInput
          ref={textInputRef}
          style={[styles.input, disabled && { backgroundColor: colors.surfaceSecondary }]}
          value={text}
          onChangeText={setText}
          placeholder={isDragging ? t("chat.files.drop") : (placeholder ?? t("chat.inputPlaceholder"))}
          accessibilityLabel={placeholder ?? t("chat.inputPlaceholder")}
          placeholderTextColor={colors.textTertiary}
          multiline
          maxLength={10000}
          editable={!disabled}
          onSubmitEditing={Platform.OS !== "web" ? handleSend : undefined}
          blurOnSubmit={false}
        />
        <Pressable
          role="button"
          aria-label={t("chat.send")}
          accessibilityLabel={t("chat.send")}
          style={[
            styles.sendButton,
            (!text.trim() && attachments.length === 0 || disabled) && styles.disabledButton,
          ]}
          onPress={handleSend}
          disabled={(!text.trim() && attachments.length === 0) || disabled}
        >
          <ArrowRight color={colors.onAccent} size={18} />
        </Pressable>
        {Platform.OS === "web" && (
          <input
            ref={fileInputRef as React.RefObject<HTMLInputElement>}
            type="file"
            multiple
            accept={ALLOWED_TYPES.join(",")}
            style={{ display: "none" }}
            onChange={(e) => {
              if (e.target.files) void addFiles(e.target.files);
              e.target.value = "";
            }}
          />
        )}
      </View>
     </View>
    </View>
  );
}
