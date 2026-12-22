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
  logout: () => Promise<void>;
  refreshTokens: () => Promise<string | null>;
  setTokensManually: (access: string, refresh: string) => Promise<void>;
}

const AuthContext = createContext<AuthState | null>(null);

export function useAuth(): AuthState {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used within AuthProvider");
  return ctx;
}

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [accessToken, setAccessToken] = useState<string | null>(null);
  const [refreshToken, setRefreshToken] = useState<string | null>(null);
  const [user, setUser] = useState<AuthUser | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const queryClient = useQueryClient();
  // Who the device's cached and saved travel data belongs to.
  const userIdRef = useRef<string | null>(null);

  // What the device holds of one person's travel: everything read this
  // session and every saved offline copy. Runs whenever that person stops
  // being the one signed in.
  const forgetTravelData = useCallback(async () => {
    queryClient.clear();
    await offlineStorage.clear();
  }, [queryClient]);

  const endSession = useCallback(async () => {
    userIdRef.current = null;
    setAccessToken(null);
    setRefreshToken(null);
    setUser(null);
    await Promise.all([
      tokenStorage.delete("toqui_access_token"),
      tokenStorage.delete("toqui_refresh_token"),
      tokenStorage.delete("toqui_user"),
      forgetTravelData(),
    ]);
  }, [forgetTravelData]);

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
      if (userJson) {
        try {
          const parsed = JSON.parse(userJson);
          userIdRef.current = parsed.id;
          setUser({
            id: parsed.id,
            email: parsed.email,
            name: parsed.name,
          });
        } catch { /* ignore corrupt data */ }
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
    async (res: { accessToken: string; refreshToken: string; user?: { id: string; email: string; name: string } | undefined }) => {
      // Signing in over a session that was never signed out of.
      if (res.user?.id !== userIdRef.current) await forgetTravelData();
      userIdRef.current = res.user?.id ?? null;
      setAccessToken(res.accessToken);
      setRefreshToken(res.refreshToken);
      if (res.user) {
        const u: AuthUser = {
          id: res.user.id,
          email: res.user.email,
          name: res.user.name,
        };
        setUser(u);
        await tokenStorage.set("toqui_user", JSON.stringify(u));
      }
      await tokenStorage.set("toqui_access_token", res.accessToken);
      await tokenStorage.set("toqui_refresh_token", res.refreshToken);
    },
    [forgetTravelData],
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

  const refreshTokens = useCallback(async (): Promise<string | null> => {
    const rt = await tokenStorage.get("toqui_refresh_token");
    if (!rt) return null;
    try {
      const transport = createConnectTransport({ baseUrl: getConfig().apiUrl });
      const client = createClient(AuthService, transport);
      const res = await client.refreshToken({ refreshToken: rt });
      setAccessToken(res.accessToken);
      setRefreshToken(res.refreshToken);
      // Sync the user snapshot from the refresh response so server-side
      // state propagates without requiring the user to sign back in.
      if (res.user) {
        const u: AuthUser = {
          id: res.user.id,
          email: res.user.email,
          name: res.user.name,
        };
        setUser(u);
        await tokenStorage.set("toqui_user", JSON.stringify(u));
      }
      await tokenStorage.set("toqui_access_token", res.accessToken);
      await tokenStorage.set("toqui_refresh_token", res.refreshToken);
      return res.accessToken;
    } catch (err) {
      console.error("Token refresh failed:", err);
      // Only the server refusing the token ends the session. A dropped
      // connection or a server fault says nothing about it, and signing out
      // would cost a traveller with patchy signal their saved trips.
      if (err instanceof ConnectError && err.code === Code.Unauthenticated) {
        await endSession();
      }
      return null;
    }
  }, [endSession]);

  const logout = endSession;

  const value = useMemo(
    () => ({
      accessToken,
      refreshToken,
      user,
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
