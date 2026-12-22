import { Platform } from "react-native";

// On the web a family is a download, so each one names what to draw in until it
// arrives. react-native-web expands "System" inside a list to the system UI stack.
const isWeb = Platform.OS === "web";
const sans = (family: string) => (isWeb ? `${family}, System` : family);
const mono = (family: string) => (isWeb ? `${family}, monospace` : family);

export const fonts = {
  body: sans("Inter_400Regular"),
  bodyItalic: sans("Inter_400Regular_Italic"),
  bodyMedium: sans("Inter_500Medium"),
  bodySemibold: sans("Inter_600SemiBold"),
  bodyBold: sans("Inter_700Bold"),
  displaySemibold: sans("SpaceGrotesk_600SemiBold"),
  display: sans("SpaceGrotesk_700Bold"),
  mono: mono("IBMPlexMono_400Regular"),
  monoMedium: mono("IBMPlexMono_500Medium"),
} as const;

export const space = {
  xs: 4,
  sm: 8,
  md: 12,
  lg: 16,
  xl: 24,
  xxl: 32,
  xxxl: 40,
} as const;

export const radius = { control: 10, row: 12, card: 16, pill: 999 } as const;

/** Viewport width from which the app shows the side rail instead of the bottom tabs. */
export const WIDE_BREAKPOINT = 900;

export const CONTENT_MAX_WIDTH = 1140;

/** The widest a column of running text gets: a conversation, an article. */
export const READING_WIDTH = 760;

export const RAIL_WIDTH = 232;
