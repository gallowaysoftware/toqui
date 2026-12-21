import { Platform } from "react-native";

/**
 * Browser half of the passkey ceremonies. The server sends WebAuthn options
 * as JSON with binary members base64url-encoded; these helpers decode them,
 * call navigator.credentials, and encode the answer the same way.
 *
 * The conversion is done by hand rather than with
 * PublicKeyCredential.parseCreationOptionsFromJSON / toJSON because password
 * manager extensions replace navigator.credentials and return credential
 * objects that lack toJSON.
 */

/** "rejected": the browser made the passkey but the server refused the Finish call; `cause` is the server's error. */
export type PasskeyFailure = "cancelled" | "alreadyRegistered" | "unsupported" | "failed" | "rejected";

export class PasskeyError extends Error {
  constructor(readonly reason: PasskeyFailure, cause?: unknown) {
    super(`passkey ${reason}`);
    this.name = "PasskeyError";
    this.cause = cause;
  }
}

export function passkeysSupported(): boolean {
  return (
    Platform.OS === "web" &&
    typeof window !== "undefined" &&
    typeof window.PublicKeyCredential === "function" &&
    typeof navigator !== "undefined" &&
    !!navigator.credentials
  );
}

export function decodeBase64Url(value: string): ArrayBuffer {
  const base64 = value.replace(/-/g, "+").replace(/_/g, "/");
  const padded = base64 + "=".repeat((4 - (base64.length % 4)) % 4);
  const binary = atob(padded);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes.buffer;
}

export function encodeBase64Url(buffer: ArrayBuffer | ArrayBufferView): string {
  const bytes =
    buffer instanceof ArrayBuffer
      ? new Uint8Array(buffer)
      : new Uint8Array(buffer.buffer, buffer.byteOffset, buffer.byteLength);
  let binary = "";
  for (let i = 0; i < bytes.length; i++) binary += String.fromCharCode(bytes[i]);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

interface DescriptorJSON {
  id: string;
  type: string;
  transports?: string[];
}

function decodeDescriptors(list: DescriptorJSON[] | undefined): PublicKeyCredentialDescriptor[] | undefined {
  return list?.map((d) => ({
    type: d.type as PublicKeyCredentialType,
    id: decodeBase64Url(d.id),
    ...(d.transports ? { transports: d.transports as AuthenticatorTransport[] } : {}),
  }));
}

function toFailure(err: unknown): PasskeyError {
  if (err instanceof PasskeyError) return err;
  const name = (err as { name?: string } | null)?.name;
  // NotAllowedError covers both "dismissed the prompt" and "timed out"; the
  // browser deliberately does not say which.
  if (name === "NotAllowedError" || name === "AbortError") return new PasskeyError("cancelled", err);
  if (name === "InvalidStateError") return new PasskeyError("alreadyRegistered", err);
  if (name === "NotSupportedError" || name === "SecurityError") return new PasskeyError("unsupported", err);
  return new PasskeyError("failed", err);
}

/** Creates a passkey from the server's creation options; resolves to the JSON for a Finish call. */
export async function createPasskey(optionsJson: string): Promise<string> {
  if (!passkeysSupported()) throw new PasskeyError("unsupported");
  try {
    const options = JSON.parse(optionsJson);
    const publicKey: PublicKeyCredentialCreationOptions = {
      ...options,
      challenge: decodeBase64Url(options.challenge),
      user: { ...options.user, id: decodeBase64Url(options.user.id) },
      excludeCredentials: decodeDescriptors(options.excludeCredentials),
    };
    const credential = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null;
    if (!credential) throw new PasskeyError("cancelled");
    const response = credential.response as AuthenticatorAttestationResponse;
    return JSON.stringify({
      id: credential.id,
      rawId: encodeBase64Url(credential.rawId),
      type: credential.type,
      authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
      clientExtensionResults: credential.getClientExtensionResults?.() ?? {},
      response: {
        clientDataJSON: encodeBase64Url(response.clientDataJSON),
        attestationObject: encodeBase64Url(response.attestationObject),
        transports: response.getTransports?.() ?? [],
      },
    });
  } catch (err) {
    throw toFailure(err);
  }
}

/** Asks for a passkey with the server's request options; resolves to the JSON for a Finish call. */
export async function getPasskey(optionsJson: string): Promise<string> {
  if (!passkeysSupported()) throw new PasskeyError("unsupported");
  try {
    const options = JSON.parse(optionsJson);
    const publicKey: PublicKeyCredentialRequestOptions = {
      ...options,
      challenge: decodeBase64Url(options.challenge),
      allowCredentials: decodeDescriptors(options.allowCredentials),
    };
    const credential = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null;
    if (!credential) throw new PasskeyError("cancelled");
    const response = credential.response as AuthenticatorAssertionResponse;
    return JSON.stringify({
      id: credential.id,
      rawId: encodeBase64Url(credential.rawId),
      type: credential.type,
      authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
      clientExtensionResults: credential.getClientExtensionResults?.() ?? {},
      response: {
        clientDataJSON: encodeBase64Url(response.clientDataJSON),
        authenticatorData: encodeBase64Url(response.authenticatorData),
        signature: encodeBase64Url(response.signature),
        userHandle: response.userHandle ? encodeBase64Url(response.userHandle) : undefined,
      },
    });
  } catch (err) {
    throw toFailure(err);
  }
}

/** A default label for a new passkey, e.g. "Chrome on Linux". The user sees it in Settings. */
export function describeThisDevice(): string {
  if (typeof navigator === "undefined") return "";
  const ua = navigator.userAgent ?? "";
  const browser = /Edg\//.test(ua)
    ? "Edge"
    : /Firefox\//.test(ua)
      ? "Firefox"
      : /Chrome\//.test(ua)
        ? "Chrome"
        : /Safari\//.test(ua)
          ? "Safari"
          : "";
  const system = /iPhone|iPad|iPod/.test(ua)
    ? "iOS"
    : /Android/.test(ua)
      ? "Android"
      : /Mac OS X|Macintosh/.test(ua)
        ? "macOS"
        : /Windows/.test(ua)
          ? "Windows"
          : /Linux|X11|CrOS/.test(ua)
            ? "Linux"
            : "";
  if (browser && system) return `${browser} on ${system}`;
  return browser || system;
}
