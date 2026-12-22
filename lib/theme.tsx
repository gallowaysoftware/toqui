import { createContext, useContext, useState, useEffect, useCallback, useMemo } from "react";
import { useColorScheme, Platform } from "react-native";

export interface ThemeColors {
  surface: string;
  surfaceSecondary: string;
  surfaceTertiary: string;
  border: string;
  borderStrong: string;
  textPrimary: string;
  textSecondary: string;
  textTertiary: string;
  accent: string;
  accentHover: string;
  accentSoft: string;
  error: string;
  errorBg: string;
  success: string;
  successBg: string;
  userBubble: string;
  userBubbleText: string;
  assistantBubble: string;
  assistantBubbleText: string;
  assistantBubbleBorder: string;
  info: string;
  infoBg: string;
  infoBorder: string;
  warning: string;
  warningBg: string;
  warningBorder: string;
  inputBg: string;
  inputBorder: string;
  /** Text and icons on an accent fill. */
  onAccent: string;
  /** The strongest neutral fill, for the primary action on a neutral page. */
  inverse: string;
  onInverse: string;
  /** Travel legs and confirmed state. */
  teal: string;
  tealSoft: string;
  rail: string;
  railText: string;
  railMuted: string;
  railActive: string;
}

const lightColors: ThemeColors = {
  surface: "#ffffff",
  surfaceSecondary: "#f2f4f3",
  surfaceTertiary: "#e8ecea",
  border: "#dce2e0",
  borderStrong: "#b9c4c1",
  textPrimary: "#0e1b1a",
  textSecondary: "#51605e",
  textTertiary: "#5e6c6a",
  accent: "#c2371e",
  accentHover: "#a62d17",
  accentSoft: "#fbe9e4",
  error: "#b3261e",
  errorBg: "#fcedea",
  success: "#0b5d5a",
  successBg: "#e1efed",
  userBubble: "#0e1b1a",
  userBubbleText: "#ffffff",
  assistantBubble: "#ffffff",
  assistantBubbleText: "#0e1b1a",
  assistantBubbleBorder: "#dce2e0",
  info: "#1d4f91",
  infoBg: "#e6eef8",
  infoBorder: "#b9cde6",
  warning: "#8a5a00",
  warningBg: "#fff4d6",
  warningBorder: "#f0d58a",
  inputBg: "#ffffff",
  inputBorder: "#b9c4c1",
  onAccent: "#ffffff",
  inverse: "#0e1b1a",
  onInverse: "#ffffff",
  teal: "#0b5d5a",
  tealSoft: "#e1efed",
  rail: "#0e1b1a",
  railText: "#e9efed",
  railMuted: "#a9b8b5",
  railActive: "#1c2e2c",
};

const darkColors: ThemeColors = {
  surface: "#14201f",
  surfaceSecondary: "#0c1514",
  surfaceTertiary: "#1c2b29",
  border: "#24322f",
  borderStrong: "#334845",
  textPrimary: "#e9efed",
  textSecondary: "#9db0ac",
  textTertiary: "#8fa39f",
  accent: "#ff7a5c",
  accentHover: "#ff9479",
  accentSoft: "#2e1a15",
  error: "#ff8a80",
  errorBg: "#2e1715",
  success: "#5cc9bf",
  successBg: "#12302d",
  userBubble: "#2a4541",
  userBubbleText: "#e9efed",
  assistantBubble: "#14201f",
  assistantBubbleText: "#e9efed",
  assistantBubbleBorder: "#24322f",
  info: "#8ab8f0",
  infoBg: "#132238",
  infoBorder: "#1f3a5c",
  warning: "#f5c451",
  warningBg: "#2b2410",
  warningBorder: "#4d3f17",
  inputBg: "#14201f",
  inputBorder: "#334845",
  onAccent: "#0c1514",
  inverse: "#e9efed",
  onInverse: "#0c1514",
  teal: "#5cc9bf",
  tealSoft: "#12302d",
  rail: "#14201f",
  railText: "#e9efed",
  railMuted: "#9db0ac",
  railActive: "#1c2b29",
};

type ThemeMode = "light" | "dark" | "system";

interface ThemeContextValue {
  colors: ThemeColors;
  mode: ThemeMode;
  isDark: boolean;
  setMode: (mode: ThemeMode) => void;
}

const ThemeContext = createContext<ThemeContextValue>({
  colors: lightColors,
  mode: "system",
  isDark: false,
  setMode: () => {},
});

export function useTheme() {
  return useContext(ThemeContext);
}

const STORAGE_KEY = "toqui_theme";

async function loadPersistedMode(): Promise<ThemeMode | null> {
  if (Platform.OS === "web") {
    return (localStorage.getItem(STORAGE_KEY) as ThemeMode) ?? null;
  }
  const { getItemAsync } = await import("expo-secure-store");
  return (await getItemAsync(STORAGE_KEY)) as ThemeMode | null;
}

async function persistMode(mode: ThemeMode): Promise<void> {
  if (Platform.OS === "web") {
    localStorage.setItem(STORAGE_KEY, mode);
    return;
  }
  const { setItemAsync } = await import("expo-secure-store");
  await setItemAsync(STORAGE_KEY, mode);
}

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const systemScheme = useColorScheme();
  const [mode, setModeState] = useState<ThemeMode>("system");
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    loadPersistedMode().then((m) => {
      if (m) setModeState(m);
      setLoaded(true);
    });
  }, []);

  const setMode = useCallback((m: ThemeMode) => {
    setModeState(m);
    void persistMode(m);
  }, []);

  const isDark =
    mode === "dark" || (mode === "system" && systemScheme === "dark");
  const colors = isDark ? darkColors : lightColors;

  const value = useMemo(
    () => ({ colors, mode, isDark, setMode }),
    [colors, mode, isDark, setMode],
  );

  if (!loaded) return null;

  return (
    <ThemeContext.Provider value={value}>
      {children}
    </ThemeContext.Provider>
  );
}
