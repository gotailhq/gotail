// Thin fetch wrapper for the GoTail admin JSON API (/admin/api/*).
// Same-origin requests carry the session cookie automatically.

import type { MediaDocument, MediaImage } from "./types";

const BASE = "/admin/api";

export class ApiError extends Error {
  status: number;
  // Field names the server blamed, when it said which ones (apiFieldError in the
  // Go admin). Empty when the refusal is about the request as a whole. The page
  // editor uses them to open the tab a field lives in.
  fields: string[];
  constructor(status: number, message: string, fields: string[] = []) {
    super(message);
    this.status = status;
    this.fields = fields;
  }
}

// errorParts reads the message and the blamed fields out of an error body.
function errorParts(data: unknown, fallback: string): [string, string[]] {
  if (!data || typeof data !== "object") return [fallback, []];
  const body = data as Record<string, unknown>;
  const message = "error" in body ? String(body.error) : fallback;
  const fields = Array.isArray(body.fields) ? body.fields.map(String) : [];
  return [message, fields];
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(BASE + path, {
    method,
    credentials: "same-origin",
    headers: body !== undefined ? { "Content-Type": "application/json" } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  // Session expired mid-use: bounce to the login screen (the SPA is served
  // under /admin/). Skipped for /me and /login — RequireAuth handles those.
  if (res.status === 401 && path !== "/me" && !path.startsWith("/login")) {
    window.location.assign("/admin/login");
    throw new ApiError(401, "Session expired — sign in again.");
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      // non-JSON body (should not happen from this API)
    }
  }
  if (!res.ok) {
    const [msg, fields] = errorParts(data, res.statusText);
    throw new ApiError(res.status, msg, fields);
  }
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body),
  put: <T>(path: string, body?: unknown) => request<T>("PUT", path, body),
  del: <T>(path: string) => request<T>("DELETE", path),
};

// Multipart upload for the media library (fields: file, optional title,
// optional alt_text). Resolves with the stored record so callers can select
// the new item immediately.
export async function uploadMedia(file: File, title: string, altText = ""): Promise<{ image: MediaImage }> {
  const fd = new FormData();
  fd.append("file", file);
  if (title) fd.append("title", title);
  if (altText) fd.append("alt_text", altText);
  return (await uploadMultipart("/media/upload", fd)) as { image: MediaImage };
}

// Multipart upload for the document library (fields: file, optional title).
export async function uploadDocument(file: File, title: string): Promise<{ document: MediaDocument }> {
  const fd = new FormData();
  fd.append("file", file);
  if (title) fd.append("title", title);
  return (await uploadMultipart("/documents/upload", fd)) as { document: MediaDocument };
}

async function uploadMultipart(path: string, fd: FormData): Promise<unknown> {
  const res = await fetch(BASE + path, {
    method: "POST",
    credentials: "same-origin",
    body: fd,
  });
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      // ignore
    }
  }
  if (!res.ok) {
    const [msg, fields] = errorParts(data, res.statusText);
    throw new ApiError(res.status, msg, fields);
  }
  return data;
}

// download fetches a file from the API and hands it to the browser as a
// download. It goes through fetch (not a plain link) so the session cookie is
// sent and a refusal arrives as a readable error instead of an empty file; the
// filename is taken from the response's Content-Disposition, so the server owns
// the naming.
export async function download(path: string): Promise<void> {
  const res = await fetch(BASE + path, { credentials: "same-origin" });
  if (!res.ok) {
    let msg = res.statusText;
    try {
      const data = JSON.parse(await res.text()) as { error?: string };
      if (data.error) msg = data.error;
    } catch {
      // non-JSON body: keep the status text
    }
    throw new ApiError(res.status, msg);
  }
  const disposition = res.headers.get("Content-Disposition") ?? "";
  const match = /filename="?([^";]+)"?/.exec(disposition);
  const name = match?.[1] ?? "download";
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
