import { Platform } from "react-native";
import AsyncStorage from "@react-native-async-storage/async-storage";

// A chat session's id is kept until sign-out so that leaving a chat and coming
// back resumes it. On web it also goes with the tab.
const PREFIX = "toqui_session_";
const keyFor = (tripId?: string) => `${PREFIX}${tripId ?? "companion"}`;

export async function getPersistedSessionId(tripId?: string): Promise<string> {
  if (Platform.OS === "web") return sessionStorage.getItem(keyFor(tripId)) ?? "";
  return (await AsyncStorage.getItem(keyFor(tripId))) ?? "";
}

export async function persistSessionId(tripId: string | undefined, id: string): Promise<void> {
  if (Platform.OS === "web") {
    sessionStorage.setItem(keyFor(tripId), id);
    return;
  }
  await AsyncStorage.setItem(keyFor(tripId), id);
}

/** The server refuses a session id from anyone but its owner, so the next person's messages would all fail under these. */
export async function forgetChatSessions(): Promise<void> {
  if (Platform.OS === "web") {
    Object.keys(sessionStorage)
      .filter((key) => key.startsWith(PREFIX))
      .forEach((key) => sessionStorage.removeItem(key));
    return;
  }
  const keys = await AsyncStorage.getAllKeys();
  await AsyncStorage.multiRemove(keys.filter((key) => key.startsWith(PREFIX)));
}
