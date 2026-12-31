// A page that goes live at a set time: its banner, the dialog that asks for the time, and the message when that is off.

import { useEffect, useRef, useState } from "react";
import { Button, Description, Label } from "@heroui/react";
import { api } from "./api";
import { PERM, useCan } from "./auth";
import { ExternalButton } from "./buttons";
import { addDays, dayOf } from "./dayrange";
import { FormDialog, type Asking } from "./form-dialog";
import { formatDateTime, formatMoment, formatTime, relativeTime } from "./format";
import { reasonOf, somebodyIsHere, useClock, usePoll } from "./hooks";
import { CalendarIcon, CheckIcon, WarningIcon } from "./icons";
import { DateControl } from "./lazy-controls";
import { invalidateApi } from "./query";
import { reviewTitle } from "./review";
import { toast } from "./toast";
import type { PageRow, Review, Schedule } from "./types";
import { notLive, StateBanner, When } from "./ui";
import { momentAt, wallTime, zone } from "./zone";

const isOver = (at: string) => new Date(at) <= new Date();

export const hasFailed = ({ at, failure }: Schedule) => !!failure && isOver(at);

// plannedAt is when a page is going to go live.
export const plannedAt = ({ schedule }: PageRow) => (schedule && !schedule.failure ? schedule.at : undefined);

type Planned = { page: PageRow; published: string | null; review: Review | null };

// openReview is what the screen of a page says about a review. Whoever has set a time has decided, so then it is nothing.
export const openReview = ({ page, review }: Planned) => (plannedAt(page) ? null : review);

export const noLonger = (at: string, who = "It") => `${who} no longer goes live on ${formatDateTime(at)}.`;

// calledOff says that a page no longer goes live, if that is so since a newer version of it.
export function calledOff(was: Planned, is: Planned): string | undefined {
  const at = plannedAt(was.page);
  return at && !is.page.schedule && is.published === was.published ? noLonger(at) : undefined;
}

function newsOf(was: Planned, is: Planned): string | undefined {
  const [review, before, at] = [openReview(is), openReview(was), plannedAt(is.page)];
  if (was.page.live && !is.page.live) return "The page is offline now.";
  if (is.published !== was.published) return "The page is live now.";
  if (is.page.schedule?.failure && !was.page.schedule?.failure) return `${notLive(is.page.schedule.at)}: ${is.page.schedule.failure}`;
  if (at && at !== plannedAt(was.page)) return `The page goes live on ${formatDateTime(at)}.`;
  if (review && review.status !== before?.status) return [reviewTitle(review), review.status === "waiting" ? review.note : review.comment].filter(Boolean).join(": ");
  if (!review && before?.status === "waiting") return "Nobody has to review it any more.";
  return calledOff(was, is);
}

// useNews words what has happened to an open page, for a screen reader: its banner and its labels change in silence. For
// what is done here there is a message, and one for a new version of somebody else.
export function useNews(is: (Planned & { version: string }) | undefined, isOwn: boolean): string {
  const [news, setNews] = useState("");
  const latest = useRef(is);
  const ownUntil = useRef(0);
  useEffect(() => {
    const was = latest.current;
    latest.current = is;
    if (isOwn) ownUntil.current = Date.now() + 1000; // its answer may be drawn a moment after it
    if (was && is && was.version === is.version && Date.now() > ownUntil.current) setNews((before) => newsOf(was, is) ?? before);
  });
  return news;
}

// useDue asks the server again when the time of a page on the screen has come, until the page is live.
export function useDue(pages: PageRow[] = [], ask: () => unknown) {
  const isDue = useClock(() => pages.map(plannedAt).some((at) => !!at && isOver(at)));
  useEffect(() => {
    if (isDue) somebodyIsHere(); // and watches how the page goes live
  }, [isDue]);
  usePoll(() => isDue && ask(), 5);
}

type Shown = Schedule & { wentLive?: string };

// useShownSchedule is the schedule of a page. It stays when the page goes live at that time, or the form below it would
// jump while somebody types. It goes with the next draft, which visitors do not see.
export function useShownSchedule(page?: PageRow, published?: string | null): Shown | undefined {
  const shown = useRef<Shown>(undefined);
  const was = shown.current;
  const hasGoneLive = was && !was.failure && page?.live && !page.has_unpublished_changes && published && new Date(published) >= new Date(was.at);
  shown.current = page?.schedule ?? (hasGoneLive ? { ...was, wentLive: was.wentLive ?? published } : undefined);
  return shown.current;
}

export type ScheduleActions = { publish: () => void; change: () => void; cancel: () => void };

// While it works its buttons are pending and not disabled, which would take the focus from the one that was pressed.
export function ScheduleBanner({ schedule, page, busy, on }: { schedule: Shown; page: PageRow; busy: boolean; on: ScheduleActions }) {
  const can = useCan();
  const { at, failure, wentLive } = schedule;
  const failed = notLive(at);
  const icon = failure ? <WarningIcon className="size-5" /> : wentLive ? <CheckIcon className="size-5" /> : <CalendarIcon className="size-5" />;
  return (
    <StateBanner
      label="Schedule"
      icon={icon}
      isBad={!!failure}
      actions={
        can(PERM.pagePublish) &&
        (wentLive ? (
          page.link && (
            <ExternalButton href={page.link} variant="outline">
              View page
            </ExternalButton>
          )
        ) : (
          <>
            <Button size="sm" variant="outline" isPending={busy} onPress={on.publish}>
              Publish now
            </Button>
            <Button size="sm" variant="outline" isPending={busy} onPress={on.change}>
              {failure ? "Choose another time" : "Change time"}
            </Button>
            <Button size="sm" variant="ghost" isPending={busy} onPress={on.cancel}>
              {hasFailed(schedule) ? "Dismiss" : "Cancel schedule"}
            </Button>
          </>
        ))
      }
    >
      <p className="font-semibold text-pretty">
        {failure ? (
          `${page.live ? `The changes ${failed.toLowerCase()}` : failed} on ${formatMoment(at)}`
        ) : wentLive ? (
          <>
            Went live <When at={wentLive} />
          </>
        ) : (
          <>
            {page.live ? "The changes go live" : "Goes live"} <When at={at} isPlanned />
          </>
        )}
      </p>
      <p className="mt-1 text-pretty break-words text-muted">
        {failure || (
          <>
            {formatMoment(at)}. {schedule.own ? "You" : schedule.set_by || "Somebody"} set this <When at={schedule.set_at} />.{" "}
            {wentLive ? "Visitors see it now." : "An edit cancels it."}
          </>
        )}
      </p>
    </StateBanner>
  );
}

type Again = { path: string; version: () => Promise<string> | string | undefined };

// sayDone tells what was done to a page, what else is new, and when it was going to go live before that. The button sets that
// time once more, for the version that was saved. It leaves the form alone: what was typed since then is not for visitors yet. who is that
// page when another one is on the screen.
export function sayDone(done: string, unscheduled?: string, again?: Again, news = "", who?: string) {
  async function schedule({ path, version }: Again) {
    try {
      await api.post(`${path}/schedule?version=${await version()}`, { at: unscheduled });
      toast("ok", "Page scheduled");
    } catch (err) {
      toast("err", reasonOf(err, "Failed to schedule"));
    }
    await invalidateApi("/pages");
  }
  toast("ok", done, {
    description: `${news} ${unscheduled ? noLonger(unscheduled, who) : ""}`.trim(),
    action: unscheduled && again && !isOver(unscheduled) ? { label: "Schedule again", run: () => void schedule(again) } : undefined,
  });
}

// momentOf returns "" also while the year is being typed: 2, 20, 202.
export const momentOf = (text: string) => (Number(text.slice(0, 4)) < 1000 ? "" : momentAt(text).toISOString());

export function quickTimes(now: Date): { label: string; at: string }[] {
  const today = dayOf(now);
  const nineIn = (days: number, name: string) => {
    const at = `${addDays(today, days)}T09:00:00`;
    return { label: `${name}, ${formatTime(momentAt(at), zone())}`, at };
  };
  const monday = (8 - new Date(today).getUTCDay()) % 7 || 7;
  return monday === 1 ? [nineIn(1, "Tomorrow")] : [nineIn(1, "Tomorrow"), nineIn(monday, "Next Monday")];
}

// "Eastern European Time", also in summer.
const zoneName = () => new Intl.DateTimeFormat("en", { timeZone: zone(), timeZoneName: "longGeneric" }).formatToParts().find((part) => part.type === "timeZoneName")?.value;

export function ScheduleDialog({ schedule, onClose, action, ...asking }: Pick<Asking, "onClose" | "onRefusedField"> & { schedule?: Schedule; action: (at: string) => Promise<unknown> }) {
  const [quick] = useState(() => quickTimes(new Date()));
  const [text, setText] = useState(schedule && !isOver(schedule.at) ? `${wallTime(new Date(schedule.at)).slice(0, 16)}:00` : quick[0].at);
  const at = momentOf(text);
  const left = useClock(() => at && (isOver(at) ? "" : relativeTime(at, true)));
  return (
    <FormDialog
      title="Publish later"
      text="The page goes live by itself at the time that you choose. An edit before then cancels that."
      confirmLabel="Publish later"
      isReady={!!left}
      onClose={onClose}
      action={() => action(at)}
      {...asking}
    >
      <div className="flex flex-wrap gap-2">
        {quick.map((q) => (
          <Button key={q.at} size="sm" variant={text === q.at ? "primary" : "outline"} aria-pressed={text === q.at} onPress={() => setText(q.at)}>
            {q.label}
          </Button>
        ))}
      </div>
      <DateControl
        mode="datetime"
        value={text}
        onChange={setText}
        label={<Label>Date and time</Label>}
        help={
          <Description className="flex flex-wrap justify-between gap-x-4">
            {at && !left ? (
              <span key="over" role="alert" className="text-danger-soft-foreground">
                This time is over already.
              </span>
            ) : (
              <span className="first-letter:uppercase">{left}</span>
            )}
            <span>{zoneName()}</span>
          </Description>
        }
      />
    </FormDialog>
  );
}
