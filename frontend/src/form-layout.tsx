// What a form is made of around its fields: sections, the bar at the bottom, and small parts of controls.

import { createContext, type ReactNode, useContext, useEffect, useId, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { Button, Card, Checkbox, ListBox, Select } from "@heroui/react";
import { createPortal } from "react-dom";
import { IconAction } from "./buttons";
import { count } from "./format";
import type { FormState } from "./formstate";
import { useSettled, type Failure } from "./hooks";
import { ChevronRightIcon, CloseIcon, MoreIcon, WarningIcon } from "./icons";
import { STOPS } from "./keyboard";
import { Part, Title } from "./ui";

// FormSection is one collapsible panel of a form. Collapsed fields stay mounted, hidden by
// CSS, because unmounting would lose the state of the rich text and StreamField editors.
export function FormSection({ title, children }: { title: string; children: ReactNode }) {
  const [open, setOpen] = useState(true);
  const bodyId = useId();
  const section = useRef<HTMLElement>(null);
  const body = useRef<HTMLDivElement>(null);

  // Tall sections take longer, so that they do not jerk the page.
  function toggle() {
    const height = body.current?.getBoundingClientRect().height ?? 0;
    section.current?.style.setProperty("--form-section-duration", `${Math.round(Math.min(360, Math.max(200, height / 10)))}ms`);
    setOpen((current) => !current);
  }

  // Fields before the first panel have no heading.
  if (title === "") {
    return <div className="form-section mb-4 space-y-5 last:mb-0">{children}</div>;
  }
  return (
    <section ref={section} className="form-section mb-4 last:mb-0" data-collapsed={!open}>
      <Title level={2}>
        <button
          type="button"
          aria-expanded={open}
          aria-controls={bodyId}
          onClick={toggle}
          className="group flex w-full items-center gap-1.5 rounded-sm text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <ChevronRightIcon
            className={`size-4 shrink-0 text-muted transition-transform transition-colors duration-200 ease-out group-hover:text-foreground motion-reduce:transition-none ${open ? "rotate-90" : ""}`}
          />
          {title}
        </button>
      </Title>
      <div id={bodyId} ref={body} className="form-section__body">
        <div className="space-y-5">{children}</div>
      </div>
    </section>
  );
}

export function FormSkeleton() {
  return (
    <Card className="late max-w-3xl" aria-hidden="true">
      <Card.Content className="animate-pulse space-y-6">
        {[0, 1, 2].map((i) => (
          <div key={i} className="space-y-2">
            <span className="block h-3.5 w-24 rounded bg-surface-secondary" />
            <span className="block h-9 rounded-lg bg-surface-secondary" />
          </div>
        ))}
      </Card.Content>
    </Card>
  );
}

// The node below the content column, where FormActionBar puts the bar.
export const ActionBarSlotContext = createContext<HTMLElement | null>(null);

// The bar covers the end of the page: messages and what is scrolled to stay clear of it.
export const measureBar = (slot: HTMLElement) => document.documentElement.style.setProperty("--action-bar", `${slot.offsetHeight}px`);

// SidePanelSlotContext is a place beside the content column, for what goes along with a form.
export const SidePanelSlotContext = createContext<HTMLElement | null>(null);

const STEPS = ["icons", "menu", "short", "lines"]; // see .action-bar in index.css

// fit keeps the bar in one line, whatever buttons somebody has and however large the letters are. First the words beside icons go,
// then the right side opens above a button, then words get shorter, and only then there is a second line.
function fit(row: HTMLElement, folds: boolean) {
  const width = row.clientWidth / parseFloat(getComputedStyle(document.documentElement).fontSize);
  let steps = width > 44 ? 0 : width > 26 || !folds ? 1 : 2;
  do row.dataset.fit = STEPS.slice(0, steps).join(" ");
  while (row.scrollWidth > row.clientWidth && ++steps <= STEPS.length);
}

// FormActionBar is the bar at the bottom of every editing screen:
//
//	[primary …] [hint]          [secondary …] [destructive]
//
// It renders into the shell's slot, which spans the content area and sticks to the bottom
// edge.
export function FormActionBar({
  children,
  failure,
  notice,
  hint,
  secondary,
  destructive,
  folds = false,
}: {
  folds?: boolean; // on a phone what is on the right always opens above a button
  children: ReactNode;
  failure?: Failure;
  notice?: ReactNode;
  hint?: string;
  secondary?: ReactNode;
  destructive?: ReactNode;
}) {
  const slot = useContext(ActionBarSlotContext);
  const row = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (row.current) fit(row.current, folds); // there may be other buttons
  });
  useLayoutEffect(() => {
    if (!row.current) return;
    const watch = new ResizeObserver(() => row.current && fit(row.current, folds));
    watch.observe(row.current);
    return () => watch.disconnect();
  }, [slot, folds]);
  // A message makes it taller, and the keyboard goes into the refused field right after that.
  useLayoutEffect(() => {
    if (slot) measureBar(slot);
  }, [slot, failure?.message]);
  return (
    slot &&
    createPortal(
      <Part label="Actions" className="action-bar border-t border-border">
        {failure?.message && (
          <BarNotice isError action={<IconAction label="Dismiss" icon={<CloseIcon className="size-4" />} onPress={failure.dismiss} />}>
            {failure.message}
          </BarNotice>
        )}
        {/* It is there from the beginning, or a screen reader would not say what comes into it. */}
        <div role="status">{notice}</div>
        <div ref={row} className="bar-row mx-auto flex w-full max-w-[var(--admin-content-width)] items-center gap-2 px-4 py-3 sm:px-6 low:gap-x-0 low:py-1.5 max-sm:low:px-2 lg:px-8">
          <span className="flex shrink-0 items-center gap-2">{children}</span>
          <span className={hint ? "hidden min-w-0 flex-1 truncate text-xs text-muted xl:block" : "flex-1"} title={hint}>
            {hint}
          </span>
          {(secondary || destructive) && (
            <RightSide>
              {secondary}
              {destructive}
            </RightSide>
          )}
        </div>
      </Part>,
      slot
    )
  );
}

function RightSide({ children }: { children: ReactNode }) {
  const [isOpen, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const part = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!isOpen) return;
    part.current!.querySelector<HTMLElement>(STOPS)?.focus({ preventScroll: true });
    const close = () => {
      const at = document.activeElement;
      if (at === document.body || part.current?.contains(at)) button.current?.focus({ preventScroll: true }); // a dialog gives the keyboard back to it later
      setOpen(false);
    };
    const click = ({ target }: MouseEvent) => (target as Element).closest("[aria-haspopup]") || setTimeout(close); // after what the click is for
    const key = (e: KeyboardEvent) => e.key === "Escape" && close();
    const leave = ({ target }: FocusEvent) => {
      const at = target as HTMLElement;
      if (!part.current!.contains(at) && at !== button.current && !at.closest("[role$=dialog]")) setOpen(false); // the Tab key has led out of it
    };
    document.addEventListener("click", click, true);
    document.addEventListener("keydown", key);
    document.addEventListener("focusin", leave);
    return () => {
      document.removeEventListener("click", click, true);
      document.removeEventListener("keydown", key);
      document.removeEventListener("focusin", leave);
    };
  }, [isOpen]);
  return (
    // Below xl there is no hint to push this group to the right edge.
    <span className="ms-auto shrink-0 xl:ms-0">
      <Button ref={button} size="sm" type="button" variant="tertiary" className="bar-more size-8 min-w-8 rounded-full p-0" aria-label="More" aria-expanded={isOpen} onPress={() => setOpen(!isOpen)}>
        <MoreIcon className="size-4" />
      </Button>
      <span ref={part} className="bar-folds flex items-center gap-2" data-open={isOpen || undefined}>
        {children}
      </span>
    </span>
  );
}

// BarNotice is a line above the buttons of a form, in view wherever the form is scrolled to.
export function BarNotice({ isError = false, children, action }: { isError?: boolean; children: ReactNode; action?: ReactNode }) {
  return (
    <div role={isError ? "alert" : undefined} className={`border-b border-border ${isError ? "bg-danger-soft text-danger-soft-foreground" : "bg-warning-soft text-warning-soft-foreground"}`}>
      <div className="mx-auto flex w-full max-w-[var(--admin-content-width)] items-center gap-3 px-4 py-2 text-sm sm:px-6 lg:px-8">
        <WarningIcon className="size-4 shrink-0" />
        <span className="min-w-0 flex-1">{children}</span>
        {action}
      </div>
    </div>
  );
}

// useWaiting says that a save waits for images that are still on their way into a text, or nothing.
export function useWaiting(form: FormState): string {
  const n = useSyncExternalStore(form.observe, () => form.waitsFor);
  return n > 0 ? `Waiting for ${count(n, "image")} to arrive…` : "";
}

export function ImagesNotice({ form }: { form: FormState }) {
  const words = useWaiting(form);
  return words && <BarNotice>{words}</BarNotice>;
}

// LengthHint describes the control of a text. It is said again when somebody pauses, and not after every letter.
export function LengthHint({ id, text, max }: { id: string; text: string; max: number }) {
  const left = max - [...text].length;
  const words = left > max / 5 ? "" : left < 0 ? `${count(-left, "character")} too many` : `${count(left, "character")} left`;
  const said = useSettled(words);
  return (
    <>
      {words && (
        <span id={id} aria-hidden="true" className={`mt-1 block text-xs ${left < 0 ? "text-danger-soft-foreground" : "text-muted"}`}>
          {words}
        </span>
      )}
      <span role="status" className="sr-only">
        {said}
      </span>
    </>
  );
}

// SelectList is the button of a Select, and the list that it opens.
export function SelectList({ options }: { options: { value: string; label: string }[] }) {
  return (
    <>
      <Select.Trigger>
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox>
          {options.map((o) => (
            <ListBox.Item key={o.value} id={o.value} textValue={o.label}>
              {o.label}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </>
  );
}

// FieldName is the name of a field, with a star if it has to be filled in. HeroUI's isRequired would add an asterisk of its own.
export function FieldName({ of: { label, required } }: { of: { label: string; required?: boolean } }) {
  return (
    <>
      {label}
      {required && (
        <>
          <span aria-hidden="true" className="text-danger-soft-foreground"> *</span>
          <span className="sr-only"> (required)</span>
        </>
      )}
    </>
  );
}

// howMany says how many values a list has to have, if anybody has to know: "at least 2, at most 5".
export const howMany = (min = 0, max = Infinity) => [min > 1 && `at least ${min}`, max < Infinity && `at most ${max}`].filter(Boolean).join(", ");

// Ticks has a box for each of the options. It keeps their order, whichever is ticked first. One that is not offered any more is there
// as long as it is ticked, or nobody could untick it.
export function Ticks({ options, values, limits, onChange }: { options: { value: string; label: string }[]; values: string[]; limits: { min?: number; max?: number }; onChange: (values: string[]) => void }) {
  const { min = 0, max = Infinity } = limits;
  const gone = values.filter((value) => !options.some((o) => o.value === value)).map((value) => ({ value, label: value }));
  const all = [...options, ...gone];
  return (
    <div className="mt-1 flex flex-wrap items-center gap-x-5 gap-y-2">
      {all.map((o) => (
        <Checkbox key={o.value} isSelected={values.includes(o.value)} isDisabled={values.length >= max && !values.includes(o.value)} onChange={(isOn) => onChange(all.map((a) => a.value).filter((value) => (value === o.value ? isOn : values.includes(value))))}>
          <Tick>{o.label}</Tick>
        </Checkbox>
      ))}
      {(min > 1 || max < all.length) && <span className="text-xs text-muted">{howMany(min, max < all.length ? max : undefined)}</span>}
    </div>
  );
}

// Tick is the box of a Checkbox, and what is said beside it.
export function Tick({ children }: { children?: ReactNode }) {
  return (
    <Checkbox.Content>
      <Checkbox.Control>
        <Checkbox.Indicator />
      </Checkbox.Control>
      {children}
    </Checkbox.Content>
  );
}
