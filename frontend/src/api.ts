// Thin fetch wrapper for the GoTail admin JSON API (/admin/api/*).
// Same-origin requests carry the session cookie automatically.

import type { MediaDocument, MediaImage } from "./types";

const BASE = "/admin/api";

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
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
    const msg =
      data && typeof data === "object" && "error" in (data as Record<string, unknown>)
        ? String((data as Record<string, unknown>).error)
        : res.statusText;
    throw new ApiError(res.status, msg);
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
    const msg =
      data && typeof data === "object" && "error" in (data as Record<string, unknown>)
        ? String((data as Record<string, unknown>).error)
        : res.statusText;
    throw new ApiError(res.status, msg);
  }
  return data;
}
