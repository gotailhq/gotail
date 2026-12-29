// RichTextEditor draws the built-in editor of a rich text, or the one that a script has registered.

import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { RichTextActions } from "../action-buttons";
import { PERM } from "../auth";
import { extras, guard, ownTextEditor, useRegistry, type RichTextEditorSpec, type RichTextHandle } from "../extensions";
import { FormScopeContext, type RichText } from "../actions";
import { useLatest } from "../hooks";
import { useLoaded } from "../opening";
import type { Features } from "../types";
import { ErrorBanner } from "../ui";
import { ImageDialog, LinkDialog, lookUp, uploadImage } from "./link-dialogs";

// Around a field that cannot be edited. A disabled fieldset does not stop contentEditable.
export const ReadOnly = createContext(false);

let builtIn: RichTextEditorSpec | undefined;
export const loadEditor = async () => ownTextEditor() ?? (builtIn ??= (await import("../tiptap/editor")).editor);

const unchanging = () => () => {};

type Asked = { kind: "link" | "image"; now?: string; onClose: (chosen: any) => void };

type Props = { html: string; onChange: (html: string) => void; label: string; name?: string; features?: Features };

export function RichTextEditor({ html, onChange, label, name = "", features }: Props) {
  const readOnly = useContext(ReadOnly);
  const { form } = useContext(FormScopeContext);
  const allows = (feature: string) => (!features?.only || features.only.includes(feature)) && !features?.without?.includes(feature);
  const own = useRegistry().richTextEditor;
  const { part, failed } = useLoaded("text editor", own ?? builtIn, loadEditor);
  const spec = own ?? part;
  const host = useRef<HTMLDivElement>(null);
  const handle = useRef<RichTextHandle>(undefined);
  const value = useRef(html); // what the editor has
  const change = useLatest(onChange);
  const [actions] = useState(() => Object.assign(document.createElement("span"), { className: "contents" }));
  const [asked, setAsked] = useState<Asked | null>(null);

  const send = (next: string) => {
    value.current = next;
    change.current(next);
  };

  useLayoutEffect(() => {
    if (!spec) return;
    const ask = (kind: Asked["kind"]) => (now?: string) =>
      new Promise<any>((answer) => {
        if (kind === "image" && !extras.hasPerm(PERM.mediaView)) {
          extras.toast("err", "Your group may not see images.");
          return answer(null);
        }
        const onClose = (chosen: unknown) => {
          setAsked(null);
          answer(chosen);
        };
        setAsked({ kind, now, onClose });
      });
    let last: ReturnType<typeof uploadImage> = Promise.resolve(null);
    let isHere = true;
    const upload: typeof uploadImage = (file, isIn = () => true) => {
      last = last.then(() => uploadImage(file)); // one after the other
      form?.expect(last, () => isHere && isIn());
      return last;
    };
    const el = host.current!.appendChild(document.createElement("div"));
    handle.current = guard("rich text editor", () =>
      spec.render(el, { value: value.current, onChange: send, label, readOnly, allows, actions, chooseLink: ask("link"), chooseImage: ask("image"), uploadImage: upload, lookUp, extras })
    );
    return () => {
      isHere = false;
      guard("rich text editor", () => handle.current?.destroy());
      handle.current = undefined;
      el.remove();
    };
  }, [spec, readOnly, label, JSON.stringify(features)]);

  const discards = useSyncExternalStore(form?.observe ?? unchanging, () => form?.discards ?? 0);
  const discarded = useRef(discards);
  useEffect(() => {
    if (html === value.current && discards === discarded.current) return;
    value.current = html;
    discarded.current = discards;
    guard("rich text editor", () => handle.current?.setValue(html));
  }, [html, discards]);

  // What a registered action is given.
  const build = (): RichText => ({
    name,
    html: value.current,
    selection: guard("rich text editor", () => handle.current?.selection()) ?? "",
    setHTML: (next) => {
      handle.current?.setValue(next);
      send(next);
    },
    insert: (piece) => handle.current?.insert(piece),
  });

  if (failed) return <ErrorBanner>The editor could not be loaded. Reload the page to try again.</ErrorBanner>;
  return (
    <>
      <div ref={host} className="mt-1">
        {!spec && <div className="late h-48 animate-pulse rounded-2xl bg-surface-secondary" />}
      </div>
      {createPortal(<RichTextActions build={build} allows={allows} />, actions)}
      {asked?.kind === "link" && <LinkDialog {...asked} />}
      {asked?.kind === "image" && <ImageDialog {...asked} />}
    </>
  );
}
