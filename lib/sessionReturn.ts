import { Platform } from "react-native";

const KEY = "toqui_session_return";

// The pages that need a sign-in; an invitation has its own signed-out view.
// Also what a stored path must look like to be followed: no host, no "//", no dots.
const SIGNED_IN_PAGE = /^\/(trips(?!\/invite\b)|companion|settings|onboarding)(\/[\w%-]+)*(\?[^\s\\]*)?$/;

// Web keeps it in sessionStorage because an OIDC or Google sign-in reloads the
// page; native signs in without leaving the app.
let held: string | null = null;

export const needsSignIn = (href: string) => SIGNED_IN_PAGE.test(href);

/** Keeps the page to go to after a sign-in by one person or, with no id, by anyone. */
export function rememberPage(href: string, userId: string | null): void {
  held = JSON.stringify({ href, userId });
  if (Platform.OS === "web") {
    try {
      sessionStorage.setItem(KEY, held);
    } catch {
      /* storage closed to the page: held still serves a sign-in without a reload */
    }
  }
}

/** The page to go to, once, unless it was kept for someone else. */
export function takePage(userId: string): string | null {
  let stored = held;
  held = null;
  if (Platform.OS === "web") {
    try {
      stored = sessionStorage.getItem(KEY) ?? stored;
      sessionStorage.removeItem(KEY);
    } catch {
      /* as above */
    }
  }
  if (!stored) return null;
  try {
    const page = JSON.parse(stored);
    const theirs = page.userId === userId || page.userId === null;
    return theirs && typeof page.href === "string" && needsSignIn(page.href)
      ? page.href
      : null;
  } catch {
    return null;
  }
}
