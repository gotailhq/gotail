// A page that goes live at a set time: its banner, the dialog that asks for the time, and the message when that is off.

import { useEffect, useRef, useState } from "react";
import { Button, Description, Label } from "@heroui/react";
import { api, ApiError } from "./api";
import { PERM, useCan } from "./auth";
import { ExternalButton } from "./buttons";
import { localDayOf, pad2 } from "./dayrange";
import { FormDialog } from "./form-dialog";
import { formatDateTime, formatMoment, formatTime, relativeTime } from "./format";
import { reasonOf, somebodyIsHere, useClock, usePoll } from "./hooks";
import { CalendarIcon, CheckIcon, WarningIcon } from "./icons";
import { DateControl } from "./lazy-controls";
import { invalidateApi } from "./query";
import { toast } from "./toast";
import type { PageRow, Review, Schedule } from "./types";
import { notLive, StateBanner, When } from "./ui";

const isOver = (at: string) => new Date(at) <= new Date();

export const hasFailed = ({ at, failure }: Schedule) => !!failure && isOver(at);

// plannedAt is when a page is going to go live.
export const plannedAt = ({ schedule }: PageRow) => (schedule && !schedule.failure ? schedule.at : undefined);

type Planned = { page: PageRow; published: string | null; review: Review | null };

// openReview is what the screen of a page says about a review. Whoever has set a time has decided, so then it is nothing.
export const openReview = ({ page, review }: Planned) => (plannedAt(page) ? null : review);

export const noLonger = (at: string) => `It no longer goes live on ${formatDateTime(at)}.`;

// calledOff says that a page no longer goes live, if that is so since a newer version of it.
export function calledOff(was: Planned, is: Planned): string | undefined {
  const at = plannedAt(was.page);
  return at && !is.page.schedule && is.published === was.published ? noLonger(at) : undefined;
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
          page.url && (
            <ExternalButton href={page.url} variant="outline">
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
      <span role="status" className="sr-only">
        {wentLive && "The page is live now."}
      </span>
    </StateBanner>
  );
}

type Again = { path: string; version: () => Promise<string> | string | undefined };

// sayDone tells what was done to a page, and when it was going to go live before that. The button sets that time once
// more, for the version that was saved. It leaves the form alone: what was typed since then is not for visitors yet.
export function sayDone(done: string, unscheduled?: string, again?: Again) {
  if (!unscheduled) return toast("ok", done);
  async function schedule({ path, version }: Again) {
    try {
      await api.post(`${path}/schedule?version=${await version()}`, { at: unscheduled });
      toast("ok", "Page scheduled");
    } catch (err) {
      const isGone = err instanceof ApiError && err.status === 404;
      toast("err", isGone ? "This page has been deleted." : reasonOf(err, "Failed to schedule"));
    }
    await invalidateApi("/pages");
  }
  toast("ok", done, {
    description: noLonger(unscheduled),
    action: again && !isOver(unscheduled) ? { label: "Schedule again", run: () => void schedule(again) } : undefined,
  });
}

// The control for a date and a time has a text without a time zone, which is the one of the browser.
const localText = (d: Date) => `${localDayOf(d)}T${pad2(d.getHours())}:${pad2(d.getMinutes())}:00`;

// momentOf returns "" also while the year is being typed: 2, 20, 202.
export function momentOf(text: string): string {
  const d = new Date(text);
  return d.getFullYear() >= 1000 ? d.toISOString() : "";
}

export function quickTimes(now: Date): { label: string; at: string }[] {
  const nineIn = (days: number, name: string) => {
    const at = new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, 9);
    return { label: `${name}, ${formatTime(at)}`, at: localText(at) };
  };
  const monday = (8 - now.getDay()) % 7 || 7;
  return monday === 1 ? [nineIn(1, "Tomorrow")] : [nineIn(1, "Tomorrow"), nineIn(monday, "Next Monday")];
}

// "Eastern European Time", also in summer.
const zone = new Intl.DateTimeFormat("en", { timeZoneName: "longGeneric" }).formatToParts().find((part) => part.type === "timeZoneName")?.value;

export function ScheduleDialog({ schedule, onClose, action }: { schedule?: Schedule; onClose: () => void; action: (at: string) => Promise<void> }) {
  const [quick] = useState(() => quickTimes(new Date()));
  const [text, setText] = useState(schedule && !isOver(schedule.at) ? localText(new Date(schedule.at)) : quick[0].at);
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
            <span>{zone}</span>
          </Description>
        }
      />
    </FormDialog>
  );
}
