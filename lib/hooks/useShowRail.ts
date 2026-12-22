import { usePathname } from "expo-router";
import { useAuth } from "@/lib/auth";
import { useIsWide } from "@/lib/hooks/useIsWide";

// Signed-out and public pages stand alone, with no app navigation around them.
const HIDDEN_PREFIXES = ["/auth", "/onboarding", "/server-setup", "/shared"];

/** Whether the side rail is the navigation right now. The bottom tabs hide whenever this is true. */
export function useShowRail(): boolean {
  const isWide = useIsWide();
  const { accessToken } = useAuth();
  const pathname = usePathname();
  return (
    isWide &&
    !!accessToken &&
    !HIDDEN_PREFIXES.some((prefix) => pathname.startsWith(prefix))
  );
}

/** Screens framed by AuthShell bring a full-height panel, so the content cap must not box them in. */
export function isEdgeToEdge(pathname: string): boolean {
  return (
    pathname.startsWith("/auth/email-") ||
    pathname === "/onboarding" ||
    pathname === "/server-setup"
  );
}
