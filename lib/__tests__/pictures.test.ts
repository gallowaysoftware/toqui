import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { pictureFromFile } from "../pictures";

const context = { fillRect: vi.fn(), drawImage: vi.fn(), fillStyle: "" };
const close = vi.fn();
let sizes: string[];

const opened = (width: number, height: number) =>
  vi.stubGlobal(
    "createImageBitmap",
    vi.fn(async () => ({ width, height, close })),
  );

beforeEach(() => {
  vi.clearAllMocks();
  sizes = [];
  const proto = HTMLCanvasElement.prototype;
  vi.spyOn(proto, "getContext").mockReturnValue(context as never);
  vi.spyOn(proto, "toBlob").mockImplementation(function (
    this: HTMLCanvasElement,
    done,
    type,
  ) {
    sizes.push(`${this.width}x${this.height} ${type}`);
    done({ arrayBuffer: async () => new Uint8Array([1, 2]).buffer } as Blob);
  });
  vi.spyOn(proto, "toDataURL").mockReturnValue("data:image/jpeg;base64,AA");
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const file = new File(["x"], "ticket.png", { type: "image/png" });

describe("pictureFromFile", () => {
  it.each([
    [1080, 2100, "1080x2100"],
    [4000, 3000, "2309x1732"],
    // A long screenshot keeps a width its text can be read at.
    [1080, 8000, "735x5443"],
    [300, 16000, "150x8000"],
  ])("sends %ix%i as a JPEG of %s", async (width, height, want) => {
    opened(width, height);
    const picture = await pictureFromFile(file);
    expect(sizes).toEqual([`${want} image/jpeg`]);
    expect(picture).toEqual({
      name: "ticket.png",
      data: new Uint8Array([1, 2]),
      preview: "data:image/jpeg;base64,AA",
    });
    expect(close).toHaveBeenCalledTimes(1);
    // Under the picture, for the see-through ones.
    expect(context.fillRect.mock.invocationCallOrder[0]).toBeLessThan(
      context.drawImage.mock.invocationCallOrder[0],
    );
  });

  it("rejects what the browser cannot open", async () => {
    vi.stubGlobal(
      "createImageBitmap",
      vi.fn().mockRejectedValue(new DOMException("bad")),
    );
    await expect(pictureFromFile(file)).rejects.toThrow();
  });
});
