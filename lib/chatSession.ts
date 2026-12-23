import { Platform } from "react-native";
import AsyncStorage from "@react-native-async-storage/async-storage";

// A chat session's id is kept so that leaving a chat and coming back resumes
// it: for the life of the tab on web, of the install on a phone. It is kept
// under the person it belongs to, because the server refuses a session id from
// anyone else: under the trip alone, the next person to sign in on the device
// would send the last person's id and have every message refused.
const keyFor = (userId: string, tripId?: string) =>
  `toqui_session_${userId}_${tripId ?? "companion"}`;

export async function getPersistedSessionId(
  userId: string | undefined,
  tripId?: string,
): Promise<string> {
  if (!userId) return "";
  if (Platform.OS === "web") return sessionStorage.getItem(keyFor(userId, tripId)) ?? "";
  return (await AsyncStorage.getItem(keyFor(userId, tripId))) ?? "";
}

export async function persistSessionId(
  userId: string | undefined,
  tripId: string | undefined,
  id: string,
): Promise<void> {
  if (!userId) return;
  if (Platform.OS === "web") {
    sessionStorage.setItem(keyFor(userId, tripId), id);
    return;
  }
  await AsyncStorage.setItem(keyFor(userId, tripId), id);
}
