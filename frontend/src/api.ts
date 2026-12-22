// Thin fetch wrapper for the GoTail admin JSON API (/admin/api/*).

import type { MediaDocument, MediaImage } from "./types";

const BASE = "/admin/api";

export class ApiError extends Error {
  status: number;
  // The names of the refused fields, when the server gives them (Go: apiFieldError).
  fields: string[];
  constructor(status: number, message: string, fields: string[] = []) {
    super(message);
    this.status = status;
    this.fields = fields;
  }
}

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
  // The session has expired. A 401 from /me or /login is for the caller to handle.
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
      // non-JSON body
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

export async function uploadMedia(file: File, title: string, altText = ""): Promise<{ image: MediaImage }> {
  const fd = new FormData();
  fd.append("file", file);
  if (title) fd.append("title", title);
  if (altText) fd.append("alt_text", altText);
  return (await uploadMultipart("/media/upload", fd)) as { image: MediaImage };
}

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
      // non-JSON body
    }
  }
  if (!res.ok) {
    const [msg, fields] = errorParts(data, res.statusText);
    throw new ApiError(res.status, msg, fields);
  }
  return data;
}

// download saves a file from the API. It uses fetch and not a plain link, so that a
// refusal becomes a readable error.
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
