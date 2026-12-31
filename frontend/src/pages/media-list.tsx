import { useEffect, useReducer, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Allowed, PERM, useCan } from "../auth";
import { api, ApiError } from "../api";
import { fileSize } from "../format";
import { RowActions } from "../action-buttons";
import { useDocumentTitle, useLate, useLatest } from "../hooks";
import { ExternalLinkIcon, EyeIcon, GridIcon, ImageIcon, ListIcon, PencilIcon, TrashIcon } from "../icons";
import { EditLink, ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { invalidateApi } from "../query";
import { toast } from "../toast";
import type { MediaImage } from "../types";
import { ConfirmDialog, DeleteAction, UnsavedChangesDialog } from "../confirm";
import { EmptyState, FailureBanner, MutedText, PageHeader, Thumbnail } from "../ui";
import { ExternalIcon, IconAction, TextLink } from "../buttons";
import { deletionOf, questionOf, toastDeleted, TrashLink, type Trashed } from "../trash";
import { useUnsavedChanges } from "../unsaved";
import { UploadPanel } from "../upload";

const VIEW = "gotail.images";

export function MediaListPage() {
  const list = useSearchList<{ images: MediaImage[]; total: number }>("/media", "images");
  const { data, failure, q, total } = list;
  const [can, go] = [useCan(), useNavigate()];
  const canEdit = can(PERM.mediaEdit);
  const [view, setView] = useState(() => localStorage.getItem(VIEW) ?? "grid");
  useDocumentTitle("Images");

  function show(next: string) {
    localStorage.setItem(VIEW, next);
    setView(next);
  }

  // The alt texts that are not stored yet, by the id of their image.
  const typed = useRef(new Map<number, string>()).current;
  const guard = useUnsavedChanges(() => typed.size > 0);
  // Whoever goes to another screen leaves the box, and that saves. There is a question only when it does not work, or takes long.
  useEffect(() => void (guard.blocked && (document.activeElement as HTMLElement).blur()), [guard.blocked]);
  const isStuck = useLate(guard.blocked, 3000) || (!failure.isLoad && !!failure.message);
  const leaving = useLatest(guard);
  const [, goOn] = useReducer((n: number) => n + 1, 0);

  async function saveAlt({ id }: MediaImage) {
    const alt = typed.get(id);
    if (alt === undefined) return;
    failure.clear();
    try {
      await api.put(`/media/${id}`, { alt_text: alt });
      if (typed.get(id) === alt) typed.delete(id);
      goOn();
      toast("ok", "Alt text saved");
      await invalidateApi("/media");
    } catch (err) {
      failure.show(err, "Failed to save the alt text");
      if (err instanceof ApiError && err.status === 401) leaving.current.reset(); // SignInAgain asks already
    }
  }

  async function remove(image: MediaImage) {
    const gone = await api.del<Trashed>(`/media/${image.id}`);
    toastDeleted("Image deleted", [gone], "/media");
    await invalidateApi("/media");
  }

  const about = (img: MediaImage) => ({ resource: "media" as const, target: { id: img.id, label: img.title, type: img.mime } });
  const deletion = (img: MediaImage) => ({ title: questionOf(img.title), body: deletionOf("image", `/media/${img.id}`), action: () => remove(img) });
  const actions = (img: MediaImage) => (
    <>
      <RowActions {...about(img)} />
      <EditLink to={`/media/${img.id}`} name={img.title} perm={PERM.mediaEdit} />
      <ExternalIcon label={`Open ${img.title} in a new tab`} icon={<ExternalLinkIcon className="size-4" />} href={img.file_url} />
      <Allowed perm={PERM.mediaDelete}>
        <DeleteAction of={img.title} {...deletion(img)} />
      </Allowed>
    </>
  );
  // The same in a menu.
  const menu = (img: MediaImage) => (
    <ConfirmDialog
      {...deletion(img)}
      confirmLabel="Delete"
      trigger={(ask) => (
        <RowActions
          {...about(img)}
          isDisabled={ask.isPending}
          own={[
            { ...(canEdit ? { label: "Edit", icon: <PencilIcon className="size-4" /> } : { label: "Open", icon: <EyeIcon className="size-4" /> }), onPress: () => void go(`/media/${img.id}`) },
            { label: "Open in a new tab", icon: <ExternalLinkIcon className="size-4" />, href: img.file_url },
            ...(can(PERM.mediaDelete) ? [{ label: "Delete", icon: <TrashIcon className="size-4" />, isDanger: true, onPress: ask.onPress }] : []),
          ]}
        />
      )}
    />
  );

  return (
    <div>
      <PageHeader title="Images" description="Upload an image once, and use it wherever you need it.">
        <TrashLink kind="image" perm={PERM.mediaDelete} />
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />
      <Allowed perm={PERM.mediaUpload}>
        <UploadPanel kind="image" />
      </Allowed>
      {data && total === 0 && !q ? (
        <EmptyState icon={<ImageIcon className="size-5" />} title="No images yet" description="The images you upload are listed here." />
      ) : (
        <>
          <ListSearch list={list} placeholder="Search by title or alt text" noun="image">
            <span role="group" aria-label="Show as" className="flex gap-1">
              <IconAction label="Grid" icon={<GridIcon className="size-4" />} active={view === "grid"} onPress={() => show("grid")} />
              <IconAction label="List" icon={<ListIcon className="size-4" />} active={view === "list"} onPress={() => show("list")} />
            </span>
          </ListSearch>
          {view === "grid" ? (
            <ImageGrid images={data?.images} error={list.error} nothing={q ? `No image matches “${q}”.` : "Nothing on this page."} actions={actions} menu={menu} />
          ) : (
          <ListTable
            label="Images"
            rows={data?.images}
            error={list.error}
            id={(img) => img.id}
            nothing={q ? `No image matches “${q}”.` : undefined}
            columns={[
              {
                title: "Preview",
                leads: true,
                cell: (img) => (
                  <Thumbnail of={img} className="size-10 rounded border border-border bg-surface-secondary" />
                ),
              },
              {
                title: "Title",
                names: true,
                cell: (img) => (
                  <TextLink to={`/media/${img.id}`} className="font-medium">
                    {img.title}
                  </TextLink>
                ),
              },
              {
                title: "Alt text",
                cell: (img) =>
                  canEdit ? (
                    <input
                      defaultValue={typed.get(img.id) ?? img.alt_text ?? ""}
                      aria-label={`Alt text for ${img.title}`}
                      onChange={({ target: { value } }) => void (value === (img.alt_text ?? "") ? typed.delete(img.id) : typed.set(img.id, value))}
                      onBlur={() => void saveAlt(img)}
                      placeholder="Describe the image"
                      className={`w-full min-w-40 @max-[40rem]:min-w-0 rounded-md border bg-field px-2 py-1 text-sm text-foreground outline-none placeholder:text-field-placeholder focus:ring-2 focus:ring-focus ${
                        img.alt_text ? "border-border" : "border-warning"
                      }`}
                    />
                  ) : (
                    img.alt_text || <span className="text-muted">—</span>
                  ),
              },
              { title: "Dimensions", className: "whitespace-nowrap text-muted", cell: (img) => `${img.width}×${img.height}` },
              { title: "Size", className: "whitespace-nowrap text-muted", cell: (img) => fileSize(img.size) },
            ]}
            actions={actions}
          />
          )}
          <ListPager list={list} />
          {canEdit && view === "list" && <MutedText className="mt-3">Screen readers say the alt text aloud. It is saved when you leave its box.</MutedText>}
        </>
      )}
      {isStuck && <UnsavedChangesDialog guard={guard} />}
    </div>
  );
}

type Buttons = (img: MediaImage) => ReactNode;

function ImageGrid({ images, error, nothing, actions, menu }: { images?: MediaImage[]; error: Error | null; nothing: string; actions: Buttons; menu: Buttons }) {
  if (error && !images) return null;
  if (images?.length === 0) return <MutedText className="block py-6">{nothing}</MutedText>;
  return (
    <ul aria-label="Images" aria-busy={!images} className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-4">
      {!images && Array.from({ length: 8 }, (_, i) => <li key={i} aria-hidden="true" className="late h-52 animate-pulse rounded-2xl bg-surface-secondary" />)}
      {images?.map((img) => (
        <li key={img.id} className="group @container overflow-hidden rounded-2xl border border-border bg-surface shadow-sm">
          <Link to={`/media/${img.id}`} className="block focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus">
            <Thumbnail of={img} className="aspect-[4/3] w-full bg-surface-secondary transition-opacity group-hover:opacity-90" />
            <span className="block truncate px-3 pt-2.5 text-sm font-medium">{img.title}</span>
          </Link>
          <div className="flex items-center justify-between gap-2 py-1 pr-1 pl-3">
            <span className="min-w-0 truncate text-xs text-muted">{img.alt_text ? `${img.width}×${img.height}` : <span className="text-warning-soft-foreground">No alt text</span>}</span>
            <span className="flex shrink-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100 @max-[12rem]:hidden [@media(hover:hover)]:opacity-0">{actions(img)}</span>
            {/* On a phone there is no room for all of them beside the words. */}
            <span className="hidden shrink-0 @max-[12rem]:flex">{menu(img)}</span>
          </div>
        </li>
      ))}
    </ul>
  );
}
