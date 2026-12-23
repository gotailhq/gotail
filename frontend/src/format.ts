// Relative time for feeds and lists ("2 minutes ago", "yesterday", …).
export function timeAgo(iso: string): string {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return iso;
  const min = Math.floor((Date.now() - then) / 60000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} minute${min === 1 ? "" : "s"} ago`;
  const hrs = Math.floor(min / 60);
  if (hrs < 24) return `${hrs} hour${hrs === 1 ? "" : "s"} ago`;
  const days = Math.floor(hrs / 24);
  if (days === 1) return "yesterday";
  if (days < 7) return `${days} days ago`;
  return new Date(then).toLocaleDateString();
}

// "2026-03-14T09:00:00Z" -> "14 Mar 2026, 09:00" (locale-aware, browser time).
export function formatDateTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString(undefined, {
    day: "numeric",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

// Adds the Z that marks a time as UTC, when the zone is missing.
export function parseServerTime(iso: string): string {
  if (!iso) return "";
  return /[zZ]|[+-]\d{2}:?\d{2}$/.test(iso) ? iso : iso + "Z";
}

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

// asText is a stored value the way a person reads it.
export function asText(value: unknown): string {
  if (value === null || value === undefined) return "";
  if (typeof value === "boolean") return value ? "Yes" : "No";
  return typeof value === "string" ? value : JSON.stringify(value);
}

// excerpts cuts two long texts to the part where they start to differ.
export function excerpts(before: string, after: string, length = 160): [string, string] {
  let same = 0;
  while (same < before.length && before[same] === after[same]) same++;
  const start = Math.max(before.length, after.length) > length ? Math.max(0, same - 40) : 0;
  const cut = (text: string) => (start ? "…" : "") + text.slice(start, start + length) + (text.length > start + length ? "…" : "");
  return [cut(before), cut(after)];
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

export function extOf(url: string): string {
  const i = url.lastIndexOf(".");
  return i > 0 ? url.slice(i + 1).toUpperCase() : "";
}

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
