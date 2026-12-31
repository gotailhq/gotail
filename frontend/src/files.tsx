// The file of an image or a document: another one in its place, and an earlier one again. Both buttons are below "Stored file".

import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Button, Modal } from "@heroui/react";
import { api, ApiError, replaceFile, tooLarge } from "./api";
import { PERM, useAuth, useCan } from "./auth";
import { ChooserRows } from "./blocks/chooser-modal";
import { BarButton, ExternalIcon } from "./buttons";
import { FOCAL_POINT } from "./focal-point";
import { andList, count, fileSize, formatTime, quoted, shortDay, SVG } from "./format";
import type { FormState } from "./formstate";
import { reasonOf } from "./hooks";
import { ArrowRightIcon, CheckIcon, DownloadIcon, FileIcon, HistoryIcon, ImageIcon, UploadIcon } from "./icons";
import { answerApi, invalidateApi, stopApi } from "./query";
import { toast } from "./toast";
import type { FormerFile } from "./types";
import { DialogError, Thumbnail, type Thumb } from "./ui";
import type { useUses } from "./uses";
import { zone } from "./zone";

const WORDS = {
  image: {
    list: "/media",
    get: "will show the new picture",
    every: "Every page that uses it",
    stays: "Title and alt text stay the same",
    old: "the old picture",
    choice: "The picture that you choose will be shown everywhere right away.",
    earlier: "Earlier pictures",
    isBack: "The earlier picture is back",
  },
  document: {
    list: "/documents",
    get: "will link to the new file",
    every: "Every page that links to it",
    stays: "The title stays the same",
    old: "the old file",
    choice: "Every link will lead to the file that you choose right away.",
    earlier: "Earlier files",
    isBack: "The earlier file is back",
  },
};
type Kind = keyof typeof WORDS;

type Now = { name: string; url: string; size: number; mime: string; width?: number; height?: number; thumbnail?: Thumb };

const extOf = (name: string) => (/\.([^./]+)$/.exec(name)?.[1] ?? "").toLowerCase();
const isSVG = (file: File) => file.type === SVG || extOf(file.name) === "svg";

// refusalOf is what the server would say about a file, as far as a browser knows it.
function refusalOf(kind: Kind, now: Now, file: File): string {
  const was = extOf(now.url);
  if (kind === "image" && now.mime !== SVG && isSVG(file)) return "An SVG cannot take the place of a photo.";
  if (kind === "image" && now.mime === SVG && file.type.startsWith("image/") && !isSVG(file)) return "Only another SVG can take the place of this one.";
  if (kind === "document" && was && extOf(file.name) !== was) return `Only another ${was.toUpperCase()} file can take the place of this one.`;
  return tooLarge(file);
}

// reach says who gets the new file, if anybody does. The server names only so many of the places, and nobody knows which of the others are
// pages.
function reach(kind: Kind, uses: ReturnType<typeof useUses>["data"]): string {
  const { every, get } = WORDS[kind];
  const all = uses && uses.total + uses.hidden;
  if (all === 0) return "";
  if (!uses || !all) return `${every} ${get} right away.`;
  const pages = uses.uses.length < uses.total ? 0 : uses.uses.filter((use) => use.is_page).length;
  const places = [pages && count(pages, "page"), all - pages && count(all - pages, pages ? "other place" : "place")].filter((s) => typeof s === "string");
  return `${andList(places.map((s) => s.replace(" ", "\u00a0")))} ${get} right away.`; // a number stays with its noun
}

export function FileButtons({
  kind,
  path,
  title,
  now,
  former = [],
  uses,
  form,
}: {
  kind: Kind;
  path: string; // of the record in the API
  title: string;
  now: Now;
  former?: FormerFile[];
  uses: ReturnType<typeof useUses>;
  form: FormState;
}) {
  const can = useCan();
  const input = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File>();
  const [isLooking, setLooking] = useState(false);
  if (!can(PERM.mediaEdit) || !can(PERM.mediaUpload)) return null;
  const { list, isBack } = WORDS[kind];

  // change sends what gives the record another file. An edit of the focal point was about the old picture.
  async function change(send: () => Promise<{ former: FormerFile[] }>) {
    await stopApi(path);
    try {
      const answer = await send();
      if (FOCAL_POINT in form.saved) form.setValue(FOCAL_POINT, form.saved[FOCAL_POINT]);
      answerApi(path, answer);
      return answer;
    } finally {
      void invalidateApi(list); // also when somebody else was faster
    }
  }
  const use = (id: number) => change(() => api.post(`${path}/former/${id}/use`)).then(() => void toast("ok", isBack));
  async function replace(file: File) {
    const [last] = (await change(() => replaceFile(path, file))).former.filter((f) => !former.some((old) => old.id === f.id)); // unless it was not kept
    const undo = last && { label: "Undo", run: () => void use(last.id).catch((err) => toast("err", reasonOf(err, "This could not be undone"))) };
    toast("ok", "File replaced", { action: undo });
  }

  const accept = kind === "document" ? extOf(now.url) && `.${extOf(now.url)}` : now.mime === SVG ? ".svg" : ".png,.jpg,.jpeg,.gif,.webp";
  return (
    // Both have their names on a phone, too.
    <div className="flex gap-2 [&_.bar-label]:inline">
      <BarButton variant="secondary" icon={<UploadIcon />} onPress={() => input.current?.click()}>
        Replace file
      </BarButton>
      {former.length > 0 && (
        <BarButton variant="secondary" icon={<HistoryIcon />} onPress={() => setLooking(true)}>
          History
        </BarButton>
      )}
      <input
        ref={input}
        type="file"
        accept={accept || undefined}
        aria-label="Another file"
        className="hidden"
        onChange={(e) => {
          setFile(e.target.files?.[0]);
          e.target.value = ""; // or choosing the same file again does nothing
        }}
      />
      {file && (
        <ReplaceDialog
          kind={kind}
          title={title}
          now={now}
          file={file}
          refused={refusalOf(kind, now, file)}
          reach={reach(kind, uses.data)}
          hasPoint={!!form.saved[FOCAL_POINT]}
          onOther={() => input.current?.click()}
          onClose={() => setFile(undefined)}
          onReplace={() => replace(file)}
        />
      )}
      {isLooking && <HistoryDialog kind={kind} now={now} former={former} onClose={() => setLooking(false)} onUse={use} />}
    </div>
  );
}

function ReplaceDialog({
  kind,
  title,
  now,
  file,
  refused,
  reach,
  hasPoint,
  onOther,
  onClose,
  onReplace,
}: {
  kind: Kind;
  title: string;
  now: Now;
  file: File;
  refused: string;
  reach: string;
  hasPoint: boolean;
  onOther: () => void; // chooses another file
  onClose: () => void;
  onReplace: () => Promise<void>;
}) {
  const { trashDays } = useAuth();
  const { stays, old } = WORDS[kind];
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<{ file: File; text: string; isRefused: boolean }>();
  const told = useId();
  const last = failure?.file === file ? failure : undefined; // and not of the file before

  async function replace() {
    setBusy(true);
    setFailure(undefined);
    try {
      await onReplace();
      onClose();
    } catch (err) {
      const isRefused = err instanceof ApiError && [400, 413, 422].includes(err.status); // or the same file may get through the next time
      setFailure({ file, text: reasonOf(err, "The file did not get through."), isRefused });
      setBusy(false);
    }
  }

  return (
    <Modal isOpen onOpenChange={() => busy || onClose()}>
      <Modal.Backdrop isDismissable={!busy} isKeyboardDismissDisabled={busy}>
        <Modal.Container placement="center">
          <Modal.Dialog aria-describedby={told} className="sm:max-w-[440px]">
            <Modal.Header>
              <Modal.Heading className="wrap-anywhere">Replace {quoted(title)}?</Modal.Heading>
            </Modal.Header>
            <Modal.Body className="mt-4 space-y-4">
              <div className="grid grid-cols-[minmax(0,1fr)_1.25rem_minmax(0,1fr)] items-center gap-x-4 max-sm:gap-x-3">
                <Side name={kind === "image" ? "Now" : now.name} size={now.size} width={now.width} height={now.height}>
                  {now.thumbnail ? <Thumbnail of={now.thumbnail} className={PICTURE} /> : <TypeOf name={now.url} />}
                </Side>
                <ArrowRightIcon className="size-5 text-muted" />
                {kind === "image" ? <NewPicture key={`${file.name} ${file.lastModified}`} file={file} /> : <Side name={file.name} size={file.size} children={<TypeOf name={file.name} />} />}
              </div>
              <p id={told} className="text-sm text-foreground">
                {reach} {stays}, and {old} {trashDays === 0 ? "will be deleted for good" : "stays in the history"}.
                {hasPoint && " The focal point goes back to the middle."}
              </p>
              {(refused || last) && <DialogError>{refused || last!.text}</DialogError>}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="ghost" isDisabled={busy} onPress={onClose}>
                Cancel
              </Button>
              {refused || last?.isRefused ? (
                <Button onPress={onOther}>Choose another file</Button>
              ) : (
                <Button isPending={busy} onPress={() => void replace()}>
                  Replace file
                </Button>
              )}
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}

const PICTURE = "aspect-[4/3] w-full rounded-lg bg-surface-secondary ring-1 ring-border";

// Side is one of the two files. The arrow between them is beside the pictures, and not beside the words below.
function Side({ name, size, width, height, children }: { name: string; size: number; width?: number; height?: number; children: ReactNode }) {
  return (
    <figure className="row-span-2 grid min-w-0 grid-cols-1 grid-rows-subgrid gap-y-2">
      {children}
      <figcaption className="self-start">
        <span className="block truncate text-sm font-medium text-foreground" title={name}>
          {name}
        </span>
        <Sizes size={size} width={width} height={height} />
      </figcaption>
    </figure>
  );
}

// Sizes are below each other on a phone.
function Sizes({ size, width, height }: { size: number; width?: number; height?: number }) {
  return (
    <span className="block text-xs text-muted">
      {!!width && !!height && (
        <>
          <span className="max-sm:block">
            {width}×{height}
          </span>
          <span className="max-sm:hidden"> · </span>
        </>
      )}
      <span className="max-sm:block">{fileSize(size)}</span>
    </span>
  );
}

const TypeOf = ({ name }: { name: string }) => (
  <span className="flex h-20 items-center justify-center gap-2 rounded-lg bg-surface-secondary text-sm font-medium text-muted ring-1 ring-border">
    <FileIcon className="size-5" />
    {extOf(name).toUpperCase()}
  </span>
);

function NewPicture({ file }: { file: File }) {
  const [url, setURL] = useState("");
  const [size, setSize] = useState({ width: 0, height: 0 });
  const [isUnknown, setUnknown] = useState(false); // to this browser, or it is no picture
  useEffect(() => {
    const url = URL.createObjectURL(file);
    setURL(url);
    return () => URL.revokeObjectURL(url);
  }, [file]);
  return (
    <Side name={file.name} size={file.size} {...(!isSVG(file) && size)}>
      {url && !isUnknown ? (
        <img
          src={url}
          alt=""
          onLoad={({ currentTarget: img }) => setSize({ width: img.naturalWidth, height: img.naturalHeight })}
          onError={() => setUnknown(true)}
          className={`${PICTURE} ${isSVG(file) ? "drawing object-contain" : "object-cover"}`}
        />
      ) : (
        <span className={`grid place-items-center text-muted ${PICTURE}`}>{isUnknown && <ImageIcon className="size-6" />}</span>
      )}
    </Side>
  );
}

// untilWhen says for each file how long it was there. Of several on the same day, the time tells them apart.
function untilWhen(former: FormerFile[]): string[] {
  const days = former.map((f) => shortDay(f.until));
  return days.map((day, i) => {
    if (days.filter((other) => other === day).length === 1) return `Until ${day}`;
    const time = formatTime(new Date(former[i].until), zone());
    return day === "today" ? `Until ${time}` : `Until ${day}, ${time}`;
  });
}

function HistoryDialog({ kind, now, former, onClose, onUse }: { kind: Kind; now: Now; former: FormerFile[]; onClose: () => void; onUse: (id: number) => Promise<void> }) {
  const { choice, earlier } = WORDS[kind];
  const [last, setChosen] = useState(former[0]?.id);
  const chosen = former.some((f) => f.id === last) ? last : 0; // somebody else may have used it meanwhile
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const until = untilWhen(former);

  async function take(id: number) {
    if (busy || !id) return;
    setChosen(id);
    setBusy(true);
    setError("");
    try {
      await onUse(id);
      onClose();
    } catch (err) {
      setError(reasonOf(err, "That did not work."));
      setBusy(false);
    }
  }

  return (
    <Modal isOpen onOpenChange={() => busy || onClose()}>
      <Modal.Backdrop isDismissable={!busy} isKeyboardDismissDisabled={busy}>
        <Modal.Container placement="center" size="lg">
          <Modal.Dialog className={kind === "image" ? "max-w-3xl" : undefined}>
            <Modal.Header>
              <Modal.Heading>{earlier}</Modal.Heading>
            </Modal.Header>
            <Modal.Body className="mt-4 flex flex-col gap-3 overflow-x-hidden">
              {kind === "image" ? (
                <ChooserRows
                  noun="picture"
                  items={[
                    { id: 0, title: "Now", subtitle: `${now.width ? `${now.width}×${now.height} · ` : ""}${fileSize(now.size)}`, thumbnail: now.thumbnail, selectable: false },
                    ...former.map((f, i) => ({ id: f.id, title: until[i], subtitle: [f.by, fileSize(f.size)].filter(Boolean).join(" · "), thumbnail: pictureOf(f) })),
                  ]}
                  chosen={{ ids: chosen ? [chosen] : [], toggle: setChosen }}
                  onTake={(id) => void take(id)}
                />
              ) : (
                // Its rows have a ring, too, and the words below stay where they are.
                <ul aria-label={earlier} className="-m-[3px] max-h-[420px] min-h-0 space-y-1.5 overflow-y-auto p-[3px] low:max-h-none">
                  <DocumentRow name={now.name} about={["Now", fileSize(now.size)]} url={now.url} />
                  {former.map((f, i) => (
                    <DocumentRow key={f.id} name={f.name} about={[until[i], f.by, fileSize(f.size)]} url={f.url} isChosen={f.id === chosen} onChoose={() => setChosen(f.id)} onTake={() => void take(f.id)} />
                  ))}
                </ul>
              )}
              <p className="text-xs text-muted">{choice}</p>
              {error && <DialogError>{error}</DialogError>}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="ghost" isDisabled={busy} onPress={onClose}>
                Cancel
              </Button>
              <Button isPending={busy} isDisabled={!chosen} onPress={() => void take(chosen)}>
                Use again
              </Button>
            </Modal.Footer>
            {/* The last one for the Tab key: the first gets the keyboard when the dialog opens. */}
            <Modal.CloseTrigger aria-label="Close" isDisabled={busy} />
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}

// pictureOf is a former picture, which has a thumbnail unless it is an SVG.
const pictureOf = ({ url, mime }: FormerFile): Thumb => ({ thumb_url: mime === SVG ? "" : url, file_url: url, position: "50% 50%" });

// DocumentRow is a file with a link to open it. Without onChoose it is the one of today.
function DocumentRow({ name, about, url, isChosen, onChoose, onTake }: { name: string; about: string[]; url: string; isChosen?: boolean; onChoose?: () => void; onTake?: () => void }) {
  return (
    <li className={`relative flex items-center gap-3 rounded-lg border px-3 py-2 ${isChosen ? "border-focus bg-accent-soft" : `border-border bg-surface ${onChoose ? "hover:bg-surface-hover" : ""}`}`}>
      <span className="min-w-0 flex-1">
        {onChoose ? (
          // This button stretches over the whole row.
          <button type="button" aria-pressed={isChosen} onClick={onChoose} onDoubleClick={onTake} className="line-clamp-2 cursor-pointer text-left text-sm font-medium wrap-anywhere text-foreground after:absolute after:inset-0">
            {name}
          </button>
        ) : (
          <span className="line-clamp-2 text-sm font-medium text-muted wrap-anywhere">{name}</span>
        )}
        <span className="block truncate text-xs text-muted">{about.filter(Boolean).join(" · ")}</span>
      </span>
      {isChosen && <CheckIcon className="size-4 shrink-0 text-accent-soft-foreground" />}
      <span className="relative">
        <ExternalIcon label={`Download ${name}`} icon={<DownloadIcon className="size-4" />} href={url} />
      </span>
    </li>
  );
}
