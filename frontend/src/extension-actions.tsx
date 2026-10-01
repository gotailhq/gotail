// The parts of the admin that show what a script registered for a screen: a row's
// icons in a list, the buttons in a selection toolbar, and the buttons in a form's
// action bar.
//
// They are components rather than something each screen builds itself, so the busy
// state, the confirmation and the error toast are the same everywhere, and wiring a
// screen is one line. They are also where the "one or two actions stay buttons, more
// of them become a menu" rule lives, so every place that offers actions keeps the
// same shape however many a script registers.
import { useEffect, useState, type Key } from "react";
import { Button, ButtonGroup, Description, Dropdown, Label } from "@heroui/react";

import {
  ExtensionIcon,
  actionContext,
  askConfirm,
  blockContext,
  invokeAction,
  richTextContext,
  useActions,
  useBlockActions,
  useExtras,
  useRichTextActions,
  type ActionResource,
  type ActionSpec,
  type ActionSpecBase,
  type ActionTarget,
  type RichText,
} from "./extensions";
import { ChevronDownIcon, EllipsisIcon } from "./icons";
import { invalidateApi } from "./query";
import { ConfirmAction, ConfirmDialog, IconAction } from "./ui";

// resourcePath is where a resource's list lives in the JSON API, so a row action
// can refresh it.
function resourcePath(resource: ActionResource): string {
  return resource === "groups" ? "/roles" : `/${resource}`;
}

// ActionItem is one registered action, prepared for rendering: what to say, whether
// it can run, and what running it does.
export type ActionItem = {
  key: string;
  label: string;
  // What the action does, which the reason replaces when it cannot run.
  description: string;
  // Why the action is unavailable, which is "" when it can run.
  reason: string;
  disabled: boolean;
  tone?: ActionSpec["tone"];
  // The question to ask before running, which is "" when there is nothing to ask.
  question: string;
  confirmLabel?: string;
  // Whether this is the action currently running.
  running: boolean;
  run: () => void;
};

// DEFAULT_LIMIT is how many actions of a place still fit as buttons, beyond which they
// move into a menu. A form asks for fewer — see FormActions — because an action bar is
// read beside the record it saves.
const DEFAULT_LIMIT = 3;

// ActionControls renders the actions of one place: buttons while there are one or
// two, and a single menu once there are more. Every place that offers an extension
// action goes through here, so a row, a toolbar and a form behave the same.
export function ActionControls({
  actions,
  layout,
  variant = "tertiary",
  limit = DEFAULT_LIMIT,
  leading = false,
  keepFocus = false,
  groupDisabled = false,
}: {
  actions: ActionItem[];
  // "row" is a list's actions cell, where buttons are icons; "buttons" is a toolbar
  // or an action bar, where they carry their label.
  layout: "row" | "buttons";
  variant?: "tertiary" | "secondary";
  // How many stay buttons here before the rest move into the menu.
  limit?: number;
  // leading puts the group at the head of the row it sits in. Only a table row's actions
  // cell asks for that — a block header and a toolbar keep their own order.
  leading?: boolean;
  // keepFocus stops a press from moving focus out of a rich text field, which would take
  // the editor's selection with it and leave an action with nothing to act on.
  keepFocus?: boolean;
  // True while something else on the screen is running, so nothing is offered twice.
  groupDisabled?: boolean;
}) {
  if (actions.length === 0) return null;
  // A list row leads with its actions, so the menu a condensed group turns into sits
  // where the buttons were, rather than trailing the framework's own Edit and Delete.
  // A toolbar and a form's action bar keep their order: only a table row moves.
  const leadingClass = leading
    ? "inline-flex items-center gap-1 order-first"
    : "inline-flex items-center gap-1";
  if (actions.length > limit) {
    return (
      <span className={leadingClass}>
        <ActionMenu actions={actions} layout={layout} variant={variant} groupDisabled={groupDisabled} keepFocus={keepFocus} />
      </span>
    );
  }
  return (
    <span className={leadingClass}>
      {actions.map((item) => (
        <ActionButton
          key={item.key}
          item={item}
          layout={layout}
          variant={variant}
          groupDisabled={groupDisabled}
          keepFocus={keepFocus}
        />
      ))}
    </span>
  );
}

function ActionButton({
  item,
  layout,
  variant,
  groupDisabled,
  className,
  keepFocus,
}: {
  item: ActionItem;
  layout: "row" | "buttons";
  variant: "tertiary" | "secondary";
  groupDisabled: boolean;
  // Extra classes for the wrapper a label carries, so the caller can style where the
  // button sits.
  className?: string;
  // keepFocus stops the press from taking focus out of a rich text field.
  keepFocus?: boolean;
}) {
  const blocked = groupDisabled || item.disabled;
  // The line worth reading: what it does, or — when it cannot run — why not.
  const hint = item.reason || item.description;
  if (layout === "row") {
    return (
      <IconAction
        label={item.label}
        hint={hint}
        icon={<ExtensionIcon className="size-3.5 sm:size-4" />}
        isDisabled={blocked || item.running}
        onPress={item.run}
        onMouseDown={keepFocus ? (e) => e.preventDefault() : undefined}
      />
    );
  }
  // A confirmation is only worth asking when the action could run: a disabled
  // button says why instead.
  if (item.question && !blocked) {
    return (
      <ConfirmAction
        title={item.label}
        body={item.question}
        label={item.label}
        confirmLabel={item.confirmLabel ?? item.label}
        danger={item.tone === "danger"}
        icon={<ExtensionIcon className="size-3.5 sm:size-4" />}
        action={async () => item.run()}
      />
    );
  }
  return (
    <span className={className ? `inline-flex ${className}` : "inline-flex"} title={hint || undefined}>
      <Button
        type="button"
        size="sm"
        variant={item.tone === "danger" ? "danger-soft" : variant}
        aria-label={item.label}
        isPending={item.running}
        isDisabled={blocked || item.running}
        onPress={item.run}
      >
        <ExtensionIcon className="size-3.5 sm:size-4" />
        {/* A narrow screen shows the icon alone: the label is what will not fit, and
            aria-label keeps the button named without it. */}
        <span className="hidden sm:inline">{item.label}</span>
      </Button>
    </span>
  );
}

// ActionMenu is the shape a place takes once it has more actions than fit as buttons.
//
// A bar keeps its first action as a button and puts the rest behind a chevron trigger in
// the same group, so the labelled action stays one press away and the arrow turns while
// the menu is open. A row has no labels to show, so every action goes behind the three
// dots and none is singled out. Either way a disabled action carries its reason as the
// item's description, which is where there is finally room for it.
function ActionMenu({
  actions,
  layout,
  variant,
  groupDisabled,
  keepFocus = false,
}: {
  actions: ActionItem[];
  layout: "row" | "buttons";
  variant: "tertiary" | "secondary";
  groupDisabled: boolean;
  keepFocus?: boolean;
}) {
  const [asking, setAsking] = useState<ActionItem | null>(null);
  const busy = groupDisabled || actions.some((item) => item.running);
  const first = layout === "buttons" ? actions[0] : undefined;
  const inMenu = first ? actions.slice(1) : actions;

  const choose = (key: Key) => {
    const item = inMenu.find((candidate) => candidate.key === key);
    if (!item || busy || item.disabled) return;
    // A confirmation opens the same dialog the buttons use, driven from here: the
    // menu is closing, so there is no trigger button to hang it on.
    if (item.question) setAsking(item);
    else item.run();
  };

  // What both triggers open.
  const menu = (
    <Dropdown.Menu aria-label="More actions" onAction={choose}>
      {inMenu.map((item) => (
        <Dropdown.Item
          key={item.key}
          id={item.key}
          textValue={item.label}
          isDisabled={busy || item.disabled}
          className="flex flex-row items-start gap-2"
        >
          {/* The icon the buttons carry, so a place that collapsed into a menu does
              not read as a plainer list than one that did not. */}
          <ExtensionIcon className="mt-0.5 size-4 shrink-0" />
          <span className="flex flex-col items-start gap-1">
            <Label>{item.label}</Label>
            {item.reason || item.description ? (
              <Description>{item.reason || item.description}</Description>
            ) : null}
          </span>
        </Dropdown.Item>
      ))}
    </Dropdown.Menu>
  );

  return (
    <>
      {layout === "row" ? (
        <span
          className="inline-flex"
          title="More actions"
          // Pressing the trigger must not take the selection out of a rich text field.
          onMouseDown={keepFocus ? (e) => e.preventDefault() : undefined}
        >
          <Dropdown>
            <Button
              size="sm"
              type="button"
              variant="ghost"
              className="gotail-menu-trigger size-8 min-w-8 rounded-full p-0"
              aria-label="More actions"
              isDisabled={busy}
            >
              <EllipsisIcon className="size-3.5 sm:size-4" />
            </Button>
            <Dropdown.Popover placement="bottom end">{menu}</Dropdown.Popover>
          </Dropdown>
        </span>
      ) : (
        <ButtonGroup size="sm" variant={variant}>
          <ActionButton
            item={first!}
            layout="buttons"
            variant={variant}
            groupDisabled={groupDisabled}
            className="gotail-action-promoted"
          />
          <Dropdown>
            <Button
              type="button"
              size="sm"
              variant={variant}
              className="gotail-menu-trigger"
              aria-label="More actions"
              isDisabled={busy}
            >
              <ButtonGroup.Separator className="gotail-group-separator" />
              <ChevronDownIcon className="gotail-menu-chevron size-3.5 sm:size-4" />
            </Button>
            <Dropdown.Popover placement="bottom end">{menu}</Dropdown.Popover>
          </Dropdown>
        </ButtonGroup>
      )}
      {asking ? (
        <ConfirmDialog
          title={asking.label}
          body={asking.question}
          confirmLabel={asking.confirmLabel ?? asking.label}
          danger={asking.tone === "danger"}
          isOpen
          onOpenChange={(open) => {
            if (!open) setAsking(null);
          }}
          action={async () => asking.run()}
        />
      ) : null}
    </>
  );
}

// actionItems prepares what a query returned for rendering, given how each one runs.
function actionItems(
  actions: { spec: ActionSpecBase; why: string; disabled: boolean }[],
  running: string,
  question: (spec: ActionSpecBase, disabled: boolean) => string,
  run: (spec: ActionSpecBase) => void
): ActionItem[] {
  return actions.map(({ spec, why, disabled }) => ({
    key: spec.key,
    label: spec.label,
    description: spec.description ?? "",
    reason: why,
    disabled,
    tone: spec.tone,
    question: question(spec, disabled),
    confirmLabel: spec.confirmLabel,
    running: running === spec.key,
    run: () => run(spec),
  }));
}

// RowActions renders what a script registered for one row of a list.
export function RowActions({ resource, target }: { resource: ActionResource; target: ActionTarget }) {
  const actions = useActions({ resource, place: "row", targets: [target] });
  const helpers = useExtras();
  const [running, setRunning] = useState("");
  if (!helpers || actions.length === 0) return null;
  return (
    <ActionControls
      layout="row"
      leading
      actions={actionItems(
        actions,
        running,
        () => "",
        (spec) => {
          setRunning(spec.key);
          void invokeAction(
            spec,
            actionContext(helpers, resource, "row", [target], { refresh: () => void invalidateApi(resourcePath(resource)) })
          ).finally(() => setRunning(""));
        }
      )}
    />
  );
}

// FormActions renders what a script registered for the form a screen shows. It goes
// in FormActionBar's secondary slot, beside the framework's own buttons.
export function FormActions({
  resource,
  targets,
  data,
  save,
}: {
  resource: ActionResource;
  targets: ActionTarget[];
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
}) {
  // The values go to why and confirm as well, so a condition can read what the editor
  // has typed — unsaved edits included — and not just the stored record.
  const actions = useActions({ resource, place: "form", targets, data, save });
  const helpers = useExtras();
  const [running, setRunning] = useState("");
  if (!helpers || actions.length === 0) return null;
  const context = (spec: ActionSpecBase, disabled: boolean) => {
    const ctx = actionContext(helpers, resource, "form", targets, { data, save });
    return disabled ? "" : askConfirm(spec, ctx);
  };
  return (
    <ActionControls
      layout="buttons"
      // Two, not three: a form's action bar is read beside the record it saves.
      limit={2}
      actions={actionItems(actions, running, context, (spec) => {
        setRunning(spec.key);
        void invokeAction(spec, actionContext(helpers, resource, "form", targets, { data, save })).finally(() => setRunning(""));
      })}
    />
  );
}

// BlockActions is what a block offers, drawn beside that block's own move and remove
// buttons. One component per block: each asks the registry for itself, which is also
// what makes a hook legal here at all, since the blocks are a list.
export function BlockActions({
  type,
  block,
  page,
  data,
}: {
  type: string;
  block: ActionTarget;
  page?: ActionTarget;
  data?: Record<string, unknown>;
}) {
  const helpers = useExtras();
  const [running, setRunning] = useState("");
  const views = useBlockActions({ type, block, page, data });
  if (!helpers || views.length === 0) return null;
  return (
    <ActionControls
      layout="row"
      // No confirm: a block header has room for an icon button and a tooltip, not for a
      // question. A block action that needs one should be a form action instead.
      actions={actionItems(views, running, () => "", (spec) => {
        setRunning(spec.key);
        void invokeAction(spec, blockContext(helpers, { block, page, data })).finally(() => setRunning(""));
      })}
    />
  );
}

// RichTextActions is what a rich text field offers, in its own toolbar beside the
// formatting buttons. build is called for each answer and again when one runs, so an
// action that reads the selection reads it as it is at that moment and not as it was
// when the field last re-rendered.
export function RichTextActions({ build }: { build: () => RichText }) {
  const helpers = useExtras();
  const [running, setRunning] = useState("");
  // The editor's selection is not React state: nothing re-renders when it moves, so a
  // why that reads it — "select some text first" — would keep answering from the last
  // render. This re-renders the buttons as the selection changes, which is what makes
  // them come alive when the editor is used.
  const [, setTick] = useState(0);
  useEffect(() => {
    const bump = () => setTick((n) => n + 1);
    document.addEventListener("selectionchange", bump);
    return () => document.removeEventListener("selectionchange", bump);
  }, []);
  const views = useRichTextActions({ field: build() });
  if (!helpers || views.length === 0) return null;
  return (
    <>
      {/* A divider, only when there is something to divide: the field's own buttons are
          on the left of it. */}
      <span className="mx-1 h-5 w-px self-center bg-separator" />
      <ActionControls
        layout="row"
        // keepFocus keeps the editor's selection alive through the press: an action that
        // inserts markup has nothing to insert into if the button takes focus first.
        keepFocus
        // No confirm here either: the toolbar is a row of icon buttons.
        actions={actionItems(views, running, () => "", (spec) => {
          setRunning(spec.key);
          void invokeAction(spec, richTextContext(helpers, build())).finally(() => setRunning(""));
        })}
      />
    </>
  );
}
