import { useEffect, useRef } from "react";
import { usePathname, useRouter, useUnstableGlobalHref } from "expo-router";
import { useAuth } from "@/lib/auth";
import { needsSignIn, rememberPage, takePage } from "@/lib/sessionReturn";

/** Takes a signed-out person from a page that needs a sign-in to where they can, and back once signed in. */
export function SessionReturn() {
  const { accessToken, refreshToken, user, isLoading, endedUserId } = useAuth();
  const router = useRouter();
  const pathname = usePathname();
  const href = useUnstableGlobalHref();
  const signedOut = !isLoading && !accessToken && !refreshToken && !user;
  const wasSignedIn = useRef(false);
  const sawEnd = useRef(false);

  useEffect(() => {
    if (!signedOut) {
      wasSignedIn.current = !isLoading;
      sawEnd.current = false;
      return;
    }
    const justEnded = endedUserId !== null && !sawEnd.current;
    sawEnd.current = endedUserId !== null;
    // The tabs have views of their own for someone signed out, who may go on to open them.
    if (!needsSignIn(href) || (!justEnded && !pathname.startsWith("/trips/"))) return;
    // Someone who signed out here themselves leaves no page for whoever signs in next.
    if (endedUserId !== null || !wasSignedIn.current) rememberPage(href, endedUserId);
    router.replace("/");
  }, [signedOut, isLoading, endedUserId, href, pathname, router]);

  useEffect(() => {
    // A sign-in screen still has its own way home to take; every sign-in ends on "/".
    if (!accessToken || !user || pathname.startsWith("/auth/")) return;
    const page = takePage(user.id);
    if (page && pathname === "/") router.replace(page as never);
  }, [accessToken, user, pathname, router]);

  return null;
}
