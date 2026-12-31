import { wallTime, zone } from "./zone";

// monthsBetween counts whole months as the calendar does, because they are not of one length.
function monthsBetween(from: Date, to: Date): number {
  const months = (to.getFullYear() - from.getFullYear()) * 12 + to.getMonth() - from.getMonth();
  const then = new Date(from);
  then.setMonth(from.getMonth() + months);
  return then > to ? months - 1 : months;
}

// relativeTime says how long ago something was ("just now", "2 minutes ago", "yesterday"), or how long it takes until
// something that is planned ("in 3 hours"). That is never more than what is left, and at the time itself it is up to the
// server. The caller says which of the two it is, because the clocks of the server and of this browser may differ.
export function relativeTime(iso: string, isPlanned = false): string {
  const then = new Date(iso);
  if (Number.isNaN(then.getTime())) return iso;
  const [from, to] = isPlanned ? [new Date(), then] : [then, new Date()];
  if (isPlanned && from >= to) return "any moment now";
  const minutes = Math.floor((to.getTime() - from.getTime()) / 60_000);
  if (minutes < 1) return isPlanned ? "in less than a minute" : "just now";
  const months = monthsBetween(from, to);
  const days = Math.floor(minutes / (24 * 60));
  const units = { year: Math.floor(months / 12), month: months, week: Math.floor(days / 7), day: days, hour: Math.floor(minutes / 60), minute: minutes };
  const least = isPlanned ? 2 : 1; // "in 1 hour" would be far from right for almost two
  const [unit, n] = Object.entries(units).find(([, n]) => n >= least) ?? ["minute", minutes];
  const length = count(n, unit);
  if (isPlanned) return `in ${length}`;
  return length === "1 day" ? "yesterday" : `${length} ago`;
}

// daysLeft is how long something in the future is away. Only in its first hour it says the full
// day, so that what was just deleted has all of its days.
export function daysLeft(iso: string): string {
  const days = (new Date(iso).getTime() - Date.now()) / 86_400_000;
  return days < 1 ? "less than a day" : count(Math.floor(days + 1 / 24), "day");
}

// quoted is a name in a question. A long one is cut off.
export const quoted = (name: string) => `“${name.length > 60 ? `${name.slice(0, 57).trimEnd()}…` : name}”`;

// andList joins words: "a, b, and 3 more". max is how many are written out.
export function andList(words: string[], max = words.length): string {
  const more = words.length - max;
  return new Intl.ListFormat("en").format(more > 0 ? [...words.slice(0, max), `${more} more`] : words);
}

// Dates are in English, as the whole admin is. A browser in another language says only whether hours are counted to 12.
const { locale, hourCycle } = new Intl.DateTimeFormat(undefined, { hour: "numeric" }).resolvedOptions();
const english = locale.startsWith("en") ? locale : "en-GB";

// "2026-03-14T07:00:00Z" -> "14 Mar 2026, 09:00".
export function formatDateTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString(english, {
    day: "numeric",
    month: "short",
    year: "numeric",
    hour: hourCycle?.startsWith("h1") ? "numeric" : "2-digit", // "9:00 AM", but "09:00"
    minute: "2-digit",
    hourCycle,
    timeZone: zone(),
  });
}

// "9:00", or "9:00 AM".
export const formatTime = (d: Date, timeZone: string | undefined) => d.toLocaleTimeString(english, { hour: "numeric", minute: "2-digit", hourCycle, timeZone });

// "2026-03-14T07:00:00Z" -> "Saturday, 14 March 2026 at 09:00".
export const formatMoment = (iso: string) => new Date(iso).toLocaleString(english, { dateStyle: "full", timeStyle: "short", hourCycle, timeZone: zone() });

// "today", "12 Dec", or "12 Dec 2025" of another year.
export function shortDay(iso: string): string {
  const [d, now] = [new Date(iso), new Date()];
  if (wallTime(d).slice(0, 10) === wallTime(now).slice(0, 10)) return "today";
  const year = wallTime(d).slice(0, 4) === wallTime(now).slice(0, 4) ? undefined : "numeric";
  return d.toLocaleDateString(english, { day: "numeric", month: "short", year, timeZone: zone() });
}

// "Sunday 27 December", or "Sunday, December 27".
export const formatDay = (d: Date) => d.toLocaleDateString(english, { weekday: "long", day: "numeric", month: "long", timeZone: zone() });

// "demo.ArticlePage" -> "Article page"; "root.RootPage" -> "Root page".
export function humanizeContentType(contentType: string): string {
  if (!contentType) return "";
  const name = contentType.includes(".") ? contentType.slice(contentType.lastIndexOf(".") + 1) : contentType;
  const spaced = name
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/([A-Z]+)([A-Z][a-z])/g, "$1 $2")
    .trim();
  const lower = spaced.toLowerCase();
  return lower.charAt(0).toUpperCase() + lower.slice(1);
}

// exactNumber reads a number. A whole one that JavaScript would round, such as the id of a post at X, becomes a bigint.
export function exactNumber(text: string): number | bigint {
  const n = Number(text);
  return Number.isSafeInteger(n) || !/^-?\d+$/.test(text) ? n : BigInt(text);
}

export function count(n: number, noun: string, nouns = `${noun}s`): string {
  return `${n} ${n === 1 ? noun : nouns}`;
}

// Initials for the sidebar avatar: "Ada Marsh" -> "AM", "admin@example.com" -> "AD".
export function initials(value: string): string {
  const name = value.includes("@") ? value.slice(0, value.indexOf("@")) : value;
  const parts = name.split(/[.\s_-]+/).filter(Boolean);
  const letters = parts.length > 1 ? parts[0][0] + parts[1][0] : name.slice(0, 2);
  return letters.toUpperCase();
}

const latin = (pairs: string) => Object.fromEntries(pairs.split(" ").map((pair) => pair.split(":")));
// What a slug makes of the letters that are more than an a to z with an accent.
const LETTERS: Record<string, string> = latin(
  "ß:ss æ:ae œ:oe ø:o ł:l đ:d ð:d þ:th ı:i " +
    "а:a б:b в:v г:g ґ:g д:d ђ:dj е:e ё:yo є:ye ж:zh з:z и:i і:i ї:yi й:y ј:j к:k л:l љ:lj м:m н:n њ:nj о:o п:p р:r " +
    "с:s т:t ћ:c у:u ў:u ф:f х:kh ц:ts ч:ch џ:dz ш:sh щ:shch ъ: ы:y ь: э:e ю:yu я:ya " +
    "α:a β:v γ:g δ:d ε:e ζ:z η:i θ:th ι:i κ:k λ:l μ:m ν:n ξ:x ο:o π:p ρ:r σ:s ς:s τ:t υ:y φ:f χ:ch ψ:ps ω:o"
);
const UKRAINIAN: Record<string, string> = { ...LETTERS, ...latin("г:h и:y") };

export const SVG = "image/svg+xml";
const TYPES: Record<string, string> = { webp: "WebP" };

// typesOf names the formats of files, such as "PNG, JPEG or WebP".
export function typesOf(formats: string[]): string {
  const names = formats.map((f) => TYPES[f] ?? f.toUpperCase());
  return names.length > 1 ? `${names.slice(0, -1).join(", ")} or ${names.at(-1)}` : names.join();
}

// Turns a title into a URL slug ("My First Page!" -> "my-first-page").
export function slugify(title: string): string {
  const text = title.toLowerCase();
  const letters = /[іїєґ]/.test(text) ? UKRAINIAN : LETTERS;
  const write = (c: string) => {
    const plain = c.normalize("NFKD").replace(/\p{M}/gu, "");
    return letters[c] ?? letters[plain] ?? plain;
  };
  return Array.from(text.normalize("NFC"), write)
    .join("")
    .replace(/['’]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

export function joinPath(parentUrl: string | undefined, slug: string): string {
  const base = (parentUrl ?? "/").replace(/\/+$/, "");
  if (!slug) return base === "" ? "/" : base;
  return `${base}/${slug}`;
}

// titleFromFile suggests a title for an upload, until the editor has typed one.
export function titleFromFile(title: string, file: File | null, before: File | null): string {
  const nameOf = (f: File | null) => f?.name.replace(/\.[^.]+$/, "") ?? "";
  return title.trim() && title !== nameOf(before) ? title : nameOf(file);
}

// extOf is the type of a stored file, from its address.
export const extOf = (url: string): string => /\.([^./]+)$/.exec(url.split("?")[0])?.[1].toUpperCase() ?? "File";

export function fileSize(bytes: number): string {
  if (!bytes) return "—";
  const units = ["B", "KB", "MB", "GB"];
  let n = bytes;
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n >= 10 || i === 0 ? Math.round(n) : n.toFixed(1)} ${units[i]}`;
}
