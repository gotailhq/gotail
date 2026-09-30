// The parts of the admin that show what a script registered for a screen: a row's
// icons in a list, and the buttons in a form's action bar.
//
// They are components rather than something each screen builds itself, so the busy
// state, the confirmation and the error toast are the same everywhere, and wiring a
// screen is one line.
import { useState } from "react";
import { Button } from "@heroui/react";

import {
  ExtensionIcon,
  actionContext,
  askConfirm,
  invokeAction,
  useActions,
  useExtras,
  type ActionResource,
  type ActionTarget,
} from "./extensions";
import { invalidateApi } from "./query";
import { ConfirmAction, IconAction } from "./ui";

// resourcePath is where a resource's list lives in the JSON API, so a row action
// can refresh it.
function resourcePath(resource: ActionResource): string {
  return resource === "groups" ? "/roles" : `/${resource}`;
}

// RowActions renders what a script registered for one row of a list.
export function RowActions({ resource, target }: { resource: ActionResource; target: ActionTarget }) {
  const actions = useActions({ resource, place: "row", targets: [target] });
  const helpers = useExtras();
  const [running, setRunning] = useState("");
  if (!helpers || actions.length === 0) return null;
  return (
    <>
      {actions.map(({ spec, why, disabled }) => (
        // The reason goes into the label: IconAction titles itself with the label, so
        // a title on a wrapper around it would be shadowed — and a screen reader gets
        // it too, which is where a disabled icon button is otherwise silent.
        <IconAction
          key={spec.key}
          label={why ? `${spec.label} — ${why}` : spec.label}
          icon={<ExtensionIcon className="size-4" />}
          isDisabled={running !== "" || disabled}
          onPress={() => {
            setRunning(spec.key);
            void invokeAction(
              spec,
              actionContext(helpers, resource, "row", [target], { refresh: () => void invalidateApi(resourcePath(resource)) })
            ).finally(() => setRunning(""));
          }}
        />
      ))}
    </>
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
  return (
    <>
      {actions.map(({ spec, why, disabled }) => {
        const ctx = actionContext(helpers, resource, "form", targets, { data, save });
        const run = () => {
          setRunning(spec.key);
          void invokeAction(spec, ctx).finally(() => setRunning(""));
        };
        // A confirmation is only worth asking when the action could run: a disabled
        // button says why instead.
        const question = disabled ? "" : askConfirm(spec, ctx);
        return (
          <span key={spec.key} className="inline-flex" title={why || undefined}>
            {question ? (
              <ConfirmAction
                title={spec.label}
                body={question}
                label={spec.label}
                confirmLabel={spec.confirmLabel ?? spec.label}
                danger={spec.tone === "danger"}
                icon={<ExtensionIcon className="size-4" />}
                action={async () => run()}
              />
            ) : (
              <Button
                type="button"
                size="sm"
                variant={spec.tone === "danger" ? "danger-soft" : "tertiary"}
                isPending={running === spec.key}
                isDisabled={running !== "" || disabled}
                onPress={run}
              >
                <ExtensionIcon className="size-4" />
                {spec.label}
              </Button>
            )}
          </span>
        );
      })}
    </>
  );
}
