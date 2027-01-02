// Thin fetch wrapper for the GoTail admin JSON API (/admin/api/*).

import { fileSize } from "./format";
import type { FormerFile, MediaDocument, MediaImage } from "./types";

const BASE = "/admin/api";

export class ApiError extends Error {
  status: number;
  // The names of the refused fields, when the server gives them (Go: apiFieldError).
  fields: string[];
  asked: number; // when the request began
  trashed: number; // the entry in the trash bin of what is not there any more, for those who may restore it (Go: goneError)
  constructor(status: number, message: string, fields: string[] = [], asked = Date.now(), trashed = 0) {
    super(message);
    this.status = status;
    this.fields = fields;
    this.asked = asked;
    this.trashed = trashed;
  }
}

export const NO_ANSWER = "The server does not answer. Check your connection and try again."; // with the status 0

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
export const SIGNED_IN = "gotail:signed-in"; // an event on window, when the password was given
export const SIGNED_OUT = "Session expired — sign in again.";

let changedRights = () => {};
let wasRefused = false;

// onChangedRights sets what to do when the account may not do something, although the admin has offered it. The first change that is
// accepted after that calls it as well: the right may be back.
export const onChangedRights = (look: () => unknown) => void (changedRights = look);

// send throws an ApiError for every answer that is not a success.
async function send(path: string, init?: RequestInit, isWrite = !!init?.method && init.method !== "GET"): Promise<Response> {
  const asked = Date.now();
  const res = await fetch(BASE + path, { credentials: "same-origin", ...init }).catch((err) => {
    throw err instanceof TypeError ? new ApiError(0, NO_ANSWER) : err; // the other one is a request that was called off
  });
  const isRefused = res.status === 403 && path !== "/me";
  if (isRefused || (wasRefused && isWrite && res.ok)) {
    wasRefused = isRefused;
    changedRights();
  }
  if (res.ok) return res;
  // The session has expired. A 401 from /me or /login is for the caller to handle.
  if (res.status === 401 && path !== "/me" && !path.startsWith("/login")) {
    if (!signedOut(isWrite)) window.location.reload();
    throw new ApiError(401, SIGNED_OUT);
  }
  const body = parse(await res.text()) as { error?: unknown; fields?: unknown; trashed?: number } | null;
  const fields = Array.isArray(body?.fields) ? body.fields.map(String) : [];
  throw new ApiError(res.status, String(body?.error || noAnswer(res.status)), fields, asked, body?.trashed);
}

async function request<T>(method: string, path: string, body?: unknown, isWrite?: boolean, signal?: AbortSignal): Promise<T> {
  const json = body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
  const res = await send(path, { method, signal, ...json }, isWrite);
  return (res.status === 204 ? undefined : parse(await res.text())) as T;
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body),
  put: <T>(path: string, body?: unknown) => request<T>("PUT", path, body),
  // keep is a PUT that changes no record. Unless it answers a click, it is like a GET when the session has ended.
  keep: <T>(path: string, body: unknown, signal: AbortSignal, isClick: boolean) => request<T>("PUT", path, body, isClick, signal),
  del: <T>(path: string) => request<T>("DELETE", path),
};

// sendOnLeaving also arrives when the browser is closing the page. Nobody hears the answer.
export function sendOnLeaving(method: string, path: string, body: unknown) {
  void fetch(BASE + path, { method, body: JSON.stringify(body), headers: { "Content-Type": "application/json" }, keepalive: true }).catch(() => {});
}

let maxUpload = 0; // in bytes, 0 for no limit
export const setMaxUpload = (bytes: number) => void (maxUpload = bytes);

let uploads = 0; // on their way
window.addEventListener("beforeunload", (e) => uploads > 0 && e.preventDefault()); // a reload would stop them

// tooLarge is what the server would say about a file that is, or "".
export const tooLarge = (file: File) => (maxUpload > 0 && file.size > maxUpload ? `File is too large. The limit is ${fileSize(maxUpload)}.` : "");

async function upload<T>(path: string, file: File, texts: Record<string, string>): Promise<T> {
  // The server would stop reading it, and the browser would not get to see why.
  if (tooLarge(file)) throw new ApiError(413, tooLarge(file));
  const body = new FormData();
  body.append("file", file);
  for (const [name, text] of Object.entries(texts)) if (text) body.append(name, text);
  uploads++;
  try {
    return parse(await (await send(path, { method: "POST", body })).text()) as T;
  } finally {
    uploads--;
  }
}

export const uploadMedia = (file: File, title: string, altText = "") =>
  upload<{ image: MediaImage }>("/media/upload", file, { title, alt_text: altText });

export const uploadDocument = (file: File, title: string) => upload<{ document: MediaDocument }>("/documents/upload", file, { title });

// replaceFile gives the image or the document at path another file. The answer is that of a GET.
export const replaceFile = (path: string, file: File) => upload<{ former: FormerFile[] }>(`${path}/file`, file, {});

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
