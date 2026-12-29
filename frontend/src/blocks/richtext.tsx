// RichTextEditor draws the built-in editor of a rich text, or the one that a script has registered.

import { createContext, createElement, Fragment, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from "react";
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

const AT_ONCE = 4;
let open = 0; // editors on the screen
let near: IntersectionObserver | undefined;
const waiting = new Map<Element, () => void>();

// useTurn lets the first texts of a screen have their editor at once, and the others when they come near the window: each editor takes a
// while, and a page can have a thousand.
function useTurn(host: RefObject<HTMLElement | null>): [isUp: boolean, begin: () => void] {
  const [isUp, setUp] = useState(false);
  useLayoutEffect(() => {
    if (isUp || open < AT_ONCE) {
      open++;
      setUp(true);
      return () => void open--;
    }
    near ??= new IntersectionObserver((seen) => seen.forEach((e) => e.isIntersecting && waiting.get(e.target)?.()), { rootMargin: "1000px" });
    const el = host.current!;
    waiting.set(el, () => setUp(true));
    near.observe(el);
    return () => {
      waiting.delete(el);
      near!.unobserve(el);
    };
  }, [isUp]);
  return [isUp, () => setUp(true)];
}

const DRAWN = "p h2 h3 h4 ul ol li blockquote pre code table tbody tr th td strong em u s a img hr br".split(" ");
const EMPTY = ["img", "hr", "br"];

// drawn is a part of a text that has no editor yet, in the form that it will have there, so that nothing jumps when the editor comes.
// It has the words and these tags, and nothing else of the HTML.
function drawn(node: Node, key: number): ReactNode {
  const tag = node.nodeName.toLowerCase();
  if (tag === "#text") return node.nodeValue;
  if (EMPTY.includes(tag)) return createElement(tag, { key });
  const inside = [...node.childNodes].map(drawn);
  if (!DRAWN.includes(tag)) return <Fragment key={key}>{inside}</Fragment>;
  return createElement(tag, { key }, inside.length ? inside : <br />); // the editor gives an empty line its height as well
}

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
  const [isUp, begin] = useTurn(host);
  const isThere = isUp && !!spec;
  const sketch = useMemo(() => !isThere && [...new DOMParser().parseFromString(html, "text/html").body.childNodes].map(drawn), [isThere, html]);
  const wantsKeyboard = useRef(false);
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
    if (!spec || !isUp) return;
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
  }, [spec, isUp, readOnly, label, JSON.stringify(features)]);

  // The keyboard waits in the box until the editor is in it.
  useEffect(() => {
    if (!spec || !isUp || !wantsKeyboard.current) return;
    wantsKeyboard.current = false;
    const look = () => {
      const text = host.current!.querySelector<HTMLElement>("[contenteditable=true], textarea"); // which an editor of a script may have
      if (text && document.activeElement === host.current) text.focus();
      if (text) waits.disconnect();
    };
    const waits = new MutationObserver(look);
    waits.observe(host.current!, { childList: true, subtree: true });
    look(); // that one may be there at once
    return () => waits.disconnect();
  }, [spec, isUp]);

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
      <div ref={host} className="mt-1 outline-none">
        {!isThere && (
          <div
            data-loading
            {...(spec && {
              role: "textbox",
              "aria-multiline": true,
              "aria-label": label,
              tabIndex: 0,
              onFocus: () => {
                wantsKeyboard.current = true;
                host.current!.tabIndex = -1;
                host.current!.focus({ preventScroll: true });
                begin();
              },
            })}
            className={`rich-text-frame overflow-hidden rounded-2xl border bg-field pt-12 pb-9 max-sm:pt-13 ${spec ? "" : "opacity-60"}`} // still loading
          >
            <div className="rich-text">{sketch}</div>
          </div>
        )}
      </div>
      {createPortal(<RichTextActions build={build} allows={allows} />, actions)}
      {asked?.kind === "link" && <LinkDialog {...asked} />}
      {asked?.kind === "image" && <ImageDialog {...asked} />}
    </>
  );
}
