// A list of snippets that one types, such as tags: what is there already is offered, and anything else is added as a new one.

import { type KeyboardEvent, useContext, useEffect, useId, useRef, useState } from "react";
import { Button, Modal, Popover } from "@heroui/react";
import { Link } from "react-router-dom";
import { FormScopeContext } from "../actions";
import { api, ApiError, SIGNED_OUT } from "../api";
import { PERM, useCan } from "../auth";
import { NEW_TAB } from "../buttons";
import { useTyped } from "../confirm";
import { snippetChoices, tagsPath } from "./chooserdata";
import { type RefListProps, useItems } from "./ref-list";
import { ReadOnly } from "./richtext";
import { SnippetCreatePanel } from "./snippet-chooser";
import { howMany } from "../form-layout";
import { quoted } from "../format";
import { reasonOf, useLatest } from "../hooks";
import { CloseIcon, PlusIcon } from "../icons";
import { fetchApiQuery, invalidateApi, useApiQuery } from "../query";
import { useEdits } from "../unsaved";

const TYPING_MS = 150;
const NONE = -1;

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

type Tag = { id: number; title: string };
type Found = { rows: { id: number; cells: string[] }[]; total: number };

export function TagField({ ids, onChange, label, limits, table, by }: RefListProps & { table: string; by: string }) {
  const isReadOnly = useContext(ReadOnly);
  const canAdd = useCan()(PERM.snippetCreate);
  const { mayView, itemOf, isGone, learn } = useItems("snippet", table, ids, snippetChoices, by);
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  const [isOpen, setOpen] = useState(false);
  const [at, setAt] = useState(NONE); // what the arrow keys or the mouse have marked
  const [coming, setComing] = useState<string[]>([]); // the words that the server has not answered yet
  const [refused, setRefused] = useState("");
  const [form, setForm] = useState(""); // the title of a new entry that needs more than that
  const [said, say] = useState("");
  const listId = useId();
  const input = useRef<HTMLInputElement>(null);
  const latest = useLatest(ids);
  const words = text.trim();
  useEdits(() => !!words); // somebody has forgotten Enter
  const isFull = ids.length >= (limits.max ?? Infinity);

  useEffect(() => {
    const timer = setTimeout(() => setQ(words), TYPING_MS);
    return () => clearTimeout(timer);
  }, [words]);
  const { data, isPlaceholderData } = useApiQuery<Found>(tagsPath(table, by, q), { enabled: isOpen && mayView, placeholderData: (rows) => rows });
  const isCurrent = !!data && !isPlaceholderData && q === words; // and no answer to fewer letters
  const found = (data ? snippetChoices(data).items : []).filter(({ title }) => isCurrent || title.toLowerCase().includes(words.toLowerCase()));
  const offered: (Tag | { id: 0; title: string })[] = found.filter(({ id }) => !ids.includes(id));
  const exact = isCurrent ? found.find(({ title }) => same(title, words)) : undefined;
  if (words && isCurrent && !exact && canAdd) offered.push({ id: 0, title: words });
  const active = at !== NONE ? Math.min(at, offered.length - 1) : isCurrent ? 0 : NONE;
  const isShown = isOpen && mayView && !isFull && offered.length > 0;

  const nameOf = (id: number) => itemOf(id)?.title ?? (isGone(id) ? "Deleted" : mayView ? "…" : `#${id}`);
  const [box, list] = [useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null)];

  const clear = () => {
    setText("");
    setQ("");
    setAt(NONE);
    setRefused("");
    setOpen(false);
  };
  const hasRoom = (title: string) => {
    const isThere = latest.current.length < (limits.max ?? Infinity);
    if (!isThere) setRefused(`There is no room for “${title}”.`);
    return isThere;
  };
  const put = (tag: Tag) => {
    learn(tag);
    if (latest.current.includes(tag.id) || !hasRoom(tag.title)) return;
    onChange((latest.current = [...latest.current, tag.id]));
    say(`${tag.title} added`);
  };
  const find = async (title: string, isNew = false) => {
    const { rows, total } = isNew ? await api.get<Found>(tagsPath(table, by, title)) : await fetchApiQuery<Found>(tagsPath(table, by, title));
    return snippetChoices({ rows, total }).items.find((item) => same(item.title, title));
  };
  async function add(title: string) {
    if (!hasRoom(title)) return; // and no entry that nobody uses
    try {
      const { id } = await api.post<{ id: number }>(`/snippets/${table}`, { [by]: title });
      put({ id, title });
      void invalidateApi(`/snippets/${table}`);
    } catch (err) {
      if (err instanceof ApiError && err.fields.some((name) => name !== by)) return setForm(title);
      const there = err instanceof ApiError && err.fields.length > 0 && (await find(title, true).catch(() => undefined)); // somebody else has added it a moment ago
      if (!there) throw err;
      put(there);
    }
  }
  // bring clears the field, so that one can type on, and gives the words back when they are refused. One after the other, or they would
  // change places.
  const { form: page } = useContext(FormScopeContext); // or another form that the field is in
  const queue = useRef(Promise.resolve());
  const bring = (title: string, get: () => unknown) => {
    clear();
    setComing((all) => [...all, title]);
    queue.current = queue.current.then(async () => void (await get())).catch((err) => {
      const why = reasonOf(err, "It could not be added.");
      const isTyping = !!input.current?.value; // the next one, so there is no room for this one
      if (!isTyping) setText(title);
      setRefused(why === SIGNED_OUT ? "" : isTyping ? `“${title}” was not added. ${why}` : why); // SignInAgain says that, and it would still be here after it
    });
    page?.expect(queue.current.then(() => true), () => true, "tag"); // or a save right after it would be without it
    void queue.current.then(() => setComing((all) => all.filter((other) => other !== title)));
  };
  const choose = (tag: Tag) => bring(tag.title, () => (tag.id ? put(tag) : add(tag.title)));
  const remove = (id: number) => {
    onChange((latest.current = latest.current.filter((other) => other !== id)));
    say(`${nameOf(id)} removed`);
    requestAnimationFrame(() => input.current?.focus()); // a full list has none until then
  };

  // Enter takes what is marked. Whoever is quicker than the answer, or has closed the list, sees nothing marked and gets just what is typed.
  const enter = () => {
    if (exact) choose(exact);
    else if (isShown && active !== NONE) choose(offered[active]);
    else take(words);
  };
  const take = (words: string) =>
    bring(words, async () => {
      const there = await find(words);
      if (there) put(there);
      else if (canAdd) await add(words);
      else throw new ApiError(404, `There is no “${words}”.`);
    });

  // type is for what is in the field now. A comma ends a tag there as its key does: a phone does not say which key it was, and a list
  // that is pasted has several.
  const type = (value: string) => {
    if (words && value === `${text},`) return enter();
    const ended = value.split(",");
    const rest = ended.pop()!;
    for (const word of ended) if (word.trim()) take(word.trim());
    setText(ended.length > 0 ? rest.trimStart() : rest);
    setAt(NONE);
    setRefused("");
    say("");
    setOpen(rest.trim() !== "");
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return;
    if (e.key === "Enter" || e.key === ",") {
      e.preventDefault(); // or Enter would send the form
      if (words) enter();
      else if (e.key === "Enter" && isShown && active !== NONE) choose(offered[active]);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (!isShown) {
        setAt(0);
        return setOpen(true);
      }
      setAt((e.key === "ArrowDown" ? active + 1 : Math.max(active, 0) - 1 + offered.length) % offered.length);
      requestAnimationFrame(() => list.current?.querySelector("[aria-selected=true]")?.scrollIntoView({ block: "nearest" })); // a low window has no room for all
    } else if (e.key === "Escape" && isShown) {
      e.preventDefault();
      e.stopPropagation(); // and a dialog around it stays
      setOpen(false);
    } else if (e.key === "Backspace" && !text && !e.repeat && ids.length > 0) {
      remove(ids[ids.length - 1]); // and not when somebody still holds the key that has deleted a word
    }
  };

  return (
    <div className="mt-1">
      <div
        ref={box}
        onMouseDown={(e) => {
          if ((e.target as Element).closest("button, a, input")) return;
          e.preventDefault();
          input.current?.focus();
        }}
        className={`tag-field flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border bg-field px-2 py-1.5 ${isReadOnly ? "border-border" : "cursor-text border-border focus-within:border-focus focus-within:ring-1 focus-within:ring-focus"}`}
      >
        <ul aria-label={label} className="contents">
          {ids.map((id) => (
            <li key={id} className={`flex max-w-full items-center gap-0.5 rounded-md py-0.5 pl-2 text-sm font-medium ${isReadOnly ? "pr-2" : "pr-0.5"} ${isGone(id) ? "bg-danger-soft text-danger-soft-foreground" : "bg-accent-soft text-accent-soft-foreground"}`}>
              {itemOf(id) ? (
                <Link to={`/snippets/${table}/${id}`} {...NEW_TAB} tabIndex={-1} className="truncate hover:underline">
                  {nameOf(id)}
                </Link>
              ) : (
                <span className="truncate">{nameOf(id)}</span>
              )}
              {!isReadOnly && (
                <button type="button" aria-label={`Remove: ${nameOf(id)}`} title="Remove" onClick={() => remove(id)} className="grid size-6 shrink-0 cursor-pointer place-items-center rounded-md hover:bg-surface/60 focus-visible:outline-2 focus-visible:outline-focus">
                  <CloseIcon className="size-3.5" />
                </button>
              )}
            </li>
          ))}
          {coming.map((title) => (
            <li key={title} className="max-w-full truncate rounded-md bg-surface-secondary px-2 py-0.5 text-sm/6 font-medium text-muted">
              {title}
            </li>
          ))}
        </ul>
        {isReadOnly && ids.length === 0 && <span className="text-sm text-muted">None yet.</span>}
        {!isReadOnly && !isFull && (
          <input
            ref={input}
            role="combobox"
            aria-label={label}
            aria-expanded={isShown}
            aria-controls={isShown ? listId : undefined}
            aria-autocomplete="list"
            aria-activedescendant={isShown && active !== NONE ? `${listId}-${active}` : undefined}
            aria-invalid={!!refused || undefined}
            value={text}
            disabled={!mayView}
            placeholder={ids.length === 0 ? `Type to find${canAdd ? " or add" : ""}` : ""}
            onChange={(e) => type(e.target.value)}
            onKeyDown={onKeyDown}
            onBlur={() => setOpen(false)}
            autoComplete="off"
            autoCapitalize="none"
            enterKeyHint="done"
            className="h-7 min-w-16 flex-1 bg-transparent px-1 text-sm text-foreground outline-none placeholder:text-muted"
          />
        )}
      </div>
      {/* It is above the field where there is no room below, and nothing around the field cuts it off. A page that scrolls does not close it:
          it may do so because somebody types. */}
      <Popover.Content isNonModal isOpen={isShown} triggerRef={box} placement="bottom start" offset={4} className="w-(--trigger-width) max-w-80 overflow-y-auto rounded-xl border border-border bg-overlay shadow-overlay">
        <div
          ref={list}
          id={listId}
          role="listbox"
          aria-label={label}
          onMouseDown={(e) => e.preventDefault()} // the field keeps the keyboard
          className="p-1.5"
        >
          {offered.map((tag, i) => (
            <div
              key={tag.id}
              id={`${listId}-${i}`}
              role="option"
              aria-selected={i === active}
              onMouseMove={() => setAt(i)}
              onClick={() => choose(tag)}
              className={`flex min-h-9 cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-sm aria-selected:bg-default ${tag.id ? "" : "font-medium text-accent-soft-foreground"} ${!tag.id && i > 0 ? "mt-1" : ""}`}
            >
              {tag.id ? (
                <span className="truncate">
                  <Marked text={tag.title} q={words} />
                </span>
              ) : (
                <>
                  <PlusIcon className="size-4 shrink-0" />
                  <span className="truncate">Add “{tag.title}”</span>
                </>
              )}
            </div>
          ))}
        </div>
      </Popover.Content>
      <p className={`mt-1.5 text-xs wrap-anywhere first-letter:uppercase empty:hidden ${refused ? "text-danger-soft-foreground" : "text-muted"}`}>
        {refused || (words && !isOpen ? `Press Enter to add “${words}”.` : howMany(limits.min, limits.max))}
      </p>
      {!mayView && <p className="mt-1.5 text-xs text-muted">Your group may not see snippets.</p>}
      <p role="status" className="sr-only">
        {said || (isShown ? `${offered.length} to choose from` : words && isCurrent && isOpen ? "Nothing like that" : "")}
      </p>
      {form && (
        <NewTag
          table={table}
          start={{ [by]: form }}
          onClose={() => {
            setForm("");
            requestAnimationFrame(() => input.current?.focus());
          }}
          onCreated={(id) => {
            put({ id, title: form });
            void invalidateApi(`/snippets/${table}`);
          }}
        />
      )}
    </div>
  );
}

// Marked shows where what is typed is in a title.
function Marked({ text, q }: { text: string; q: string }) {
  const at = q ? text.toLowerCase().indexOf(q.toLowerCase()) : -1;
  if (at < 0) return text;
  return (
    <>
      {text.slice(0, at)}
      <strong className="font-semibold">{text.slice(at, at + q.length)}</strong>
      {text.slice(at + q.length)}
    </>
  );
}

// NewTag is the form of an entry that needs more than its title.
function NewTag({ table, start, onClose, onCreated }: { table: string; start: Record<string, string>; onClose: () => void; onCreated: (id: number) => void }) {
  const formId = useId();
  const [isBusy, setBusy] = useState(false);
  const { setTyped, onInput, leaveBy, question } = useTyped();
  return (
    <Modal isOpen onOpenChange={() => leaveBy(onClose)}>
      <Modal.Backdrop isDismissable={false}>
        <Modal.Container placement="center">
          <Modal.Dialog className="sm:max-w-md">
            <Modal.Header>
              <Modal.Heading className="wrap-anywhere">Add {quoted(Object.values(start)[0])}</Modal.Heading>
              <Modal.CloseTrigger aria-label="Close" />
            </Modal.Header>
            <Modal.Body onInput={onInput}>
              <SnippetCreatePanel
                formId={formId}
                table={table}
                start={start}
                onBusy={setBusy}
                onEdit={() => setTyped(true)}
                onCreated={(id) => {
                  onCreated(id);
                  onClose();
                }}
              />
            </Modal.Body>
            <Modal.Footer>
              <Button variant="ghost" onPress={() => leaveBy(onClose)}>
                Cancel
              </Button>
              <Button type="submit" form={formId} isPending={isBusy}>
                Add
              </Button>
            </Modal.Footer>
            {question}
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
