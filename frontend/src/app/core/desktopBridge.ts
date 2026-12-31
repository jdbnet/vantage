import { isDesktopShell } from "./api";

type WailsCall = {
  ByName: (method: string, ...args: unknown[]) => Promise<unknown>;
};

function loadRuntime(): Promise<{ Call?: WailsCall }> {
  const specifier = "/wails/runtime.js";
  return import(specifier) as Promise<{ Call?: WailsCall }>;
}

/**
 * The window holds its native hooks back until the runtime has loaded, so this
 * happens at start-up and not with the first call, which may be much later.
 */
export function startDesktopRuntime(): void {
  if (isDesktopShell()) void loadRuntime().catch((e) => console.warn("desktop runtime", e));
}

async function callDesktop(method: string, ...args: unknown[]): Promise<unknown> {
  if (!isDesktopShell()) {
    throw new Error("desktop shell unavailable");
  }
  const runtime = await loadRuntime();
  if (!runtime.Call) {
    throw new Error("desktop shell unavailable");
  }
  return runtime.Call.ByName(`main.Desktop.${method}`, ...args);
}

export async function desktopSaveDownload(defaultFilename: string, apiPath: string): Promise<string> {
  const path = await callDesktop("SaveDownload", defaultFilename, apiPath);
  return typeof path === "string" ? path : "";
}

export async function desktopSaveFile(defaultFilename: string, data: number[]): Promise<string> {
  const path = await callDesktop("SaveFile", defaultFilename, data);
  return typeof path === "string" ? path : "";
}

export async function desktopReadClipboard(): Promise<string> {
  const text = await callDesktop("ReadClipboard");
  return typeof text === "string" ? text : "";
}

export async function desktopWriteClipboard(text: string): Promise<void> {
  await callDesktop("WriteClipboard", text);
}

export async function desktopOpenTunnel(port: number): Promise<void> {
  await callDesktop("OpenTunnel", port);
}

export async function desktopToggleFullscreen(): Promise<boolean> {
  return (await callDesktop("ToggleFullscreen")) === true;
}

export async function desktopWindowIsFullscreen(): Promise<boolean> {
  return (await callDesktop("WindowIsFullscreen")) === true;
}

export async function desktopPopoutSupported(): Promise<boolean> {
  if (!isDesktopShell()) return false;
  try {
    return (await callDesktop("PopoutSupported")) === true;
  } catch {
    return false;
  }
}
