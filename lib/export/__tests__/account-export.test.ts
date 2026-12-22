import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";

const mockSave = vi.fn();
vi.mock("@/lib/export/saveTextFile", () => ({
  saveTextFile: (...args: unknown[]) => mockSave(...args),
}));
vi.mock("@/lib/config", () => ({
  getConfig: () => ({ apiUrl: "https://api.example.test" }),
}));

import { downloadAccountExport } from "@/lib/export/account-export";

const fetchMock = vi.fn();
const refresh = vi.fn();
const ok = {
  ok: true,
  status: 200,
  text: () => Promise.resolve('{"trips":[]}'),
};
const tokenOf = (call: number) =>
  fetchMock.mock.calls[call]![1].headers.Authorization;

beforeEach(() => {
  vi.clearAllMocks();
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

describe("downloadAccountExport", () => {
  it("fetches the export as the signed-in user and saves it as a JSON file", async () => {
    fetchMock.mockResolvedValueOnce(ok);
    await downloadAccountExport("token-1", refresh);

    expect(fetchMock.mock.calls[0]![0]).toBe(
      "https://api.example.test/api/export/",
    );
    expect(tokenOf(0)).toBe("Bearer token-1");
    expect(refresh).not.toHaveBeenCalled();
    expect(mockSave).toHaveBeenCalledWith(
      "toqui-data-export.json",
      "application/json",
      '{"trips":[]}',
      "public.json",
    );
  });

  it("refreshes an expired sign-in once and tries again with the new one", async () => {
    fetchMock
      .mockResolvedValueOnce({ ok: false, status: 401 })
      .mockResolvedValueOnce(ok);
    refresh.mockResolvedValueOnce("token-2");
    await downloadAccountExport("expired", refresh);

    expect(refresh).toHaveBeenCalledTimes(1);
    expect(tokenOf(1)).toBe("Bearer token-2");
    expect(mockSave).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["the sign-in cannot be refreshed", null, 1],
    ["the new sign-in is refused too", "token-2", 2],
  ])("saves nothing when %s", async (_, fresh, requests) => {
    fetchMock.mockResolvedValue({ ok: false, status: 401 });
    refresh.mockResolvedValueOnce(fresh);
    await expect(downloadAccountExport("expired", refresh)).rejects.toThrow(
      "401",
    );
    expect(fetchMock).toHaveBeenCalledTimes(requests);
    expect(mockSave).not.toHaveBeenCalled();
  });

  it("saves nothing, and leaves the sign-in alone, when the server fails", async () => {
    fetchMock.mockResolvedValueOnce({ ok: false, status: 500 });
    await expect(downloadAccountExport("token-1", refresh)).rejects.toThrow(
      "500",
    );
    expect(refresh).not.toHaveBeenCalled();
    expect(mockSave).not.toHaveBeenCalled();
  });
});
