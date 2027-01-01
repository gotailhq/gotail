// The filters above the list of a snippet. The address of the list has what is chosen, so that it can be kept as a bookmark.

import { useId, useLayoutEffect, useRef, useState } from "react";
import { Autocomplete, Button, ListBox, Modal, Popover, ScrollShadow, SearchField, Switch } from "@heroui/react";
import { useSearchParams } from "react-router-dom";
import { useCan } from "./auth";
import type { Choices } from "./blocks/chooser-card";
import { ChooseModal } from "./blocks/chooser-modal";
import { itemsPath, permFor, snippetChoice } from "./blocks/chooserdata";
import { useMediaToChoose } from "./blocks/media-chooser";
import { pagesToChoose } from "./blocks/page-chooser";
import { useSnippetsToChoose } from "./blocks/snippet-chooser";
import { dayRangeLabel, rangeOf, rangeText } from "./dayrange";
import { useMedia } from "./hooks";
import { ChevronDownIcon, CloseIcon, FilterIcon } from "./icons";
import { useChangeAddress } from "./list-address";
import { DateRangeControl } from "./lazy-controls";
import { useApiQuery } from "./query";
import type { FieldView } from "./types";
import { MutedText } from "./ui";

const FEW = 5; // options that stand side by side. More of them are a list,
const MANY = 12; // and from here on that has a search.

const YES_NO = [
  { value: "yes", label: "Yes" },
  { value: "no", label: "No" },
];
const optionsOf = (f: FieldView) => (f.kind === "checkbox" ? YES_NO : (f.options ?? []));

const IN_ADDRESS = ["q", "page"]; // is not for a filter

// useFilterParams are what the address says about filters, as the API wants it.
export function useFilterParams(): string[][] {
  return [...useSearchParams()[0]].filter(([name, value]) => value && !IN_ADDRESS.includes(name));
}

// Change makes the new values of a filter out of those that it has at that moment.
type Change = (now: string[]) => string[];

export function useFilters(all: FieldView[] = []) {
  const [params] = useSearchParams();
  const changeAddress = useChangeAddress();
  const change = (those: FieldView[], to: Change) =>
    changeAddress((address) => {
      address.delete("page");
      for (const { name } of those) {
        const chosen = to(address.getAll(name).filter(Boolean)).filter(Boolean);
        address.delete(name);
        chosen.forEach((value) => address.append(name, value));
      }
    });
  const valuesOf = (f: FieldView) => params.getAll(f.name).filter(Boolean);
  return {
    all,
    valuesOf,
    inUse: all.filter((f) => valuesOf(f).length > 0),
    change: (f: FieldView, to: Change) => change([f], to),
    clear: () => change(all, () => []),
  };
}

type Filters = ReturnType<typeof useFilters>;

const REFS = ["image", "document", "page", "snippet"];

// useTextOf says in words what is chosen.
function useTextOf(f: FieldView, values: string[]): string {
  const isRef = REFS.includes(f.kind);
  const mayView = useCan()(permFor(f.kind));
  const { data } = useApiQuery<any>(itemsPath(f.kind, f.snippet_table ?? "", values.map(Number)), { enabled: isRef && mayView && values.length > 0, staleTime: 5 * 60_000 });
  if (values.length === 0) return "";
  if (f.kind === "datetime") return dayRangeLabel(rangeOf(values[0]));
  if (!isRef) return values.map((value) => optionsOf(f).find((o) => o.value === value)?.label ?? value).join(", ");
  if (!data && mayView) return "…";
  const title = f.kind === "snippet" ? data?.rows && snippetChoice(data)?.title : (data?.rows ?? data?.images ?? data?.documents)?.[0]?.title;
  return title || `#${values[0]}`;
}

export function FilterBar({ filters, found }: { filters: Filters; found: string }) {
  const isNarrow = useMedia("(width < 48rem)");
  const [isOpen, setOpen] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  const n = filters.inUse.length;
  if (filters.all.length === 0) return null;
  const button = (
    <Button ref={opener} size="sm" variant={n ? "secondary" : "outline"} className="shrink-0" onPress={isNarrow ? () => setOpen(true) : undefined}>
      <FilterIcon className="size-4" />
      {n ? `Filters (${n})` : "Filters"}
    </Button>
  );
  const clear = n > 0 && (
    <Button size="sm" variant="ghost" onPress={filters.clear}>
      Clear all
    </Button>
  );
  if (!isNarrow) {
    const isWide = filters.all.length > 3;
    return (
      <>
        <Popover isOpen={isOpen} onOpenChange={setOpen}>
          {button}
          <Popover.Content aria-label="Filters" placement="bottom start" containerPadding={24} className={`flex max-w-[calc(100vw-2rem)] flex-col p-0 ${isWide ? "w-[36rem]" : "w-80"}`}>
            <ScrollShadow className="max-h-[26rem] min-h-0 p-5">
              <Controls filters={filters} isWide={isWide} />
            </ScrollShadow>
            {clear && <div className="flex justify-end border-t border-border px-5 py-2.5">{clear}</div>}
          </Popover.Content>
        </Popover>
        <InUse filters={filters} onCleared={() => opener.current?.focus()} />
      </>
    );
  }
  return (
    <>
      {button}
      <Modal isOpen={isOpen} onOpenChange={setOpen}>
        <Modal.Backdrop>
          <Modal.Container placement="bottom" size="lg">
            <Modal.Dialog>
              <Modal.Header>
                <Modal.Heading>Filters</Modal.Heading>
              </Modal.Header>
              <Modal.Body className="mt-4">
                <Controls filters={filters} />
              </Modal.Body>
              <Modal.Footer>
                {clear}
                <Button onPress={() => setOpen(false)}>Show {found}</Button>
              </Modal.Footer>
              <Modal.CloseTrigger aria-label="Close the filters" />
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      </Modal>
    </>
  );
}

// InUse has a button for each filter in use, which takes it away. All of them stay in one line: the others are only counted.
function InUse({ filters, onCleared }: { filters: Filters; onCleared: () => void }) {
  const line = useRef<HTMLDivElement>(null);
  const [fits, setFits] = useState({ n: Infinity, end: 0 });
  const names = filters.inUse.map((f) => f.name).join();
  useLayoutEffect(() => {
    const buttons = [...line.current!.querySelectorAll("button")];
    const look = () => {
      const first = buttons.filter((b) => b.offsetTop === buttons[0].offsetTop);
      const last = first.at(-1);
      const now = { n: first.length, end: last ? last.offsetLeft + last.offsetWidth : 0 };
      setFits((was) => (was.n === now.n && was.end === now.end ? was : now));
    };
    look();
    const watch = new ResizeObserver(look);
    [line.current!, ...buttons].forEach((el) => watch.observe(el));
    return () => watch.disconnect();
  }, [names]);
  const rest = filters.inUse.length - fits.n;
  return (
    <div ref={line} className="relative flex h-8 min-w-0 flex-1 flex-wrap gap-2 overflow-hidden pr-9">
      {filters.inUse.map((f, i) => (
        <UsedFilter
          key={f.name}
          of={f}
          values={filters.valuesOf(f)}
          isHidden={i >= fits.n}
          onClear={() => {
            filters.change(f, () => []);
            onCleared(); // or the keyboard would be nowhere
          }}
        />
      ))}
      {rest > 0 && (
        <span className="absolute inset-y-0 flex items-center text-sm text-muted" style={{ left: fits.end + 8 }}>
          +{rest}
        </span>
      )}
    </div>
  );
}

function UsedFilter({ of, values, isHidden, onClear }: { of: FieldView; values: string[]; isHidden: boolean; onClear: () => void }) {
  const text = useTextOf(of, values);
  const isOwn = of.kind === "own";
  return (
    <Button size="sm" variant="secondary" className={`max-w-full ${isHidden ? "invisible" : ""}`} aria-label={`Clear ${of.label}${isOwn ? "" : `: ${text}`}`} onPress={onClear}>
      <span className="max-w-56 truncate">
        {isOwn ? (
          of.label
        ) : (
          <>
            <span className="font-normal">{of.label}:</span> {text}
          </>
        )}
      </span>
      <CloseIcon className="size-3.5 shrink-0" />
    </Button>
  );
}

function Controls({ filters, isWide }: { filters: Filters; isWide?: boolean }) {
  return (
    <div className={`grid gap-x-6 gap-y-5 ${isWide ? "grid-cols-2" : ""}`}>
      {filters.all.map((f) => (
        <Control key={f.name} of={f} values={filters.valuesOf(f)} onChange={(to) => filters.change(f, to)} />
      ))}
    </div>
  );
}

type ControlProps = { of: FieldView; values: string[]; onChange: (to: Change) => void };

function Control(props: ControlProps) {
  const { of, values, onChange } = props;
  const label = useId();
  if (of.kind === "own")
    return (
      <Switch className="w-full self-end py-1.5" isSelected={values.length > 0} onChange={(isOn) => onChange(() => (isOn ? ["1"] : []))}>
        <Switch.Content className="w-full justify-between text-sm font-medium">
          {of.label}
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
        </Switch.Content>
      </Switch>
    );
  return (
    <div role="group" aria-labelledby={label} className="min-w-0">
      <div id={label} className="mb-1.5 truncate text-sm font-medium">
        {of.label}
      </div>
      {of.kind === "datetime" ? (
        <DateRangeControl isWide value={rangeOf(values[0] ?? "")} onChange={(range) => onChange(() => [rangeText(range)])} />
      ) : of.kind === "snippet" ? (
        <SnippetControl {...props} />
      ) : of.kind === "page" ? (
        <RefControl {...props} choices={pagesToChoose({ types: of.page_types })} />
      ) : of.kind === "image" || of.kind === "document" ? (
        <MediaControl {...props} kind={of.kind} />
      ) : optionsOf(of).length > FEW ? (
        <ManyOptions {...props} />
      ) : (
        <FewOptions {...props} />
      )}
    </div>
  );
}

function FewOptions({ of, values, onChange }: ControlProps) {
  const isOne = of.kind === "checkbox"; // nothing is both
  return (
    <div className="flex flex-wrap gap-2">
      {optionsOf(of).map(({ value, label }) => {
        const isOn = values.includes(value);
        const toggled: Change = (now) => (now.includes(value) ? now.filter((v) => v !== value) : [...(isOne ? [] : now), value]);
        return (
          <Button key={value} size="sm" variant={isOn ? "primary" : "outline"} className="max-w-full" aria-pressed={isOn} onPress={() => onChange(toggled)}>
            <span className="truncate">{label}</span>
          </Button>
        );
      })}
    </div>
  );
}

function ManyOptions({ of, values, onChange }: ControlProps) {
  const options = optionsOf(of);
  const choose = (chosen: string[]) => onChange((now) => [...now.filter((v) => chosen.includes(v) || !values.includes(v)), ...chosen.filter((v) => !values.includes(v) && !now.includes(v))]);
  const list = (
    <ListBox className="max-h-64 overflow-y-auto" items={options.map((o) => ({ ...o, id: o.value }))} renderEmptyState={() => <MutedText className="block p-3">Nothing like that is in the list.</MutedText>}>
      {({ id, label }) => (
        <ListBox.Item id={id} textValue={label}>
          {label}
          <ListBox.ItemIndicator />
        </ListBox.Item>
      )}
    </ListBox>
  );
  return (
    <Autocomplete className="w-full" aria-label={of.label} selectionMode="multiple" placeholder="Any" value={values} onChange={(chosen) => choose([...chosen].map(String))}>
      <Autocomplete.Trigger className="flex h-9 min-h-9 items-center rounded-full py-0 md:h-8 md:min-h-8">
        <Autocomplete.Value className="mr-4 min-w-0">{() => (values.length > 0 ? <span className="block truncate">{values.map((v) => options.find((o) => o.value === v)?.label ?? v).join(", ")}</span> : <MutedText>Any</MutedText>)}</Autocomplete.Value>
        <Autocomplete.Indicator />
      </Autocomplete.Trigger>
      <Autocomplete.Popover aria-label={of.label}>
        {options.length > MANY ? (
          <Autocomplete.Filter filter={(text, typed) => text.toLowerCase().includes(typed.trim().toLowerCase())}>
            {/* With a finger the keyboard of the phone would cover the list. */}
            <SearchField autoFocus={!matchMedia("(pointer: coarse)").matches} aria-label={`Search in ${of.label}`} variant="secondary">
              <SearchField.Group>
                <SearchField.SearchIcon />
                <SearchField.Input placeholder="Search" />
                <SearchField.ClearButton />
              </SearchField.Group>
            </SearchField>
            {list}
          </Autocomplete.Filter>
        ) : (
          list
        )}
      </Autocomplete.Popover>
    </Autocomplete>
  );
}

function SnippetControl(props: ControlProps) {
  return <RefControl {...props} choices={useSnippetsToChoose(props.of.snippet_table ?? "")} />;
}

function MediaControl({ kind, ...props }: ControlProps & { kind: "image" | "document" }) {
  return <RefControl {...props} choices={useMediaToChoose(kind, props.of.formats)} />;
}

// RefControl opens the dialog that forms have for it, but nobody makes something new to look for it.
function RefControl({ of, values, onChange, choices }: ControlProps & { choices: Choices }) {
  const [isOpen, setOpen] = useState(false);
  const mayView = useCan()(permFor(of.kind));
  const text = useTextOf(of, values);
  return (
    <div className="flex gap-1">
      <Button variant="outline" size="sm" className="min-w-0 flex-1 justify-between" isDisabled={!mayView} onPress={() => setOpen(true)}>
        <span className="min-w-0 truncate">{text || <MutedText>Any</MutedText>}</span>
        <ChevronDownIcon className="size-4 shrink-0" />
      </Button>
      {values.length > 0 && (
        <Button isIconOnly variant="ghost" size="sm" aria-label={`Clear ${of.label}`} onPress={() => onChange(() => [])}>
          <CloseIcon className="size-4" />
        </Button>
      )}
      <ChooseModal {...choices} create={undefined} inlineCreate={undefined} open={isOpen} onOpenChange={setOpen} initialId={Number(values[0]) || 0} onPick={(id) => onChange(() => [String(id)])} />
    </div>
  );
}
