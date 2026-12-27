// What a form is made of around its fields: sections, the bar at the bottom, and small parts of controls.

import { createContext, type ReactNode, useContext, useId, useLayoutEffect, useRef, useState } from "react";
import { Card, Checkbox, ListBox, Select } from "@heroui/react";
import { createPortal } from "react-dom";
import { IconAction } from "./buttons";
import { count } from "./format";
import { useSettled, type Failure } from "./hooks";
import { ChevronRightIcon, CloseIcon, WarningIcon } from "./icons";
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
}: {
  children: ReactNode;
  failure?: Failure;
  notice?: ReactNode;
  hint?: string;
  secondary?: ReactNode;
  destructive?: ReactNode;
}) {
  const slot = useContext(ActionBarSlotContext);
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
        <div className="mx-auto flex w-full max-w-[var(--admin-content-width)] flex-wrap items-center gap-2 px-4 py-3 sm:px-6 low:gap-x-0 low:py-1.5 max-sm:low:px-2 lg:px-8">
          <span className="flex flex-wrap items-center gap-2">{children}</span>
          <span className={hint ? "hidden min-w-0 flex-1 truncate text-xs text-muted xl:block" : "flex-1"} title={hint}>
            {hint}
          </span>
          {(secondary || destructive) && (
            // Below xl there is no hint to push this group to the right edge.
            <span className="ms-auto flex flex-wrap items-center gap-2 xl:ms-0">
              {secondary}
              {destructive}
            </span>
          )}
        </div>
      </Part>,
      slot
    )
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
