import { Platform } from "react-native";

export async function saveTextFile(
  filename: string,
  mimeType: string,
  content: string,
  uti?: string,
): Promise<void> {
  if (Platform.OS === "web") {
    const url = URL.createObjectURL(
      new Blob([content], { type: `${mimeType};charset=utf-8` }),
    );
    const link = document.createElement("a");
    link.href = url;
    link.download = filename;
    link.style.display = "none";
    document.body.appendChild(link);
    link.click();
    // Not at once: some browsers cancel a download whose URL is revoked in the same tick.
    setTimeout(() => {
      link.remove();
      URL.revokeObjectURL(url);
    }, 100);
    return;
  }

  // Imported here so the web bundle and the tests never load the native modules.
  const { File, Paths } = await import("expo-file-system");
  const Sharing = await import("expo-sharing");
  const file = new File(Paths.cache, filename);
  file.write(content);
  await Sharing.shareAsync(file.uri, { mimeType, UTI: uti });
}
