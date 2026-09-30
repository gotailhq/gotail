// The parts of the admin that show what a script registered for a screen: a row's
// icons in a list, the buttons in a selection toolbar, and the buttons in a form's
// action bar.
//
// They are components rather than something each screen builds itself, so the busy
// state, the confirmation and the error toast are the same everywhere, and wiring a
// screen is one line. They are also where the "one or two actions stay buttons, more
// of them become a menu" rule lives, so every place that offers actions keeps the
// same shape however many a script registers.
import { useState, type Key } from "react";
import { Button, Description, Dropdown, Label } from "@heroui/react";

import {
  ExtensionIcon,
  actionContext,
  askConfirm,
  invokeAction,
  useActions,
  useExtras,
  type ActionResource,
  type ActionSpec,
  type ActionTarget,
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

// AS_BUTTONS is how many actions of one place still fit as buttons. Beyond it they
// move into a menu: a list row and an action bar stay readable no matter how many a
// script registers.
const AS_BUTTONS = 2;

// ActionControls renders the actions of one place: buttons while there are one or
// two, and a single menu once there are more. Every place that offers an extension
// action goes through here, so a row, a toolbar and a form behave the same.
export function ActionControls({
  actions,
  layout,
  variant = "tertiary",
  groupDisabled = false,
}: {
  actions: ActionItem[];
  // "row" is a list's actions cell, where buttons are icons; "buttons" is a toolbar
  // or an action bar, where they carry their label.
  layout: "row" | "buttons";
  variant?: "tertiary" | "secondary";
  // True while something else on the screen is running, so nothing is offered twice.
  groupDisabled?: boolean;
}) {
  if (actions.length === 0) return null;
  if (actions.length > AS_BUTTONS) {
    return <ActionMenu actions={actions} layout={layout} variant={variant} groupDisabled={groupDisabled} />;
  }
  return (
    <>
      {actions.map((item) => (
        <ActionButton key={item.key} item={item} layout={layout} variant={variant} groupDisabled={groupDisabled} />
      ))}
    </>
  );
}

function ActionButton({
  item,
  layout,
  variant,
  groupDisabled,
}: {
  item: ActionItem;
  layout: "row" | "buttons";
  variant: "tertiary" | "secondary";
  groupDisabled: boolean;
}) {
  const blocked = groupDisabled || item.disabled;
  // The line worth reading: what it does, or — when it cannot run — why not.
  const hint = item.reason || item.description;
  if (layout === "row") {
    return (
      <IconAction
        label={item.label}
        hint={hint}
        icon={<ExtensionIcon className="size-4" />}
        isDisabled={blocked || item.running}
        onPress={item.run}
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
        icon={<ExtensionIcon className="size-4" />}
        action={async () => item.run()}
      />
    );
  }
  return (
    <span className="inline-flex" title={hint || undefined}>
      <Button
        type="button"
        size="sm"
        variant={item.tone === "danger" ? "danger-soft" : variant}
        isPending={item.running}
        isDisabled={blocked || item.running}
        onPress={item.run}
      >
        <ExtensionIcon className="size-4" />
        {item.label}
      </Button>
    </span>
  );
}

// ActionMenu is the shape a place takes once it has more than AS_BUTTONS actions:
// one trigger, and the actions inside. A disabled action carries its reason as the
// item's description, which is where there is finally room for it.
function ActionMenu({
  actions,
  layout,
  variant,
  groupDisabled,
}: {
  actions: ActionItem[];
  layout: "row" | "buttons";
  variant: "tertiary" | "secondary";
  groupDisabled: boolean;
}) {
  const [asking, setAsking] = useState<ActionItem | null>(null);
  const busy = groupDisabled || actions.some((item) => item.running);

  const choose = (key: Key) => {
    const item = actions.find((candidate) => candidate.key === key);
    if (!item || busy || item.disabled) return;
    // A confirmation opens the same dialog the buttons use, driven from here: the
    // menu is closing, so there is no trigger button to hang it on.
    if (item.question) setAsking(item);
    else item.run();
  };

  return (
    <>
      <Dropdown>
        {layout === "row" ? (
          <span className="inline-flex" title="More actions">
            <Button
              size="sm"
              type="button"
              variant="ghost"
              className="gotail-menu-trigger size-8 min-w-8 rounded-full p-0"
              aria-label="More actions"
              isDisabled={busy}
            >
              <EllipsisIcon className="size-4" />
            </Button>
          </span>
        ) : (
          <Button
            type="button"
            size="sm"
            variant={variant}
            className="gotail-menu-trigger"
            isDisabled={busy}
          >
            More
            <ChevronDownIcon className="size-4" />
          </Button>
        )}
        <Dropdown.Popover placement="bottom end">
          <Dropdown.Menu aria-label="More actions" onAction={choose}>
            {actions.map((item) => (
              <Dropdown.Item
                key={item.key}
                id={item.key}
                textValue={item.label}
                isDisabled={busy || item.disabled}
                className="flex flex-row items-start gap-2"
              >
                {/* The icon the buttons carry, so a place that collapsed into a menu
                    does not read as a plainer list than one that did not. */}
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
        </Dropdown.Popover>
      </Dropdown>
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
  actions: { spec: ActionSpec; why: string; disabled: boolean }[],
  running: string,
  question: (spec: ActionSpec, disabled: boolean) => string,
  run: (spec: ActionSpec) => void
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
  const context = (spec: ActionSpec, disabled: boolean) => {
    const ctx = actionContext(helpers, resource, "form", targets, { data, save });
    return disabled ? "" : askConfirm(spec, ctx);
  };
  return (
    <ActionControls
      layout="buttons"
      actions={actionItems(actions, running, context, (spec) => {
        setRunning(spec.key);
        void invokeAction(spec, actionContext(helpers, resource, "form", targets, { data, save })).finally(() => setRunning(""));
      })}
    />
  );
}
