// The note beside the headline of the dashboard that a newer GoTail is out. The server only tells superusers.

import { useState } from "react";
import { ExternalLink } from "./buttons";
import { CloseIcon } from "./icons";

export type Update = { version: string; running: string };

const CLOSED = "gotail.update"; // the version whose note somebody has closed
const CHANGELOG = "https://github.com/gotailhq/gotail/blob/main/CHANGELOG.md";

export function UpdateNote({ version, running }: Update) {
  const [closed, setClosed] = useState(() => localStorage.getItem(CLOSED));
  if (closed === version) return null;
  function close() {
    localStorage.setItem(CLOSED, version);
    setClosed(version);
  }
  const isRelease = /^[\d.]+$/.test(running); // or a commit, whose name says nothing to anybody
  return (
    <p className="flex items-center gap-1 rounded-full border border-border bg-surface pr-0.5 pl-3 text-xs text-muted sm:mt-1.5">
      <ExternalLink href={CHANGELOG} title={`${isRelease ? `You have ${running}. ` : ""}See what's new.`} className="py-1 hover:text-foreground hover:underline">
        GoTail {version} is out
      </ExternalLink>
      <button type="button" title="Hide until the next version" onClick={close} className="grid size-6 cursor-pointer place-items-center rounded-full hover:text-foreground">
        <CloseIcon className="size-3" />
      </button>
    </p>
  );
}
