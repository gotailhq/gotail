import { useRef, useState, type ReactNode } from "react";
import { Spinner } from "@heroui/react";
import { ApiError, uploadDocument, uploadMedia } from "./api";
import { count, fileSize } from "./format";
import { useIsOpen } from "./hooks";
import { CloseIcon, UploadIcon, WarningIcon } from "./icons";
import { invalidateApi } from "./query";
import { toast } from "./toast";
import { IconAction } from "./buttons";
import { MutedText } from "./ui";

// DropZone takes the files that somebody chooses or drags onto it. A finger cannot drag a file, so on a phone nothing speaks of it.
// What is said beside it stands below it there.
export function DropZone({ accept, multiple = false, onFiles, choose, children, className = "" }: {
  accept?: string;
  multiple?: boolean;
  onFiles: (files: File[]) => void;
  choose: string;
  children?: ReactNode;
  className?: string;
}) {
  const [dragging, setDragging] = useState(false);
  return (
    <div
      onDragOver={(e) => {
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={() => setDragging(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragging(false);
        onFiles([...e.dataTransfer.files].slice(0, multiple ? undefined : 1));
      }}
      className={`flex items-center gap-3 rounded-xl border border-dashed px-4 py-3 text-sm transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-focus ${
        dragging ? "border-accent bg-accent-soft" : "border-border bg-surface"
      } ${className}`}
    >
      <UploadIcon className="size-5 shrink-0 text-muted" />
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1 max-sm:pointer-coarse:flex-col max-sm:pointer-coarse:items-start max-sm:pointer-coarse:gap-y-0">
        {children}
        <label className="cursor-pointer font-medium text-accent-soft-foreground hover:underline pointer-coarse:first-letter:uppercase">
          {choose}
          <input
            type="file"
            accept={accept}
            multiple={multiple}
            className="sr-only"
            onChange={(e) => {
              onFiles([...(e.target.files ?? [])]);
              e.target.value = ""; // or choosing the same file again does nothing
            }}
          />
        </label>
      </div>
    </div>
  );
}

const titleOf = (file: File) => file.name.replace(/\.[^.]+$/, "");

const KINDS = {
  image: { path: "/media", accept: ".png,.jpg,.jpeg,.gif,.webp,.svg", types: "PNG, JPEG, GIF, WebP or SVG", send: (f: File) => uploadMedia(f, titleOf(f)) },
  document: { path: "/documents", accept: undefined, types: "PDF, Word, Excel, PowerPoint, text, ZIP and others", send: (f: File) => uploadDocument(f, titleOf(f)) },
};

type Upload = { file: File; refused?: string };

// UploadPanel names each upload after its file, and keeps the refused ones with the reason.
export function UploadPanel({ kind }: { kind: keyof typeof KINDS }) {
  const { path, accept, types, send } = KINDS[kind];
  const queue = useRef<Upload[]>([]);
  const running = useRef(false);
  const isOpen = useIsOpen();
  const [uploads, setUploads] = useState<Upload[]>([]);
  const show = (next: Upload[]) => setUploads((queue.current = next));

  async function add(files: File[]) {
    show([...queue.current, ...files.map((file) => ({ file }))]);
    if (running.current) return;
    running.current = true;
    let done = 0;
    for (let next; (next = queue.current.find((u) => u.refused === undefined)); ) {
      const upload = next;
      try {
        await send(upload.file);
        done++;
        show(queue.current.filter((u) => u !== upload));
      } catch (err) {
        const refused = err instanceof ApiError ? err.message : "The upload did not get through.";
        show(queue.current.map((u) => (u === upload ? { ...u, refused } : u)));
      }
    }
    running.current = false;
    const [first, ...more] = queue.current;
    if (first && !isOpen.current) toast("err", more.length === 0 ? `${first.file.name} was not uploaded: ${first.refused}` : `${more.length + 1} files were not uploaded: ${queue.current.map((u) => u.file.name).join(", ")}`);
    if (done > 0) {
      toast("ok", `${count(done, kind)} uploaded`);
      await invalidateApi(path);
    }
  }

  const sending = uploads.find((u) => u.refused === undefined);
  return (
    <div className="mb-6">
      <DropZone accept={accept} multiple onFiles={(files) => void add(files)} choose="choose files">
        <span className="-mr-2 pointer-coarse:hidden">Drag {kind}s here, or</span>
        <MutedText className="order-last ml-auto max-w-full min-w-0 truncate text-xs max-sm:pointer-coarse:ml-0">{types}</MutedText>
      </DropZone>
      {uploads.length > 0 && (
        <ul aria-label="Uploads" aria-live="polite" className="mt-2 divide-y divide-separator rounded-xl border border-border bg-surface text-sm">
          {uploads.map((u, i) => (
            <li key={i} className="flex items-center gap-3 px-4 py-2">
              {u.refused ? <WarningIcon className="size-4 shrink-0 text-danger-soft-foreground" /> : u === sending ? <Spinner size="sm" /> : <span className="size-4" />}
              <span className="min-w-0 flex-1">
                <span className="line-clamp-2 font-medium wrap-anywhere">{u.file.name}</span>
                {u.refused && <span className="block text-xs text-danger-soft-foreground">{u.refused}</span>}
              </span>
              <span className="shrink-0 text-xs text-muted">{fileSize(u.file.size)}</span>
              {u.refused && (
                <IconAction label={`Dismiss ${u.file.name}`} icon={<CloseIcon className="size-4" />} onPress={() => show(queue.current.filter((x) => x !== u))} />
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
