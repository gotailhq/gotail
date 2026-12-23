import { Allowed, PERM, useCan } from "../auth";
import { api } from "../api";
import { fileSize } from "../format";
import { RowActions } from "../extension-actions";
import { useDocumentTitle } from "../hooks";
import { ExternalLinkIcon, ImageIcon, PencilIcon } from "../icons";
import { ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { invalidateApi } from "../query";
import { useToast } from "../toast";
import { thumbURL, type MediaImage } from "../types";
import { DeleteAction, EmptyState, FailureBanner, IconAction, IconLink, LinkButton, MutedText, PageHeader } from "../ui";
import { UploadPanel } from "../upload";

export function MediaListPage() {
  const list = useSearchList<{ images: MediaImage[]; total: number }>("/media", "images");
  const { data, failure, q, total } = list;
  const toast = useToast();
  const canEdit = useCan()(PERM.mediaEdit);
  useDocumentTitle("Images");

  async function saveAlt(image: MediaImage, alt: string) {
    if (alt === (image.alt_text ?? "")) return;
    try {
      await api.put(`/media/${image.id}`, { alt_text: alt });
      toast("ok", "Alt text saved");
      await invalidateApi("/media");
    } catch (err) {
      failure.show(err, "Failed to save the alt text");
    }
  }

  async function remove(image: MediaImage) {
    await api.del(`/media/${image.id}`);
    toast("ok", "Image deleted");
    await invalidateApi("/media");
  }

  return (
    <div>
      <PageHeader title="Images" description="Upload an image once, and use it on any page." />
      <FailureBanner failure={failure} retry={list.refetch} />
      <Allowed perm={PERM.mediaUpload}>
        <UploadPanel kind="image" />
      </Allowed>
      {data && total === 0 && !q ? (
        <EmptyState icon={<ImageIcon className="size-5" />} title="No images yet" description="The images you upload can be picked on every page." />
      ) : (
        <>
          <ListSearch list={list} placeholder="Search by title or alt text" noun="image" />
          <ListTable
            label="Images"
            rows={data?.images}
            error={list.error}
            id={(img) => img.id}
            nothing={q ? `No image matches “${q}”.` : undefined}
            columns={[
              {
                title: "Preview",
                min: 72,
                cell: (img) => (
                  <img src={thumbURL(img)} alt="" loading="lazy" className="size-10 rounded border border-border bg-surface-secondary object-cover" />
                ),
              },
              {
                title: "Title",
                min: 160,
                names: true,
                cell: (img) => (
                  <LinkButton to={`/media/${img.id}`} className="font-medium">
                    {img.title}
                  </LinkButton>
                ),
              },
              {
                title: "Alt text",
                min: 240,
                cell: (img) =>
                  canEdit ? (
                    <input
                      defaultValue={img.alt_text ?? ""}
                      aria-label={`Alt text for ${img.title}`}
                      onBlur={(e) => void saveAlt(img, e.target.value)}
                      placeholder="Describe the image"
                      className={`w-full min-w-40 rounded-md border bg-field px-2 py-1 text-sm text-foreground outline-none placeholder:text-field-placeholder focus:ring-2 focus:ring-focus ${
                        img.alt_text ? "border-border" : "border-warning"
                      }`}
                    />
                  ) : (
                    img.alt_text || <span className="text-muted">—</span>
                  ),
              },
              { title: "Dimensions", className: "text-muted", cell: (img) => `${img.width}×${img.height}` },
              { title: "Size", className: "text-muted", cell: (img) => fileSize(img.size) },
            ]}
            actions={(img) => (
              <>
                <RowActions resource="media" target={{ id: img.id, label: img.title, type: img.mime }} />
                <IconLink to={`/media/${img.id}`} label={`Edit ${img.title}`} icon={<PencilIcon className="size-4" />} />
                <IconAction label={`Open ${img.title} in a new tab`} icon={<ExternalLinkIcon className="size-4" />} href={img.file_url} />
                <Allowed perm={PERM.mediaDelete}>
                  <DeleteAction
                    title="Delete this image?"
                    body={
                      <>
                        <strong>{img.title}</strong> will be removed from the library. Pages that show it will lose it.
                      </>
                    }
                    action={() => remove(img)}
                  />
                </Allowed>
              </>
            )}
          />
          <ListPager list={list} />
          {canEdit && <MutedText className="mt-3">Screen readers say the alt text aloud. It is saved when you leave its box.</MutedText>}
        </>
      )}
    </div>
  );
}
