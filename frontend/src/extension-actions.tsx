// The buttons and menus for actions that scripts registered (see extensions.tsx).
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

// resourcePath is a resource's path in the JSON API, where groups are called roles.
function resourcePath(resource: ActionResource): string {
  return resource === "groups" ? "/roles" : `/${resource}`;
}

export type ActionItem = {
  key: string;
  label: string;
  description: string;
  // Why the action cannot run, or "". It is shown in place of the description.
  reason: string;
  disabled: boolean;
  tone?: ActionSpec["tone"];
  // The question to ask before running, or "".
  question: string;
  confirmLabel?: string;
  running: boolean;
  run: () => void;
};

// DEFAULT_LIMIT is how many actions are shown as buttons before a menu takes over.
const DEFAULT_LIMIT = 3;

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
  // The buttons are icons in "row" and carry their label in "buttons".
  layout: "row" | "buttons";
  variant?: "tertiary" | "secondary";
  limit?: number;
  // leading puts the actions before the row's own buttons.
  leading?: boolean;
  // keepFocus stops a press from taking the focus, and with it the selection, out of a
  // rich text field.
  keepFocus?: boolean;
  // True while something else on the screen is running.
  groupDisabled?: boolean;
}) {
  if (actions.length === 0) return null;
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
  className?: string;
  keepFocus?: boolean;
}) {
  const blocked = groupDisabled || item.disabled;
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
        <span className="hidden sm:inline">{item.label}</span>
      </Button>
    </span>
  );
}

// ActionMenu puts a row's actions in a menu. In a bar the first one stays a button.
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
    // The menu closes now, so the dialog is opened from state and not by a trigger.
    if (item.question) setAsking(item);
    else item.run();
  };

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

// FormActions goes in FormActionBar's secondary slot.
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
      limit={2}
      actions={actionItems(actions, running, context, (spec) => {
        setRunning(spec.key);
        void invokeAction(spec, actionContext(helpers, resource, "form", targets, { data, save })).finally(() => setRunning(""));
      })}
    />
  );
}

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
      actions={actionItems(views, running, () => "", (spec) => {
        setRunning(spec.key);
        void invokeAction(spec, blockContext(helpers, { block, page, data })).finally(() => setRunning(""));
      })}
    />
  );
}

// RichTextActions calls build again when an action runs, so that the action gets the
// selection of that moment.
export function RichTextActions({ build }: { build: () => RichText }) {
  const helpers = useExtras();
  const [running, setRunning] = useState("");
  // The selection is not React state, so render again when it changes: a when or why may
  // depend on it.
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
      <span className="mx-1 h-5 w-px self-center bg-separator" />
      <ActionControls
        layout="row"
        keepFocus
        actions={actionItems(views, running, () => "", (spec) => {
          setRunning(spec.key);
          void invokeAction(spec, richTextContext(helpers, build())).finally(() => setRunning(""));
        })}
      />
    </>
  );
}
