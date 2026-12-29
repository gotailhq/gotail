// Choosing an image or a document, or uploading one.

import { useEffect, useState } from "react";
import { Button, Input, Label, TextField } from "@heroui/react";
import { ApiError, uploadDocument, uploadMedia } from "../api";
import { PERM, useCan } from "../auth";
import { type Choices, ChooserCard, useSelected } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { documentItemPath, documentsPath, mediaItemPath, mediaPath } from "./chooserdata";
import { extOf, fileSize, titleFromFile } from "../format";
import { FileIcon, ImageIcon } from "../icons";
import { invalidateApi } from "../query";
import type { MediaDocument, MediaImage } from "../types";
import { DialogError, MutedText } from "../ui";
import { DropZone } from "../upload";

export function MediaChooser({
  value,
  onChange,
  kind = "image",
  formats,
}: {
  value: number;
  onChange: (id: number) => void;
  kind?: "image" | "document";
  // The formats that can be chosen, such as "pdf" or "jpeg". Empty means any.
  formats?: string[];
}) {
  const isDoc = kind === "document";
  const noun = kind;
  const [open, setOpen] = useState(false);
  const { sel, isGone, mayChoose } = useSelected(
    value ? (isDoc ? documentItemPath(value) : mediaItemPath(value)) : "",
    PERM.mediaView,
    (d: { images?: MediaImage[]; documents?: MediaDocument[] }) => d.documents?.[0] ?? d.images?.[0] ?? null
  );
  const image = isDoc ? undefined : (sel as MediaImage | undefined);

  return (
    <div>
      <ChooserCard
        noun={noun}
        icon={isDoc ? <FileIcon className="size-5" /> : <ImageIcon className="size-5" />}
        thumbnail={image}
        title={sel ? sel.title || `${noun} #${value}` : value ? `${noun[0].toUpperCase()}${noun.slice(1)} #${value}` : `No ${noun} chosen`}
        isChosen={!!value}
        isGone={isGone}
        mayChoose={mayChoose}
        view={sel ? `/${isDoc ? "documents" : "media"}/${value}` : ""}
        subtitle={image ? `${image.width}×${image.height}` : sel ? `${extOf(sel.file_url)} · ${fileSize(sel.size)}` : undefined}
        onOpen={() => setOpen(true)}
        onClear={value ? () => onChange(0) : undefined}
      />
      <ChooseModal open={open} onOpenChange={setOpen} initialId={value} onPick={onChange} {...useMediaToChoose(kind, formats)} />
    </div>
  );
}

export function useMediaToChoose(kind: "image" | "document", formats?: string[]): Choices {
  const isDoc = kind === "document";
  const canUpload = useCan()(PERM.mediaUpload);
  const toItem = (i: MediaImage | MediaDocument) => ({
    id: i.id,
    title: i.title || `${kind} #${i.id}`,
    subtitle: isDoc ? `${extOf(i.file_url)} · ${fileSize(i.size)}` : "width" in i && i.width ? `${i.width}×${i.height} · ${fileSize(i.size)}` : fileSize(i.size),
    thumbnail: isDoc ? undefined : (i as MediaImage),
  });
  return {
    noun: kind,
    list: {
      path: (q, page) => (isDoc ? documentsPath(q, page, formats) : mediaPath(q, page, formats)),
      items: (d: any) => ({ items: (d.documents ?? d.images ?? []).map(toItem), total: d.total }),
    },
    inlineCreate: canUpload ? { render: (onCreated, onTyped) => <MediaUploadPanel kind={kind} formats={formats} onCreated={onCreated} onTyped={onTyped} /> } : undefined,
    emptyHint: !!formats?.length && <span className="mt-1 block">No {kind}s of the types this block accepts yet.</span>,
  };
}

function MediaUploadPanel({
  kind,
  formats = [],
  onCreated,
  onTyped,
}: {
  kind: "image" | "document";
  formats?: string[];
  onCreated: (id: number) => void;
  onTyped: (hasWords: boolean) => void;
}) {
  const isDoc = kind === "document";
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [altText, setAltText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // The title that a file brings along is not typed.
  const hasWords = !!altText.trim() || (!!title.trim() && title !== titleFromFile("", file, null));
  useEffect(() => onTyped(hasWords), [hasWords]);

  const pickFile = (f: File | null) => {
    if (f && !acceptsFile(f.name, formats)) {
      setFile(null);
      setTitle(titleFromFile(title, null, file));
      setError(`${f.name} is not one of the types this field accepts (${formats.join(", ")}).`);
      return;
    }
    setError("");
    setFile(f);
    setTitle(titleFromFile(title, f, file));
  };

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    e.stopPropagation(); // or React also submits the form the chooser is in
    if (!file || busy) return;
    setBusy(true);
    setError("");
    try {
      const { id, file_url } = isDoc ? (await uploadDocument(file, title)).document : (await uploadMedia(file, title, altText)).image;
      const type = extOf(file_url); // the server looks into an image, whatever its name says
      if (acceptsFile(type, formats)) onCreated(id);
      else {
        setError(`${file.name} is really a ${type}. It is in the library now, but this field accepts only ${formats.join(", ")}.`);
        await invalidateApi(isDoc ? "/documents" : "/media");
      }
      setFile(null);
      setTitle("");
      setAltText("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Upload failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-3">
      <DropZone accept={isDoc ? fileAccept(formats) : (fileAccept(formats) ?? "image/*")} onFiles={([f]) => pickFile(f ?? null)} choose={file ? "Choose a different file" : "choose a file"}>
        <span role="status" className={file ? "min-w-0 break-words" : "-mr-2"}>
          {file ? (
            <>
              <span className="font-medium">{file.name}</span> <span className="text-muted">({fileSize(file.size)})</span>
            </>
          ) : (
            <span aria-hidden="true" className="pointer-coarse:hidden">{`Drag ${isDoc ? "a" : "an"} ${kind} here, or`}</span>
          )}
        </span>
        {!file && formats.length > 0 && <MutedText className="order-last ml-auto text-xs">{formats.join(", ")} only</MutedText>}
      </DropZone>
      {!file && error && <DialogError className="text-xs">{error}</DialogError>}
      {file && (
        <>
          <TextField className="w-full" value={title} onChange={setTitle}>
            <Label>Title</Label>
            <Input placeholder={isDoc ? "How the document is listed in the library" : "How the image is listed in the library"} />
          </TextField>
          {!isDoc && (
            <TextField className="w-full" value={altText} onChange={setAltText}>
              <Label>Alt text</Label>
              <Input placeholder="Describe the image for screen readers" />
            </TextField>
          )}
          {error && <DialogError className="text-xs">{error}</DialogError>}
          <div className="flex items-center justify-end">
            <Button size="sm" variant="primary" type="submit" isPending={busy}>
              Upload
            </Button>
          </div>
        </>
      )}
    </form>
  );
}

// canonicalExt spells a file name's extension the way the server does (Go:
// streamfield.CanonicalExt).
function canonicalExt(name: string): string {
  const i = name.lastIndexOf(".");
  const ext = (i > 0 ? name.slice(i + 1) : name).toLowerCase();
  if (ext === "jpg") return "jpeg";
  if (ext === "tif") return "tiff";
  return ext;
}

// acceptsFile is needed because a dragged file bypasses the input's accept attribute.
function acceptsFile(name: string, formats: string[]): boolean {
  return formats.length === 0 || formats.includes(canonicalExt(name));
}

// fileAccept builds the input's accept attribute, which needs both spellings of a format:
// "jpeg" alone would hide every .jpg.
function fileAccept(formats: string[]): string | undefined {
  if (formats.length === 0) return undefined;
  const out: string[] = [];
  for (const f of formats) {
    out.push("." + f);
    if (f === "jpeg") out.push(".jpg");
    if (f === "tiff") out.push(".tif");
  }
  return out.join(",");
}
