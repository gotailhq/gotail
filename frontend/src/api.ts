// Thin fetch wrapper for the GoTail admin JSON API (/admin/api/*).

import { fileSize } from "./format";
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

// Said when the answer is not from the API, but for example the error page of a proxy.
const noAnswer = (status: number) => (status === 413 ? "This is too large for the server." : `The server did not answer properly (${status}). Try again in a moment.`);

function parse(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return null; // empty, or not from the API
  }
}

let signedOut = (_isWrite: boolean) => false;

// onSignedOut sets what to ask when the session has ended. After false the page loads again, by way of the sign-in screen.
export const onSignedOut = (ask: typeof signedOut) => void (signedOut = ask);

// send throws an ApiError for every answer that is not a success.
async function send(path: string, init?: RequestInit): Promise<Response> {
  const res = await fetch(BASE + path, { credentials: "same-origin", ...init });
  if (res.ok) return res;
  // The session has expired. A 401 from /me or /login is for the caller to handle.
  if (res.status === 401 && path !== "/me" && !path.startsWith("/login")) {
    if (!signedOut(!!init?.method && init.method !== "GET")) window.location.reload();
    throw new ApiError(401, "Session expired — sign in again.");
  }
  const body = parse(await res.text()) as { error?: unknown; fields?: unknown } | null;
  const fields = Array.isArray(body?.fields) ? body.fields.map(String) : [];
  throw new ApiError(res.status, String(body?.error || noAnswer(res.status)), fields);
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const json = body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  const res = await send(path, { method, ...json });
  return (res.status === 204 ? undefined : parse(await res.text())) as T;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body),
  put: <T>(path: string, body?: unknown) => request<T>("PUT", path, body),
  del: <T>(path: string) => request<T>("DELETE", path),
};

let maxUpload = 0; // in bytes, 0 for no limit
export const setMaxUpload = (bytes: number) => void (maxUpload = bytes);

async function upload<T>(path: string, file: File, texts: Record<string, string>): Promise<T> {
  // The server would stop reading it, and the browser would not get to see why.
  if (maxUpload > 0 && file.size > maxUpload) throw new ApiError(413, `File is too large. The limit is ${fileSize(maxUpload)}.`);
  const body = new FormData();
  body.append("file", file);
  for (const [name, text] of Object.entries(texts)) if (text) body.append(name, text);
  return parse(await (await send(path, { method: "POST", body })).text()) as T;
}

export const uploadMedia = (file: File, title: string, altText = "") =>
  upload<{ image: MediaImage }>("/media/upload", file, { title, alt_text: altText });

export const uploadDocument = (file: File, title: string) => upload<{ document: MediaDocument }>("/documents/upload", file, { title });

// download saves a file from the API. It uses fetch and not a plain link, so that a
// refusal becomes a readable error.
export async function download(path: string): Promise<void> {
  const res = await send(path);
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
