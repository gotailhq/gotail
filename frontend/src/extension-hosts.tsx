// The places where a script draws: its pages, cards, slots and editors.

import { useEffect, useMemo, useRef } from "react";
import { Card } from "@heroui/react";
import { useLocation } from "react-router-dom";
import { useCan } from "./auth";
import { type BlockEditorSpec, type CardSpec, type Cleanup, extras, type FieldEditorSpec, guard, type NavSpec, publish, type SlotSpec, useRegistry } from "./extensions";
import { useLatest, useOutside } from "./hooks";
import { NotFoundPage } from "./pages/not-found";
import type { FieldView } from "./types";
import { PageHeader } from "./ui";

// useHost gives a script an element to draw in, once per spec and turn: a re-render keeps what is typed there.
function useHost(what: string, spec: unknown, draw: (el: HTMLElement) => Cleanup, turn = 0) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const host = ref.current;
    if (!host) return;
    const el = host.appendChild(document.createElement("div"));
    const cleanup = guard(what, () => draw(el));
    return () => {
      if (typeof cleanup === "function") guard(what, cleanup);
      el.remove();
    };
  }, [spec, turn]);
  return ref;
}

// Slot is a named place a script can add to. Memoize ctx: a new object clears the slot and
// renders it again.
export function Slot({ name, ctx }: { name: string; ctx?: Record<string, unknown> }) {
  const slots = useRegistry().slots.get(name) ?? [];
  return slots.map((slot, i) => <SlotPart key={i} name={name} slot={slot} ctx={ctx} />);
}

function SlotPart({ name, slot, ctx }: { name: string; slot: SlotSpec; ctx?: Record<string, unknown> }) {
  const spec = useMemo(() => ({ slot, ctx }), [slot, ctx]);
  return <div ref={useHost(`slot "${name}"`, spec, (el) => slot(el, { ...ctx, ...extras }))} />;
}

export function ExtensionCards() {
  const reg = useRegistry();
  if (reg.cards.length === 0) return null;
  return (
    <div className="mb-8 grid gap-4">
      {reg.cards.map((card) => (
        <ExtensionCard key={card.title} card={card} />
      ))}
    </div>
  );
}

function ExtensionCard({ card }: { card: CardSpec }) {
  const host = useHost(`card "${card.title}"`, card, (el) => card.render(el, extras));
  return (
    <Card>
      <Card.Header>
        <Card.Title render={(props) => <h2 {...props} />}>{card.title}</Card.Title>
      </Card.Header>
      <Card.Content>
        <div ref={host} />
      </Card.Content>
    </Card>
  );
}

// ExtensionRoute renders a registered nav entry's page, or the not-found screen.
export function ExtensionRoute() {
  const { pathname } = useLocation();
  const reg = useRegistry();
  const held = useCan();
  const item = reg.nav.find((n) => n.render && stripSlash(n.to) === stripSlash(pathname) && held(n.perm));
  if (!item) return <NotFoundPage />;
  return <ExtensionPage item={item} />;
}

function ExtensionPage({ item }: { item: NavSpec }) {
  const host = useHost(`page "${item.label}"`, item, (el) => item.render?.(el, extras));
  return (
    <>
      <PageHeader title={item.label} />
      <div ref={host} />
    </>
  );
}

function stripSlash(p: string) {
  return p.replace(/\/+$/, "");
}

// ExtensionEditor draws a script's editor, and draws it again when value has changed elsewhere. view is
// the field of a form; a block has none.
export function ExtensionEditor({ spec, view, value, onChange }: { spec: BlockEditorSpec | FieldEditorSpec; view?: FieldView; value: unknown; onChange: (v: any) => void }) {
  const [changes, sent] = useOutside(value);
  const send = useLatest((v: unknown) => {
    const text = v === null || v === undefined || Number.isNaN(v) ? "" : String(v);
    const next = view?.kind === "checkbox" ? (v ? "1" : "") : view ? text : v; // as the form keeps it
    sent(next);
    onChange(next);
  });
  const host = useHost(view ? "field editor" : "block editor", spec, (el) => spec.render(el, { value, view, onChange: (v) => send.current(v), extras }), changes);
  return <div ref={host} className={view ? undefined : "mt-1"} />;
}

export const useBlockEditor = (type: string) => useRegistry().editors.get(type);

export const useFieldEditor = (kind: string) => useRegistry().fieldEditors.get(kind);

export function useScreenWatch() {
  const { pathname } = useLocation();
  useEffect(() => {
    publish("screen", { path: pathname });
  }, [pathname]);
}
