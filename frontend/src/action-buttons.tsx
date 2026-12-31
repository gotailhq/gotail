// The buttons and menus for actions that scripts registered (see actions.ts).
import { useContext, useEffect, useRef, useState, type Key, type ReactNode } from "react";
import { Button, ButtonGroup, Description, Dropdown, Label } from "@heroui/react";

import { FormScopeContext, actionContext, askConfirm, invokeAction, scopeContext, useActions, useBlockActions, useFormActions, useRichTextActions } from "./actions";
import type { ActionContext, ActionQuery, ActionResource, ActionSpecBase, ActionTarget, ActionView, FormScope, RichText } from "./actions";
import { IconAction, NEW_TAB } from "./buttons";
import { ConfirmDialog } from "./confirm";
import { ChevronDownIcon, EllipsisIcon, ExtensionIcon } from "./icons";
import { invalidateApi } from "./query";

// resourcePath is a resource's path in the JSON API, where groups are called roles.
function resourcePath(resource: ActionResource): string {
  return resource === "groups" ? "/roles" : `/${resource}`;
}

type ActionItem = {
  spec: ActionSpecBase;
  // Why the action cannot run, or "". It is shown in place of the description.
  reason: string;
  disabled: boolean;
  running: boolean;
  press: () => Press;
};

type Press = { question: string; run: () => void };

// OwnAction is one of GoTail's, below those of scripts in the same menu.
export type OwnAction = {
  label: string;
  icon: ReactNode;
  isDanger?: boolean;
  why?: string; // it cannot be used now
  href?: string;
  onPress?: () => void;
};

export function ActionControls({
  actions,
  own,
  of,
  layout,
  variant = "tertiary",
  limit = 3,
  leading = false,
  keepFocus = false,
  groupDisabled = false,
}: {
  actions: ActionItem[];
  own?: OwnAction[]; // everything is in one menu then
  of?: string; // what they act on, for a screen reader
  layout: "row" | "buttons";
  variant?: "tertiary" | "secondary";
  limit?: number;
  // leading puts the actions before the row's own buttons.
  leading?: boolean;
  // keepFocus leaves the focus, and with it the selection, in a rich text field.
  keepFocus?: boolean;
  // True while something else on the screen is running.
  groupDisabled?: boolean;
}) {
  const [asking, setAsking] = useState<({ item: ActionItem } & Press) | null>(null);
  // A confirmed action waits until the dialog is gone, because nothing behind it can be edited.
  const confirmed = useRef<() => void>(undefined);
  useEffect(() => {
    if (asking) return;
    confirmed.current?.();
    confirmed.current = undefined;
  }, [asking]);
  if (actions.length === 0 && !own) return null;
  const press = (item: ActionItem) => {
    const pressed = item.press();
    if (pressed.question) setAsking({ item, ...pressed });
    else pressed.run();
  };
  const shared = { of, layout, variant, groupDisabled, keepFocus, press };
  return (
    <span className={`inline-flex items-center gap-1 ${leading ? "order-first" : ""}`}>
      {own || actions.length > limit ? (
        <ActionMenu actions={actions} own={own} {...shared} />
      ) : (
        actions.map((item) => <ActionButton key={item.spec.key} item={item} {...shared} />)
      )}
      {asking && (
        <ConfirmDialog
          title={asking.item.spec.label}
          body={asking.question}
          confirmLabel={asking.item.spec.confirmLabel ?? asking.item.spec.label}
          danger={asking.item.spec.tone === "danger"}
          isOpen
          onOpenChange={(open) => !open && setAsking(null)}
          action={() => {
            confirmed.current = asking.run;
          }}
        />
      )}
    </span>
  );
}

type Shared = {
  of?: string;
  layout: "row" | "buttons";
  variant: "tertiary" | "secondary";
  groupDisabled: boolean;
  keepFocus: boolean;
  press: (item: ActionItem) => void;
};

function ActionButton({ item, of, layout, variant, groupDisabled, keepFocus, press }: Shared & { item: ActionItem }) {
  const { label, description, tone } = item.spec;
  const blocked = groupDisabled || item.disabled || item.running;
  const hint = item.reason || description;
  if (layout === "row") {
    return (
      <IconAction
        label={label}
        of={of}
        hint={hint}
        icon={<ExtensionIcon className="size-3.5 sm:size-4" />}
        variant={tone === "danger" ? "danger-soft" : "ghost"}
        isDisabled={blocked}
        onPress={() => press(item)}
        onMouseDown={keepFocus ? (e) => e.preventDefault() : undefined}
      />
    );
  }
  return (
    <span className="inline-flex" title={hint || undefined}>
      <Button
        type="button"
        size="sm"
        variant={tone === "danger" ? "danger-soft" : variant}
        aria-label={label}
        isPending={item.running}
        isDisabled={blocked}
        onPress={() => press(item)}
      >
        <ExtensionIcon className="size-3.5 sm:size-4" />
        <span className="bar-label hidden sm:inline">{label}</span>
      </Button>
    </span>
  );
}

// ActionMenu puts a row's actions in a menu. In a bar the first one stays a button.
function ActionMenu({ actions, own, press, ...shared }: Shared & { actions: ActionItem[]; own?: OwnAction[] }) {
  const { of, layout, variant, groupDisabled, keepFocus } = shared;
  const busy = groupDisabled || actions.some((item) => item.running);
  const first = layout === "buttons" ? actions[0] : undefined;
  const inMenu = first ? actions.slice(1) : actions;
  const name = own ? "Actions" : "More actions"; // the others are buttons

  const choose = (key: Key) => {
    const item = inMenu.find((candidate) => candidate.spec.key === key);
    if (item && !busy && !item.disabled) press(item);
  };

  const menu = (
    <Dropdown.Menu aria-label={name} onAction={choose}>
      {inMenu.map((item) => (
        <Dropdown.Item
          key={item.spec.key}
          id={item.spec.key}
          textValue={item.spec.label}
          isDisabled={busy || item.disabled}
          className="flex flex-row items-start gap-2"
        >
          <ExtensionIcon className="mt-0.5 size-4 shrink-0" />
          <span className="flex flex-col items-start gap-1">
            <Label>{item.spec.label}</Label>
            {(item.reason || item.spec.description) && <Description>{item.reason || item.spec.description}</Description>}
          </span>
        </Dropdown.Item>
      ))}
      {own?.map(({ label, icon, isDanger, why, href, onPress }) => (
        <Dropdown.Item key={label} id={label} textValue={label} isDisabled={!!why} variant={isDanger ? "danger" : "default"} {...(href ? { href, ...NEW_TAB } : { onAction: onPress })}>
          {icon}
          <span className="flex min-w-0 flex-col items-start">
            <Label>{label}</Label>
            {why && <Description>{why}</Description>}
          </span>
        </Dropdown.Item>
      ))}
    </Dropdown.Menu>
  );

  if (layout === "row") {
    return (
      <span className="inline-flex" title={name} onMouseDown={keepFocus ? (e) => e.preventDefault() : undefined}>
        <Dropdown>
          <Button
            size="sm"
            type="button"
            variant="ghost"
            className="gotail-menu-trigger size-8 min-w-8 rounded-full p-0"
            aria-label={of ? `${name}: ${of}` : name}
            isDisabled={busy}
          >
            <EllipsisIcon className="size-3.5 sm:size-4" />
          </Button>
          <Dropdown.Popover placement="bottom end">{menu}</Dropdown.Popover>
        </Dropdown>
      </span>
    );
  }
  return (
    <ButtonGroup size="sm" variant={variant}>
      <ActionButton item={actions[0]} press={press} {...shared} />
      <Dropdown>
        <Button
          type="button"
          size="sm"
          variant={variant}
          className="gotail-menu-trigger"
          aria-label="More actions"
          isDisabled={busy}
        >
          <ButtonGroup.Separator />
          <ChevronDownIcon className="gotail-menu-chevron size-3.5 sm:size-4" />
        </Button>
        <Dropdown.Popover placement="bottom end">{menu}</Dropdown.Popover>
      </Dropdown>
    </ButtonGroup>
  );
}

type Reports = {
  onRunning?: (key: string) => void; // "" when it is done
  onResults?: (results: unknown[]) => void;
};

// useActionItems gives an action the context of the moment its button is pressed.
export function useActionItems(views: ActionView[], context: () => ActionContext, { onRunning, onResults }: Reports = {}): ActionItem[] {
  const [running, setRunning] = useState("");
  const show = (key: string) => {
    setRunning(key);
    onRunning?.(key);
  };
  return views.map(({ spec, why, disabled }) => ({
    spec,
    reason: why,
    disabled,
    running: running === spec.key,
    press: () => {
      const ctx = context();
      const run = () => {
        show(spec.key);
        void invokeAction(spec, ctx).then((results) => {
          show("");
          if (results) (onResults ?? ((r) => toastRefusal(spec, ctx, r)))(results);
        });
      };
      return { question: askConfirm(spec, ctx), run };
    },
  }));
}

function toastRefusal(spec: ActionSpecBase, ctx: ActionContext, results: unknown[]) {
  const refused = (results as { ok?: boolean; error?: string }[]).find((r) => r.ok === false);
  if (refused) ctx.toast("err", refused.error || `${spec.label} failed`);
}

// RowActions are the actions of scripts. With own ones as well, all of them are in one menu, for a card with no room for buttons.
export function RowActions({
  resource,
  target,
  own,
  isDisabled,
  ...reports
}: { resource: ActionResource; target: ActionTarget; own?: OwnAction[]; isDisabled?: boolean } & Reports) {
  const refresh = () => void invalidateApi(resourcePath(resource));
  const query: ActionQuery = { resource, place: "row", targets: [target], refresh };
  const items = useActionItems(useActions(query), () => actionContext(query), reports);
  return <ActionControls layout="row" of={target.label} leading groupDisabled={isDisabled} actions={items} own={own} />;
}

export function FormActions(scope: FormScope) {
  const items = useActionItems(useFormActions(scope), () => scopeContext(scope));
  return <ActionControls layout="buttons" limit={2} actions={items} />;
}

// ScopedForm is a screen's form. locked is for one that closes after a save.
export function ScopedForm({ id, scope, locked, children }: { id: string; scope: FormScope; locked?: boolean; children: ReactNode }) {
  return (
    <form
      id={id}
      inert={locked}
      noValidate // the server says what is wrong: a browser takes /contact for no address
      onSubmit={(e) => {
        e.preventDefault();
        void scope.save?.();
      }}
    >
      <FormScopeContext.Provider value={scope}>{children}</FormScopeContext.Provider>
    </form>
  );
}

export function BlockActions({ read }: { read: () => ActionTarget }) {
  const scope = useContext(FormScopeContext);
  const items = useActionItems(useBlockActions(read), () => scopeContext(scope, { blocks: [read()] }));
  return <ActionControls layout="row" of={read().label} actions={items} />;
}

export function RichTextActions({ build, allows }: { build: () => RichText; allows: (key: string) => boolean }) {
  const scope = useContext(FormScopeContext);
  const offered = useRichTextActions(build).filter(({ spec }) => allows(spec.key));
  const items = useActionItems(offered, () => scopeContext(scope, { richText: build() }));
  if (items.length === 0) return null;
  return (
    <>
      <span className="mx-1 h-5 w-px self-center bg-separator" />
      <ActionControls layout="row" keepFocus actions={items} />
    </>
  );
}
