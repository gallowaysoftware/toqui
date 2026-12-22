import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { Platform } from "react-native";

const written: { parts: unknown[]; content: string }[] = [];
const mockShare = vi.fn();
vi.mock("expo-file-system", () => ({
  Paths: { cache: "cache-dir" },
  File: class {
    uri: string;
    constructor(
      private readonly dir: string,
      private readonly name: string,
    ) {
      this.uri = `file:///${dir}/${name}`;
    }
    write(content: string) {
      written.push({ parts: [this.dir, this.name], content });
    }
  },
}));
vi.mock("expo-sharing", () => ({
  shareAsync: (...args: unknown[]) => mockShare(...args),
}));

import { saveTextFile } from "@/lib/export/saveTextFile";

describe("saveTextFile in the apps", () => {
  const web = Platform.OS;
  beforeEach(() => {
    Platform.OS = "ios";
    written.length = 0;
    mockShare.mockReset();
  });
  afterEach(() => {
    Platform.OS = web;
  });

  it("writes the text to the cache and opens the share sheet on that file", async () => {
    await saveTextFile(
      "trip.ics",
      "text/calendar",
      "BEGIN:VCALENDAR",
      "com.apple.ical.ics",
    );
    expect(written).toEqual([
      { parts: ["cache-dir", "trip.ics"], content: "BEGIN:VCALENDAR" },
    ]);
    expect(mockShare).toHaveBeenCalledWith("file:///cache-dir/trip.ics", {
      mimeType: "text/calendar",
      UTI: "com.apple.ical.ics",
    });
  });
});

describe("saveTextFile on the web", () => {
  const createObjectURL = vi.fn((_: Blob) => "blob:made-up");
  const revokeObjectURL = vi.fn();
  let clicked: HTMLAnchorElement[] = [];

  beforeEach(() => {
    vi.useFakeTimers();
    clicked = [];
    vi.stubGlobal("URL", { createObjectURL, revokeObjectURL });
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      clicked.push(this);
    });
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("downloads the text under the given name, then cleans up", async () => {
    await saveTextFile("trip.ics", "text/calendar", "BEGIN:VCALENDAR");

    expect(clicked).toHaveLength(1);
    expect(clicked[0]!.download).toBe("trip.ics");
    expect(clicked[0]!.getAttribute("href")).toBe("blob:made-up");
    const blob = createObjectURL.mock.calls[0]![0];
    expect(blob.type).toBe("text/calendar;charset=utf-8");
    expect(await blob.text()).toBe("BEGIN:VCALENDAR");

    expect(revokeObjectURL).not.toHaveBeenCalled();
    vi.advanceTimersByTime(100);
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:made-up");
    expect(document.querySelector("a[download]")).toBeNull();
  });
});
