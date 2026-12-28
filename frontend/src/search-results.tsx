// How the search shows what it has found: images as pictures, and everything else as lines.

import type { ComponentProps, ReactNode } from "react";
import { Chip } from "@heroui/react";
import { FileIcon, ImageIcon, PagesIcon, SettingsIcon, SnippetIcon } from "./icons";
import type { MediaImage, PageRow } from "./types";
import { stateOf, Thumbnail } from "./ui";

export type SearchResult = {
  title: string;
  type_label: string;
  url: string; // a router path, without the /admin prefix
  snippet?: string;
  site?: string; // of a page, if there are several
  page?: PageRow;
  image?: MediaImage;
};

type Shown = { result: SearchResult; words: string[] } & ComponentProps<"div">;

const AROUND = `[.,;:!?()[\\]{}"'“”„‚‘’«»‹›]+`;
const around = new RegExp(`^${AROUND}|${AROUND}$`, "g");

// wordsOf takes a search apart as the server does (Go: lookup.Words).
export const wordsOf = (q: string) => q.split(/\s+/).map((word) => word.replace(around, "") || word).filter(Boolean);

// placesOf finds the words in a text. The search looks for words that begin with them.
function placesOf(words: string[], text: string): [from: number, to: number][] {
  if (words.length === 0) return [];
  const longestFirst = [...words].sort((a, b) => b.length - a.length).map((word) => word.replace(/[$()*+.?[\\\]^{|}]/g, "\\$&"));
  const found = text.matchAll(new RegExp(`(^|[^\\p{L}\\p{N}])(${longestFirst.join("|")})`, "giu"));
  return [...found].map((m) => [m.index + m[1].length, m.index + m[0].length]);
}

function Marked({ text, words }: { text: string; words: string[] }) {
  const parts: ReactNode[] = [];
  let end = 0;
  for (const [from, to] of placesOf(words, text)) {
    parts.push(
      text.slice(end, from),
      <mark key={from} className="rounded-[3px] bg-warning/25 px-px text-inherit">
        {text.slice(from, to)}
      </mark>
    );
    end = to;
  }
  return [...parts, text.slice(end)];
}

// excerptOf is a line with the words in it, unless the title has them all. In front of them is room for some letters.
function excerptOf({ title, snippet = "" }: SearchResult, words: string[], room: number) {
  const [first] = placesOf(words, snippet);
  if (!first || words.every((word) => placesOf([word], title).length > 0)) return "";
  const from = first[0] > room ? snippet.indexOf(" ", first[0] - room) + 1 : 0;
  return from > 0 && from <= first[0] ? `…${snippet.slice(from)}` : snippet;
}

// placeOf names the pages above a page. The front page is above all of them, so there is nothing to say about it.
const placeOf = ({ site, page }: SearchResult) => [site, ...(page?.location?.split(" › ").slice(1) ?? [])].filter(Boolean).join(" › ");

const ICONS = { pages: PagesIcon, media: ImageIcon, documents: FileIcon, snippets: SnippetIcon, settings: SettingsIcon };
const DOTS = { success: "bg-success", warning: "bg-warning", accent: "bg-accent", danger: "bg-danger" };

export const LINE = "flex scroll-mt-10 cursor-pointer items-center gap-3 rounded-xl px-3 py-2 aria-selected:bg-accent-soft aria-selected:ring-1 aria-selected:ring-focus aria-selected:ring-inset";
export const FACE = "grid size-10 shrink-0 place-items-center rounded-lg bg-surface-secondary text-muted";

// ResultLine has a dot for the state of a page on a phone, where a label would take the room of the title.
export function ResultLine({ result, words, isNarrow, ...option }: Shown & { isNarrow: boolean }) {
  const { title, type_label, url, page, image } = result;
  const Icon = ICONS[url.split("/")[1] as keyof typeof ICONS];
  const state = page && stateOf({ ...page, changed: page.has_unpublished_changes });
  const place = image ? `${image.width}×${image.height}` : placeOf(result), excerpt = excerptOf(result, words, isNarrow ? 16 : 34);
  const about = isNarrow && state ? [state.text, place || type_label] : [type_label, place];
  return (
    <div {...option} className={LINE}>
      {image ? <Thumbnail of={image} className="size-10 shrink-0 rounded-lg" /> : <span className={FACE}><Icon className="size-4.5" /></span>}
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm font-medium text-foreground">
          <Marked text={title || "Untitled"} words={words} />
        </span>
        <span className="flex items-center gap-1.5 text-xs text-muted">
          {isNarrow && state && <span className={`size-1.5 shrink-0 rounded-full ${DOTS[state.color]}`} />}
          <span className="truncate">{about.filter(Boolean).join(" · ")}</span>
        </span>
        {excerpt && (
          <span className="mt-0.5 block truncate text-xs text-muted">
            <Marked text={excerpt} words={words} />
          </span>
        )}
      </span>
      {!isNarrow && state && (
        <Chip color={state.color} variant="soft" size="sm" className="shrink-0">
          {state.text}
        </Chip>
      )}
    </div>
  );
}

export function ResultPicture({ result, words, ...option }: Shown) {
  return (
    <div {...option} title={result.image!.alt_text} className="scroll-mt-10 cursor-pointer overflow-hidden rounded-xl border border-border bg-surface aria-selected:border-focus aria-selected:ring-1 aria-selected:ring-focus">
      <Thumbnail of={result.image!} className="aspect-[4/3] w-full bg-surface-secondary" />
      <span className="block truncate px-2 py-1.5 text-xs font-medium">
        <Marked text={result.title} words={words} />
      </span>
    </div>
  );
}
