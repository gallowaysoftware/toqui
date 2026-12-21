import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import {
  PasskeyError,
  createPasskey,
  decodeBase64Url,
  describeThisDevice,
  encodeBase64Url,
  getPasskey,
  passkeysSupported,
} from "@/lib/passkeys";

const bytes = (...values: number[]) => new Uint8Array(values).buffer;

const create = vi.fn();
const get = vi.fn();

function installWebAuthn() {
  vi.stubGlobal("PublicKeyCredential", function PublicKeyCredential() {});
  Object.defineProperty(navigator, "credentials", { value: { create, get }, configurable: true });
}

beforeEach(() => {
  create.mockReset();
  get.mockReset();
  installWebAuthn();
});

afterEach(() => {
  vi.unstubAllGlobals();
  Object.defineProperty(navigator, "credentials", { value: undefined, configurable: true });
});

describe("base64url", () => {
  it("round-trips bytes that need both url-safe characters and padding", () => {
    const raw = bytes(0xfb, 0xff, 0xfe, 0x00, 0x01);
    const encoded = encodeBase64Url(raw);
    expect(encoded).toBe("-__-AAE");
    expect(new Uint8Array(decodeBase64Url(encoded))).toEqual(new Uint8Array(raw));
  });

  it("encodes a view over part of a larger buffer, not the whole buffer", () => {
    const view = new Uint8Array(bytes(9, 9, 1, 2, 3, 9), 2, 3);
    expect(encodeBase64Url(view)).toBe(encodeBase64Url(bytes(1, 2, 3)));
  });
});

describe("passkeysSupported", () => {
  it("is true when the browser exposes WebAuthn", () => {
    expect(passkeysSupported()).toBe(true);
  });

  it("is false without PublicKeyCredential", () => {
    vi.stubGlobal("PublicKeyCredential", undefined);
    expect(passkeysSupported()).toBe(false);
  });
});

describe("createPasskey", () => {
  const options = JSON.stringify({
    rp: { id: "toqui.test", name: "Toqui" },
    user: { id: encodeBase64Url(bytes(1, 2, 3, 4)), name: "a@b.c", displayName: "A" },
    challenge: encodeBase64Url(bytes(250, 251, 252)),
    pubKeyCredParams: [{ type: "public-key", alg: -7 }],
    authenticatorSelection: { residentKey: "required", userVerification: "required" },
    excludeCredentials: [{ type: "public-key", id: encodeBase64Url(bytes(7, 7)), transports: ["internal"] }],
  });

  it("hands the browser binary options and returns the answer as base64url JSON", async () => {
    create.mockResolvedValueOnce({
      id: "Y3JlZA",
      rawId: bytes(99, 114, 101, 100),
      type: "public-key",
      authenticatorAttachment: "platform",
      // A password-manager credential: no toJSON, no getClientExtensionResults.
      response: {
        clientDataJSON: bytes(1),
        attestationObject: bytes(2, 3),
        getTransports: () => ["internal", "hybrid"],
      },
    });

    const result = JSON.parse(await createPasskey(options));

    const publicKey = create.mock.calls[0][0].publicKey;
    expect(new Uint8Array(publicKey.challenge)).toEqual(new Uint8Array(bytes(250, 251, 252)));
    expect(new Uint8Array(publicKey.user.id)).toEqual(new Uint8Array(bytes(1, 2, 3, 4)));
    expect(new Uint8Array(publicKey.excludeCredentials[0].id)).toEqual(new Uint8Array(bytes(7, 7)));
    expect(publicKey.excludeCredentials[0].transports).toEqual(["internal"]);
    expect(publicKey.authenticatorSelection).toEqual({ residentKey: "required", userVerification: "required" });

    expect(result).toEqual({
      id: "Y3JlZA",
      rawId: "Y3JlZA",
      type: "public-key",
      authenticatorAttachment: "platform",
      clientExtensionResults: {},
      response: {
        clientDataJSON: encodeBase64Url(bytes(1)),
        attestationObject: encodeBase64Url(bytes(2, 3)),
        transports: ["internal", "hybrid"],
      },
    });
  });

  it.each([
    ["NotAllowedError", "cancelled"],
    ["AbortError", "cancelled"],
    ["InvalidStateError", "alreadyRegistered"],
    ["SecurityError", "unsupported"],
    ["UnknownError", "failed"],
  ])("maps %s to %s", async (name, reason) => {
    create.mockRejectedValueOnce(Object.assign(new Error("x"), { name }));
    await expect(createPasskey(options)).rejects.toMatchObject({ name: "PasskeyError", reason });
  });

  it("treats a null credential as a cancelled prompt", async () => {
    create.mockResolvedValueOnce(null);
    await expect(createPasskey(options)).rejects.toMatchObject({ reason: "cancelled" });
  });

  it("reports unsupported without calling the browser when WebAuthn is missing", async () => {
    vi.stubGlobal("PublicKeyCredential", undefined);
    await expect(createPasskey(options)).rejects.toBeInstanceOf(PasskeyError);
    expect(create).not.toHaveBeenCalled();
  });
});

describe("getPasskey", () => {
  it("omits allowCredentials for a sign-in that names no account and encodes the assertion", async () => {
    get.mockResolvedValueOnce({
      id: "Y3JlZA",
      rawId: bytes(99, 114, 101, 100),
      type: "public-key",
      authenticatorAttachment: null,
      getClientExtensionResults: () => ({ appid: false }),
      response: {
        clientDataJSON: bytes(1),
        authenticatorData: bytes(2),
        signature: bytes(3),
        userHandle: bytes(4, 5),
      },
    });

    const result = JSON.parse(
      await getPasskey(JSON.stringify({ challenge: encodeBase64Url(bytes(8, 9)), rpId: "toqui.test", userVerification: "required" })),
    );

    const publicKey = get.mock.calls[0][0].publicKey;
    expect(new Uint8Array(publicKey.challenge)).toEqual(new Uint8Array(bytes(8, 9)));
    expect(publicKey.allowCredentials).toBeUndefined();
    expect(publicKey.rpId).toBe("toqui.test");
    expect(result.response).toEqual({
      clientDataJSON: encodeBase64Url(bytes(1)),
      authenticatorData: encodeBase64Url(bytes(2)),
      signature: encodeBase64Url(bytes(3)),
      userHandle: encodeBase64Url(bytes(4, 5)),
    });
    expect(result.clientExtensionResults).toEqual({ appid: false });
    expect("authenticatorAttachment" in result).toBe(false);
  });
});

describe("describeThisDevice", () => {
  it.each([
    ["Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36", "Chrome on Linux"],
    ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0", "Edge on Windows"],
    ["Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 Mobile/15E148 Safari/604.1", "Safari on iOS"],
    ["Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:140.0) Gecko/20100101 Firefox/140.0", "Firefox on macOS"],
    ["Mozilla/5.0 (Linux; Android 16; Pixel 10) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36", "Chrome on Android"],
    ["curl/8.0", ""],
  ])("%s", (ua, want) => {
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue(ua);
    expect(describeThisDevice()).toBe(want);
  });
});
