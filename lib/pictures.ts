import { Platform } from "react-native";

// IngestBookingRequest.pictures' own limits.
export const MAX_PICTURES = 5;
const MAX_BYTES = 10 * 1024 * 1024;

// Small print stays legible, and a phone's photo goes from some 5 MB to under 1.
// By area, as a long screenshot would lose its width to a limit on its height.
const MAX_PIXELS = 4_000_000;
// Claude takes no picture with a longer side.
const MAX_SIDE = 8000;
const PREVIEW_HEIGHT = 144;

export type Picture = {
  name: string;
  data: Uint8Array;
  /** A URL to show it from. */
  preview: string;
};

function drawn(source: ImageBitmap, scale: number): HTMLCanvasElement {
  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, Math.round(source.width * scale));
  canvas.height = Math.max(1, Math.round(source.height * scale));
  const context = canvas.getContext("2d");
  if (!context) throw new Error("no canvas");
  // A see-through picture would turn black in a JPEG.
  context.fillStyle = "#ffffff";
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.drawImage(source, 0, 0, canvas.width, canvas.height);
  return canvas;
}

/**
 * The picture in a file the browser can open, as a JPEG that is no larger than
 * its text needs. Where it was taken, which a photo's file says, is not in it.
 * Rejects for any other file.
 */
export async function pictureFromFile(file: File): Promise<Picture> {
  const source = await createImageBitmap(file);
  try {
    const { width, height } = source;
    const canvas = drawn(
      source,
      Math.min(
        1,
        Math.sqrt(MAX_PIXELS / (width * height)),
        MAX_SIDE / Math.max(width, height),
      ),
    );
    const jpeg = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, "image/jpeg", 0.85),
    );
    if (!jpeg) throw new Error("no JPEG");
    return {
      name: file.name,
      data: new Uint8Array(await jpeg.arrayBuffer()),
      // The page's Content-Security-Policy lets it show data: and not blob:.
      preview: drawn(
        source,
        Math.min(1, PREVIEW_HEIGHT / source.height),
      ).toDataURL("image/jpeg", 0.7),
    };
  } finally {
    source.close();
  }
}

export type Opened = {
  pictures: Picture[];
  /** The names of files that cannot be sent. */
  refused: string[];
  /** Some were left out for want of room. */
  tooMany: boolean;
};

/**
 * Open files until there are `room` pictures. One at a time: a phone has no
 * room for five of its photos unpacked.
 */
export async function openEach<T extends { name: string }>(
  files: T[],
  room: number,
  open: (file: T) => Promise<Picture>,
): Promise<Opened> {
  const opened: Opened = { pictures: [], refused: [], tooMany: false };
  for (const file of files) {
    if (opened.pictures.length >= room) {
      opened.tooMany = true;
      break;
    }
    try {
      opened.pictures.push(await open(file));
    } catch {
      opened.refused.push(file.name);
    }
  }
  return opened;
}

export function openFiles(files: File[], room: number): Promise<Opened> {
  return openEach(files, room, pictureFromFile);
}

/** Let the person of a phone app pick pictures, which are sent as they are. */
export async function pickPictures(room: number): Promise<Opened> {
  const { getDocumentAsync } = await import("expo-document-picker");
  const { File: StoredFile } = await import("expo-file-system");
  const picked = await getDocumentAsync({
    multiple: true,
    type: ["image/jpeg", "image/png"],
  });
  return openEach(picked.assets ?? [], room, async ({ uri, name }) => {
    const data = await new StoredFile(uri).bytes();
    if (data.length > MAX_BYTES) throw new Error("too large");
    return { name, data, preview: uri };
  });
}

/**
 * Call `take` with the files pasted or dropped on an element of the page, also
 * those that are no pictures, so that they are refused by name. Returns what
 * stops it.
 */
export function onPicturesGiven(
  element: unknown,
  take: (files: File[]) => void,
): (() => void) | undefined {
  if (Platform.OS !== "web" || !(element instanceof HTMLElement)) return;
  const paste = (e: ClipboardEvent) => {
    const files = Array.from(e.clipboardData?.files ?? []);
    // Copied from a document, text comes with a picture of itself, and a file
    // copied from a folder comes with its name.
    const text = e.clipboardData?.getData("text/plain").trim();
    const names = files.map((file) => file.name).join("\n");
    if (!files.length || (text && text.replace(/\r/g, "") !== names)) return;
    e.preventDefault();
    take(files);
  };
  // Without this the browser leaves the page to open the file.
  const over = (e: DragEvent) => {
    if (e.dataTransfer?.types.includes("Files")) e.preventDefault();
  };
  const drop = (e: DragEvent) => {
    if (!e.dataTransfer?.types.includes("Files")) return;
    e.preventDefault();
    const files = Array.from(e.dataTransfer.files);
    if (files.length) take(files);
  };
  element.addEventListener("paste", paste);
  element.addEventListener("dragover", over);
  element.addEventListener("drop", drop);
  return () => {
    element.removeEventListener("paste", paste);
    element.removeEventListener("dragover", over);
    element.removeEventListener("drop", drop);
  };
}
