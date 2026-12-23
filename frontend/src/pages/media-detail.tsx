import { useParams } from "react-router-dom";
import { Card } from "@heroui/react";
import { PERM, useCan } from "../auth";
import { fileSize } from "../format";
import { ExternalLinkIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { MediaDetailData, MediaImage } from "../types";
import { IconAction, MutedText, SectionTitle } from "../ui";

// The editable fields include those that the project's Config.ImageModel adds.
export function MediaDetailPage() {
  const { id = "" } = useParams();
  const can = useCan();
  const record = useRecordForm<MediaDetailData>({
    base: "/media",
    id,
    noun: "image",
    perm: PERM.mediaEdit,
    saved: () => "Image saved",
    invalidates: ["/media"],
  });
  const image = record.data?.image;
  const title = image?.title || "Image";
  return (
    <RecordScreen
      record={record}
      title={title}
      description={image && `${image.width}×${image.height} · ${fileSize(image.size)} · ${image.mime}`}
      crumbs={[{ label: "Images", url: "/media" }, { label: title }]}
      target={{ resource: "media", label: record.form.values["title"] || "Image", type: image?.mime }}
      back="/media"
      heading="Details"
      aside={image && <Preview image={image} />}
      note={<MutedText>Thumbnails and crops are generated from this file; editing these fields never touches it.</MutedText>}
      deletionWarning={
        can(PERM.mediaDelete) && (
          <>
            <strong>{title}</strong> will be removed from the library, along with its thumbnails. Pages and blocks that reference it will
            lose the image.
          </>
        )
      }
    />
  );
}

function Preview({ image }: { image: MediaImage }) {
  return (
    <Card>
      <Card.Header>
        <SectionTitle>Preview</SectionTitle>
      </Card.Header>
      <Card.Content className="space-y-3">
        <img
          src={image.file_url}
          alt={image.alt_text ?? ""}
          className="w-full rounded-lg border border-border bg-surface-secondary object-contain"
        />
        <div className="flex items-center justify-between gap-2" title={image.file_url}>
          <div className="min-w-0">
            <p className="text-sm font-medium">Stored file</p>
            <MutedText className="truncate">{image.file_url}</MutedText>
          </div>
          <IconAction label="Open the original in a new tab" icon={<ExternalLinkIcon className="size-4" />} href={image.file_url} />
        </div>
      </Card.Content>
    </Card>
  );
}
