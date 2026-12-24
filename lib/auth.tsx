import {
  createContext,
  useContext,
  useState,
  useCallback,
  useEffect,
  useMemo,
  useRef,
} from "react";
import { Platform } from "react-native";
import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { useQueryClient } from "@tanstack/react-query";
import { AuthService } from "@gen/toqui/v1/auth_pb";

import { getConfig } from "./config";
import { offlineStorage } from "./offline/offlineStorage";
import { PasskeyError, createPasskey, describeThisDevice, getPasskey } from "./passkeys";

// Token storage: SecureStore on native (Keychain/Keystore), localStorage on web.
// localStorage persists across browser sessions so users stay logged in between
// visits. The refresh token has a 30-day server-side expiry which bounds the
// persistence window. This is an acceptable tradeoff for a single-origin app
// with no third-party scripts — the XSS surface is minimal and the UX gain
// (not forcing re-login on every tab close) is significant.
const tokenStorage = {
  async get(key: string): Promise<string | null> {
    if (Platform.OS === "web") {
      return localStorage.getItem(key);
    }
    const { getItemAsync } = await import("expo-secure-store");
    return getItemAsync(key);
  },
  async set(key: string, value: string): Promise<void> {
    if (Platform.OS === "web") {
      localStorage.setItem(key, value);
      return;
    }
    const { setItemAsync } = await import("expo-secure-store");
    await setItemAsync(key, value);
  },
  async delete(key: string): Promise<void> {
    if (Platform.OS === "web") {
      localStorage.removeItem(key);
      return;
    }
    const { deleteItemAsync } = await import("expo-secure-store");
    await deleteItemAsync(key);
  },
};

const LOCK_WAIT_MS = 10_000;

export interface AuthUser {
  id: string;
  email: string;
  name: string;
}

interface AuthState {
  accessToken: string | null;
  refreshToken: string | null;
  isLoading: boolean;
  login: (googleAuthCode: string, redirectUri?: string) => Promise<void>;
  loginWithOIDC: (code: string, redirectUri: string, codeVerifier?: string) => Promise<void>;
  loginWithEmail: (email: string, password: string) => Promise<void>;
  registerWithEmail: (email: string, password: string, name: string) => Promise<void>;
  /** Signs in with whichever passkey the user picks; no email is asked for. */
  loginWithPasskey: () => Promise<void>;
  /** Creates an account whose only sign-in method is a new passkey. */
  registerWithPasskey: (email: string, name: string) => Promise<void>;
  user: AuthUser | null;
  /** Whose session ended without this tab asking for it, until the next sign-in; "" if unknown. */
  endedUserId: string | null;
  logout: () => Promise<void>;
  refreshTokens: () => Promise<string | null>;
  setTokensManually: (access: string, refresh: string) => Promise<void>;
}

const AuthContext = createContext<AuthState | null>(null);

function parseUser(json: string | null): AuthUser | null {
  if (!json) return null;
  try {
    const parsed = JSON.parse(json);
    return { id: parsed.id, email: parsed.email, name: parsed.name };
  } catch {
    return null;
  }
}

export function useAuth(): AuthState {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used within AuthProvider");
  return ctx;
}

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [accessToken, setAccessToken] = useState<string | null>(null);
  const [refreshToken, setRefreshToken] = useState<string | null>(null);
  const [user, setUser] = useState<AuthUser | null>(null);
  const [endedUserId, setEndedUserId] = useState<string | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const queryClient = useQueryClient();
  // Who the device's cached and saved travel data belongs to.
  const userIdRef = useRef<string | null>(null);
  // Moves on at every sign-in and sign-out: a renewal answered after one belongs to a session that is over.
  const sessionRef = useRef(0);
  const renewalRef = useRef<Promise<string | null> | null>(null);
  // The sign-in or sign-out still writing to the device, if any. A renewal
  // begun meanwhile waits for it, to read the token it leaves and not the one
  // it is replacing.
  const changeRef = useRef<Promise<unknown>>(Promise.resolve());
  // A renewal's new tokens on their way into storage. A sign-in or sign-out
  // waits for them: landing after its own writes, they would undo it.
  const renewalWriteRef = useRef<Promise<unknown>>(Promise.resolve());

  const changeSession = useCallback((change: () => Promise<void>) => {
    sessionRef.current += 1;
    const done = change();
    changeRef.current = done.catch(() => undefined);
    return done;
  }, []);

  // What the device holds of one person's travel: everything read this
  // session and every saved offline copy. Runs whenever that person stops
  // being the one signed in.
  const forgetTravelData = useCallback(async () => {
    queryClient.clear();
    await offlineStorage.clear();
  }, [queryClient]);

  const endSession = useCallback(
    () =>
      changeSession(async () => {
        userIdRef.current = null;
        setAccessToken(null);
        setRefreshToken(null);
        setUser(null);
        await Promise.all([
          forgetTravelData(),
          renewalWriteRef.current.then(() =>
            Promise.all([
              tokenStorage.delete("toqui_access_token"),
              tokenStorage.delete("toqui_refresh_token"),
              tokenStorage.delete("toqui_user"),
            ]),
          ),
        ]);
      }),
    [changeSession, forgetTravelData],
  );

  // Load persisted tokens on mount
  useEffect(() => {
    (async () => {
      const [at, rt, userJson] = await Promise.all([
        tokenStorage.get("toqui_access_token"),
        tokenStorage.get("toqui_refresh_token"),
        tokenStorage.get("toqui_user"),
      ]);
      if (at) setAccessToken(at);
      if (rt) setRefreshToken(rt);
      const stored = parseUser(userJson);
      if (stored) {
        userIdRef.current = stored.id;
        setUser(stored);
      }
      setIsLoading(false);
    })();
  }, []);

  const setTokensManually = useCallback(
    async (access: string, refresh: string) => {
      setAccessToken(access);
      setRefreshToken(refresh);
      await tokenStorage.set("toqui_access_token", access);
      await tokenStorage.set("toqui_refresh_token", refresh);
    },
    [],
  );

  // Shared persistence path for any login/register RPC response that
  // returns { accessToken, refreshToken, user? }. The three auth RPCs
  // (googleLogin, emailLogin, emailRegister) all share this shape.
  const applyAuthResponse = useCallback(
    (res: { accessToken: string; refreshToken: string; user?: { id: string; email: string; name: string } | undefined }) =>
      changeSession(async () => {
        // Signing in over a session that was never signed out of. The cache
        // is emptied and the token replaced in one step: a screen that read in
        // between would fill the emptied cache using the last person's token.
        const forgotten =
          res.user?.id !== userIdRef.current ? forgetTravelData() : undefined;
        userIdRef.current = res.user?.id ?? null;
        setEndedUserId(null);
        setAccessToken(res.accessToken);
        setRefreshToken(res.refreshToken);
        const u: AuthUser | null = res.user
          ? { id: res.user.id, email: res.user.email, name: res.user.name }
          : null;
        if (u) setUser(u);
        await Promise.all([forgotten, renewalWriteRef.current]);
        if (u) await tokenStorage.set("toqui_user", JSON.stringify(u));
        await tokenStorage.set("toqui_access_token", res.accessToken);
        await tokenStorage.set("toqui_refresh_token", res.refreshToken);
      }),
    [changeSession, forgetTravelData],
  );

  const login = useCallback(async (googleAuthCode: string, redirectUri?: string) => {
    const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
    const client = createClient(AuthService, transport);
    const res = await client.googleLogin({
      code: googleAuthCode,
      redirectUri: redirectUri ?? "",
    });
    await applyAuthResponse(res);
  }, [applyAuthResponse]);

  // Generic OIDC/SSO login. The client runs the authorization-code + PKCE
  // flow against the operator's IdP (see useOIDCAuth) and hands the resulting
  // code here; the backend exchanges + verifies the ID token. Same response
  // shape and persistence path as the Google flow.
  const loginWithOIDC = useCallback(async (code: string, redirectUri: string, codeVerifier?: string) => {
    const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
    const client = createClient(AuthService, transport);
    const res = await client.oIDCLogin({
      code,
      redirectUri,
      codeVerifier: codeVerifier ?? "",
    });
    await applyAuthResponse(res);
  }, [applyAuthResponse]);

  const loginWithEmail = useCallback(async (email: string, password: string) => {
    const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
    const client = createClient(AuthService, transport);
    const res = await client.emailLogin({ email, password });
    await applyAuthResponse(res);
  }, [applyAuthResponse]);

  const registerWithEmail = useCallback(
    async (email: string, password: string, name: string) => {
      const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
      const client = createClient(AuthService, transport);
      const res = await client.emailRegister({ email, password, name });
      await applyAuthResponse(res);
    },
    [applyAuthResponse],
  );

  const loginWithPasskey = useCallback(async () => {
    const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
    const client = createClient(AuthService, transport);
    const begin = await client.beginPasskeyLogin({});
    const credentialJson = await getPasskey(begin.optionsJson);
    const res = await client.finishPasskeyLogin({ ceremonyId: begin.ceremonyId, credentialJson });
    await applyAuthResponse(res);
  }, [applyAuthResponse]);

  const registerWithPasskey = useCallback(
    async (email: string, name: string) => {
      const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
      const client = createClient(AuthService, transport);
      const begin = await client.beginPasskeySignup({ email, name });
      const credentialJson = await createPasskey(begin.optionsJson);
      // Begin fails on the name or email, Finish on the passkey: callers word those differently.
      const res = await client
        .finishPasskeySignup({
          ceremonyId: begin.ceremonyId,
          credentialJson,
          passkeyName: describeThisDevice(),
        })
        .catch((err: unknown) => {
          throw new PasskeyError("rejected", err);
        });
      await applyAuthResponse(res);
    },
    [applyAuthResponse],
  );

  // The access token another tab has stored for this person since the refresh token was `known`, if any.
  const takeStored = useCallback(async (session: number, known: string | null): Promise<string | null> => {
    const rt = await tokenStorage.get("toqui_refresh_token");
    const at = await tokenStorage.get("toqui_access_token");
    const stored = parseUser(await tokenStorage.get("toqui_user"));
    if (sessionRef.current !== session || !rt || !at || rt === known || stored?.id !== userIdRef.current) return null;
    setAccessToken(at);
    setRefreshToken(rt);
    return at;
  }, []);

  const renewStored = useCallback(async (session: number, before: string | null): Promise<string | null> => {
    const renewed = await takeStored(session, before);
    if (renewed) return renewed;
    const rt = await tokenStorage.get("toqui_refresh_token");
    if (!rt || sessionRef.current !== session) return null;
    try {
      const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
      const client = createClient(AuthService, transport);
      const res = await client.refreshToken({ refreshToken: rt });
      // Signed out, or signed in again, while the server was answering: these tokens are nobody's now.
      if (sessionRef.current !== session) return null;
      // A tab that did not wait has stored a token since: this answer may be a spent one by now.
      const newer = await takeStored(session, rt);
      if (newer) return newer;
      if (sessionRef.current !== session) return null;
      // On web the stored token may be one another tab put there for someone
      // else. Forgotten and replaced in one step, as at a sign-in.
      const forgotten =
        res.user && res.user.id !== userIdRef.current ? forgetTravelData() : undefined;
      if (res.user) userIdRef.current = res.user.id;
      setAccessToken(res.accessToken);
      setRefreshToken(res.refreshToken);
      // Sync the user snapshot from the refresh response so server-side
      // state propagates without requiring the user to sign back in.
      const u: AuthUser | null = res.user
        ? { id: res.user.id, email: res.user.email, name: res.user.name }
        : null;
      if (u) setUser(u);
      await forgotten;
      if (sessionRef.current !== session) return null;
      const written = (async () => {
        if (u) await tokenStorage.set("toqui_user", JSON.stringify(u));
        await tokenStorage.set("toqui_access_token", res.accessToken);
        await tokenStorage.set("toqui_refresh_token", res.refreshToken);
      })();
      renewalWriteRef.current = written.catch(() => undefined);
      await written;
      // A sign-in or sign-out that came during the writes has replaced them since.
      return sessionRef.current === session ? res.accessToken : null;
    } catch (err) {
      console.error("Token refresh failed:", err);
      // Only the server refusing the token ends the session. A dropped
      // connection or a server fault says nothing about it, and signing out
      // would cost a traveller with patchy signal their saved trips.
      if (
        sessionRef.current === session &&
        err instanceof ConnectError &&
        err.code === Code.Unauthenticated
      ) {
        const ended = userIdRef.current ?? "";
        const done = endSession();
        setEndedUserId(ended);
        await done;
      }
      return null;
    }
  }, [endSession, forgetTravelData, takeStored]);

  const renew = useCallback(async (): Promise<string | null> => {
    // Before anything is awaited: a sign-out can land in any of the waits below.
    const session = sessionRef.current;
    await changeRef.current;
    const before = await tokenStorage.get("toqui_refresh_token");
    const run = () => renewStored(session, before);
    // Absent on native and on a page served over plain http.
    const locks = Platform.OS === "web" ? globalThis.navigator?.locks : undefined;
    if (!locks) return run();
    // A tab stuck on a dead connection must not hold up the others for good,
    // and the server lets two tabs renew at once.
    const wait = new AbortController();
    setTimeout(() => wait.abort(), LOCK_WAIT_MS);
    return locks
      .request("toqui_token_renewal", { signal: wait.signal }, run)
      .catch(run);
  }, [renewStored]);

  // The server takes each refresh token once, and treats a second use as theft
  // once a short window has passed, so callers that renew at the same moment
  // share one request.
  const refreshTokens = useCallback((): Promise<string | null> => {
    renewalRef.current ??= renew().finally(() => {
      renewalRef.current = null;
    });
    return renewalRef.current;
  }, [renew]);

  // Web only: every tab of the browser shares this storage, so a sign-out or
  // a sign-in in another tab changes who this one is signed in as.
  useEffect(() => {
    if (Platform.OS !== "web") return;
    const onStorage = (event: StorageEvent) => {
      if (event.storageArea !== localStorage) return;
      if (event.key === "toqui_access_token") setAccessToken(event.newValue);
      if (event.key === "toqui_refresh_token") setRefreshToken(event.newValue);
      // A null key is the whole storage being cleared.
      if (event.key !== "toqui_user" && event.key !== null) return;
      const next = event.key ? parseUser(event.newValue) : null;
      if ((next?.id ?? null) !== userIdRef.current) {
        sessionRef.current += 1;
        setEndedUserId(next ? null : userIdRef.current);
        userIdRef.current = next?.id ?? null;
        // The tokens held here are the last person's; the new ones follow in their own events.
        setAccessToken(null);
        setRefreshToken(null);
        void forgetTravelData();
      }
      setUser(next);
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, [forgetTravelData]);

  const logout = endSession;

  const value = useMemo(
    () => ({
      accessToken,
      refreshToken,
      user,
      endedUserId,
      isLoading,
      login,
      loginWithOIDC,
      loginWithEmail,
      registerWithEmail,
      loginWithPasskey,
      registerWithPasskey,
      logout,
      refreshTokens,
      setTokensManually,
    }),
    [
      accessToken,
      refreshToken,
      user,
      endedUserId,
      isLoading,
      login,
      loginWithOIDC,
      loginWithEmail,
      registerWithEmail,
      loginWithPasskey,
      registerWithPasskey,
      logout,
      refreshTokens,
      setTokensManually,
    ],
  );

  return (
    <AuthContext.Provider value={value}>
      {children}
    </AuthContext.Provider>
  );
}
