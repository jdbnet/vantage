import { apiFetch, isDesktopShell } from "./api";
import { desktopSaveDownload, desktopSaveFile } from "./desktopBridge";

function saveBlobInBrowser(blob: Blob, filename: string) {
  const href = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = href;
  a.download = filename;
  a.click();
  // Some browsers read the blob after click() returns.
  setTimeout(() => URL.revokeObjectURL(href), 60_000);
}

export async function saveBlobAsFile(blob: Blob, filename: string): Promise<void> {
  if (isDesktopShell()) {
    const data = Array.from(new Uint8Array(await blob.arrayBuffer()));
    await desktopSaveFile(filename, data);
    return;
  }
  saveBlobInBrowser(blob, filename);
}

// saveRemoteFile saves an /api download. The desktop app streams it to the
// chosen path. The browser downloads it through the page.
export async function saveRemoteFile(apiPath: string, filename: string): Promise<void> {
  if (isDesktopShell()) {
    await desktopSaveDownload(filename, apiPath);
    return;
  }
  // Check with a HEAD-sized request first so errors surface here, then let the
  // browser stream the file to disk rather than buffering it in the page.
  const probe = new AbortController();
  const res = await apiFetch(apiPath, { signal: probe.signal });
  if (!res.ok) {
    const text = await res.text();
    let message = text || res.statusText;
    try {
      message = (JSON.parse(text) as { error?: string }).error || message;
    } catch {
      /* not JSON */
    }
    throw new Error(message);
  }
  probe.abort();
  const a = document.createElement("a");
  a.href = apiPath;
  a.download = filename;
  a.click();
}
