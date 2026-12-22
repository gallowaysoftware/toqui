import { authFetch } from "@/lib/authFetch";
import { getConfig } from "@/lib/config";
import { saveTextFile } from "@/lib/export/saveTextFile";

export const ACCOUNT_EXPORT_FILENAME = "toqui-data-export.json";

export async function downloadAccountExport(
  accessToken: string | null,
  refreshTokens: () => Promise<string | null>,
): Promise<void> {
  // No request id: given one, a server that keeps exports in a bucket redirects
  // there, and the web app's content policy blocks that origin. Without one the
  // server always answers with the export itself.
  const url = `${getConfig().apiUrl}/api/export/`;
  let res = await authFetch(url, accessToken);
  if (res.status === 401) {
    const fresh = await refreshTokens();
    if (fresh) res = await authFetch(url, fresh);
  }
  if (!res.ok) {
    throw new Error(`export download failed: ${res.status}`);
  }
  await saveTextFile(
    ACCOUNT_EXPORT_FILENAME,
    "application/json",
    await res.text(),
    "public.json",
  );
}
