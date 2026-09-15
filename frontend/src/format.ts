// Display formatting helpers shared by the admin screens.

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

// Server timestamps are UTC without a zone marker; make them unambiguous.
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

// Initials for the sidebar avatar: "admin@example.com" -> "AD".
export function initials(value: string): string {
  const name = value.includes("@") ? value.slice(0, value.indexOf("@")) : value;
  const parts = name.split(/[.\s_-]+/).filter(Boolean);
  const letters = parts.length > 1 ? parts[0][0] + parts[1][0] : name.slice(0, 2);
  return letters.toUpperCase();
}

// Turns a title into a URL slug ("My First Page!" -> "my-first-page").
export function slugify(value: string): string {
  return value
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

// Joins a parent URL and a child slug into a public path.
export function joinPath(parentUrl: string | undefined, slug: string): string {
  const base = (parentUrl ?? "/").replace(/\/+$/, "");
  if (!slug) return base === "" ? "/" : base;
  return `${base}/${slug}`;
}

// Singularizes the last word of a plural snippet type name for action
// labels ("Add Author", not "Add Authors"). Handles common English plurals;
// anything unrecognized is left untouched.
export function singularName(name: string): string {
  const words = name.split(/\s+/);
  const last = words[words.length - 1];
  let sing: string | null = null;
  if (last.endsWith("ies") && last.length > 3) sing = last.slice(0, -3) + "y";
  else if (last.endsWith("es") && last.length > 3) sing = last.slice(0, -2);
  else if (last.endsWith("s") && last.length > 3) sing = last.slice(0, -1);
  if (!sing) return name;
  words[words.length - 1] = sing;
  return words.join(" ");
}

// Human file size from a byte count.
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
