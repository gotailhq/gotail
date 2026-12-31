// Where a record is used: the list on its screen, and what the question before a deletion says about it.

import { useState } from "react";
import { Card, Chip } from "@heroui/react";
import { Link } from "react-router-dom";
import { andList, count } from "./format";
import { ChevronRightIcon } from "./icons";
import { Pager } from "./list";
import { fetchApiQuery, useApiQuery } from "./query";
import type { TypeEntry } from "./types";
import { MutedText, PageStatus, SectionTitle } from "./ui";

type Use = { title: string; type: string; url: string; is_page?: boolean; live?: boolean; is_draft?: boolean };
// The server names no more than 1,000 of the total. hidden are others, which the account may not see.
type Uses = { uses: Use[]; total: number; hidden: number };

const disappears = (where: string) => `It will disappear from ${where}.`;
const stops = (where: string, it: string) => `Links to ${it} in ${where} will stop working.`;

// nothing is for the list on its screen. The question before a deletion only names what changes.
const WORDS = {
  image: { nothing: "Not used anywhere yet.", some: disappears, unknown: "Pages that use it will be shown without it." },
  document: { nothing: "Nothing links to it yet.", some: stops, unknown: "Links to it will stop working." },
  entry: { nothing: "Not used anywhere yet.", some: disappears, unknown: "Pages that use it will be shown without it." },
  // The code of the project may well show these two, so it would be wrong to say that nothing does.
  "unpicked entry": { nothing: "", some: disappears, unknown: "" },
  page: { nothing: "", some: stops, unknown: "" },
};
type Kind = keyof typeof WORDS;

export const kindOfEntry = (type?: TypeEntry): Kind => (type?.pickable ? "entry" : "unpicked entry");

const titleOf = (use: Use) => use.title || "(untitled)";

// lossOf says what else changes when a record is deleted, or nothing. path is where the API tells its uses.
export async function lossOf(kind: Kind, path: string, it = "it"): Promise<string> {
  const { some, unknown } = WORDS[kind];
  const late = new Promise<undefined>((done) => setTimeout(done, 3000)); // the question cannot wait for ever
  const found = await Promise.race([fetchApiQuery<Uses>(path), late]).catch(() => undefined);
  if (!found) return unknown;
  const named = found.uses.slice(0, 3).map((use) => `“${titleOf(use)}”`);
  const more = found.total + found.hidden - named.length;
  if (named.length > 0) return some(andList(more > 0 ? [...named, `${more} more`] : named), it);
  return more > 0 ? some(unseen(more), it) : "";
}

const unseen = (n: number) => `${count(n, "place")} that your group can't see`;

let left = { path: "", page: 1 }; // where somebody was in the list of a record, for the way back to it

// useUses asks along with the record, or the screen would wait for one after the other. path is that of the record in the
// API, and empty for a new one.
export function useUses(path: string) {
  const { data, error, refetch } = useApiQuery<Uses>(`${path}/uses`, { enabled: path !== "" });
  const [at, setAt] = useState(left);
  return { data, error, refetch, page: at.path === path ? at.page : 1, setPage: (page: number) => setAt((left = { path, page })) };
}

const PER_PAGE = 5;

// UsedOn is a card below the form of a record.
export function UsedOn({ kind, uses: { data, error, refetch, page, setPage } }: { kind: Kind; uses: ReturnType<typeof useUses> }) {
  const { nothing } = WORDS[kind];
  const isUsed = !!data && data.total + data.hidden > 0;
  if (!isUsed && !nothing) return null;
  const uses = data?.uses ?? [];
  const pages = Math.ceil(uses.length / PER_PAGE);
  const shown = uses.slice((page - 1) * PER_PAGE, page * PER_PAGE);
  const remarks: string[] = [];
  if (data && data.total > uses.length) remarks.push(`Only the first ${uses.length} are listed.`);
  if (data && data.hidden > 0) remarks.push(`${uses.length > 0 ? "And " : ""}${unseen(data.hidden)}.`);
  return (
    <Card className="mt-6 max-w-3xl">
      <Card.Header>
        <SectionTitle action={pages > 1 && <MutedText>{count(data!.total + data!.hidden, "place")}</MutedText>}>Used on</SectionTitle>
      </Card.Header>
      <Card.Content>
        {data ? (
          !isUsed && <MutedText className="block">{nothing}</MutedText>
        ) : error ? (
          <MutedText className="block">
            This could not be loaded.{" "}
            <button type="button" onClick={() => void refetch()} className="cursor-pointer underline">
              Try again
            </button>
          </MutedText>
        ) : (
          <span className="late block h-5 w-1/2 animate-pulse rounded bg-surface-secondary" />
        )}
        {shown.length > 0 && (
          // The last page is as high as the others, so that the pager stays below the mouse.
          <ul className={`-my-2 divide-y divide-border ${pages > 1 ? "min-h-71" : ""}`}>
            {shown.map((use) => (
              <li key={use.url}>
                <Link to={use.url} className="group flex items-center gap-3 rounded-lg py-2.5 focus-visible:outline-2 focus-visible:outline-focus">
                  <span className="min-w-0 flex-1">
                    <span className="line-clamp-2 text-sm font-medium wrap-anywhere group-hover:underline">{titleOf(use)}</span>
                    <span className="block text-xs text-muted">{use.type}</span>
                  </span>
                  {use.is_draft ? <Chip color="warning" variant="soft">Only in the draft</Chip> : use.is_page && <PageStatus live={!!use.live} />}
                  <ChevronRightIcon className="size-4 shrink-0 text-muted" />
                </Link>
              </li>
            ))}
          </ul>
        )}
        {remarks.length > 0 && <MutedText className={`block ${uses.length > 0 ? "mt-4" : ""}`}>{remarks.join(" ")}</MutedText>}
        <Pager page={page} totalPages={pages} onPage={setPage} />
      </Card.Content>
    </Card>
  );
}
