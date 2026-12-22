import { useWindowDimensions } from "react-native";
import { WIDE_BREAKPOINT } from "@/lib/design";

/** Whether the window is at least `breakpoint` wide; by default, wide enough for the side rail. */
export function useIsWide(breakpoint: number = WIDE_BREAKPOINT): boolean {
  return useWindowDimensions().width >= breakpoint;
}
