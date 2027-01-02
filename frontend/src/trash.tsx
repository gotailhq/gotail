// What a deletion says before and after it, and the way to the trash. The screen of the trash is pages/trash.tsx.

import type { ReactNode } from "react";
import { api, ApiError } from "./api";
import { PERM, useAuth, useCan } from "./auth";
import { ButtonLink } from "./buttons";
import { andList, count, formatDateTime, quoted } from "./format";
import { reasonOf } from "./hooks";
import { TrashIcon } from "./icons";
import { invalidateApi } from "./query";
import { router } from "./router";
import { toast } from "./toast";
import { lossOf } from "./uses";

// What the server answers to a deletion, unless the thing is gone for good.
export type Trashed = { trashed: number } | undefined;

export const questionOf = (name: string, more = "") => `Delete ${quoted(name)}${more}?`;

// What the API has to be asked again when pages have gone or come back, or are online or offline now: also who waits for a review, where
// redirects lead, and what the front pages of the sites are called.
export const PAGE_LISTS = ["/pages", "/reviews", "/redirects", "/sites"];
export const ALL_LISTS = [...PAGE_LISTS, "/media", "/documents", "/snippets"]; // of everything that can be in the trash bin

// AfterDeletion is what one reads below that. children says what else changes. isForGood is for what never goes to the trash bin.
export function AfterDeletion({ it = "it", isForGood, children }: { it?: string; isForGood?: boolean; children?: ReactNode }) {
  const { trashDays } = useAuth();
  return (
    <>
      {children} {trashDays && !isForGood ? `You can restore ${it} from the trash bin.` : "You can't undo this."}
    </>
  );
}

// deletionOf is that text for one record, whose path in the API it takes.
export const deletionOf = (kind: Parameters<typeof lossOf>[0], path: string, isForGood = false) => async () => (
  <AfterDeletion isForGood={isForGood}>{await lossOf(kind, `${path}/uses`)}</AfterDeletion>
);

// toastDeleted offers to undo a deletion, if its things are in the trash. shows are the lists that they are in.
export function toastDeleted(text: string, things: ({ trashed?: number; title?: string } | undefined)[], ...shows: string[]) {
  const entries = things.flatMap((t) => (t?.trashed ? [{ id: t.trashed, title: t.title || "(untitled)" }] : []));
  toast("ok", text, { action: entries.length > 0 ? { label: "Undo", run: () => void undo(entries, shows) } : undefined });
}

// undo brings things back from the trash bin, and says what has come of it.
export async function undo(entries: { id: number; title: string }[], shows: string[]) {
  const back: Restored[] = [];
  const missing: string[] = [];
  let reason = "";
  let isHomeless = false; // and only the trash bin asks for a new place
  // The last one first: it may have been above the others.
  for (const { id, title } of [...entries].reverse()) {
    try {
      back.push(await restore(id));
    } catch (err) {
      missing.push(`“${title}”`);
      reason ||= reasonOf(err, "This could not be undone");
      isHomeless ||= err instanceof ApiError && err.fields.includes("parent");
    }
  }
  const action = isHomeless ? { label: "Open", run: () => void router.navigate("/trash?kind=page") } : undefined;
  if (missing.length === 0) toast("ok", back.length === 1 ? "It is back" : "They are back", { description: newsOf(...back) });
  else if (entries.length === 1) toast("err", reason, { action });
  else toast("err", `${back.length || "None"} of ${entries.length} came back`, { description: `${newsOf(...back)} ${andList(missing, 3)}: ${reason}`.trim(), action });
  await invalidateApi("/trash", ...shows);
}

// What the server says about a thing that is back: where it is, and what is not as before.
// unscheduled is when a page was going to go live, and missed_below counts the pages below it, whose times are over, too.
export type Restored = { url: string; slug?: string; draft_slug?: string; is_draft?: boolean; unscheduled?: string; missed_below?: number };

export const restore = (entry: number, parent?: number) => api.post<Restored>(`/trash/${entry}/restore`, { parent });

// newsOf says what is not as before, in sentences.
export function newsOf(...back: Restored[]): string {
  const drafts = back.filter((b) => b.is_draft).length;
  const news: string[] = [];
  const missed = (n: number, noun = "page", nouns = "pages") => n > 0 && news.push(`${count(n, noun, nouns)} no longer ${n === 1 ? "goes" : "go"} live, because ${n === 1 ? "its" : "their"} time is over.`);
  if (back.length === 1) {
    const [{ slug, draft_slug, unscheduled, missed_below = 0 }] = back;
    if (slug) news.push(`Another page has its address by now, so it ends in “${slug}”.`);
    if (draft_slug) news.push(`Another page has the address of its draft by now, so that one ends in “${draft_slug}”.`);
    if (drafts > 0) news.push("It is a draft, because your group may not publish pages.");
    if (unscheduled) news.push(`It no longer goes live on ${formatDateTime(unscheduled)}, because that time is over.`);
    missed(missed_below, "page below it", "pages below it");
  } else {
    const slugs = back.flatMap((b) => [b.slug, b.draft_slug].filter(Boolean).map((slug) => `“${slug}”`));
    if (slugs.length > 0) news.push(`${count(slugs.length, "address", "addresses")} had to change, because ${slugs.length === 1 ? "another page has the old one" : "other pages have the old ones"} by now: ${andList(slugs, 3)}.`);
    if (drafts > 0) news.push(`${count(drafts, "page")} ${drafts === 1 ? "is a draft" : "are drafts"}, because your group may not publish pages.`);
    missed(back.reduce((n, b) => n + (b.unscheduled ? 1 : 0) + (b.missed_below ?? 0), 0));
  }
  return news.join(" ");
}

export function TrashLink({ kind, perm }: { kind: string; perm: string }) {
  const isShown = useCan()(perm) && useAuth().trashDays !== 0;
  if (!isShown) return null;
  return (
    // Also on a phone it has its name: a can alone would look like a button that deletes.
    <span className="[&_.bar-label]:inline">
      <ButtonLink to={`/trash?kind=${encodeURIComponent(kind)}`} variant="outline" icon={<TrashIcon />}>
        Trash bin
      </ButtonLink>
    </span>
  );
}

export const TRASH_PERMS = [PERM.pageDelete, PERM.mediaDelete, PERM.snippetDelete];
