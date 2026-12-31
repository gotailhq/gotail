import type { ReactNode } from "react";
import { useParams } from "react-router-dom";
import { Card } from "@heroui/react";
import { PERM, useCan } from "../auth";
import { FileButtons } from "../files";
import { FocalPointPicker } from "../focal-point";
import { fileSize } from "../format";
import type { FormState } from "../formstate";
import { ExternalLinkIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { MediaDetailData, MediaImage } from "../types";
import { ExternalIcon } from "../buttons";
import { deletionOf } from "../trash";
import { MutedText, SectionTitle } from "../ui";
import { UsedOn, useUses } from "../uses";

// The editable fields include those that the project's Config.ImageModel adds.
export function MediaDetailPage() {
  const { id = "" } = useParams();
  const can = useCan();
  const record = useRecordForm<MediaDetailData>({
    base: "/media",
    id,
    noun: "image",
    perm: PERM.mediaEdit,
    editsOnly: true,
    saved: () => "Image saved",
    invalidates: ["/media"],
  });
  const uses = useUses(`/media/${id}`);
  const image = record.data?.image;
  const title = image?.title || "Image";
  return (
    <RecordScreen
      record={record}
      title={title}
      description={image && `${image.width}×${image.height} · ${fileSize(image.size)} · ${image.mime}`}
      crumbs={[{ label: "Images", url: "/media" }, { label: title }]}
      target={{ resource: "media", label: () => record.form.values["title"] || "Image", type: image?.mime }}
      back="/media"
      heading="Details"
      aside={
        image && (
          <Preview image={image} form={record.form}>
            <FileButtons
              kind="image"
              path={`/media/${id}`}
              title={image.title}
              now={{ name: image.title, url: image.file_url, size: image.size, mime: image.mime, width: image.width, height: image.height, thumbnail: image }}
              former={record.data?.former}
              uses={uses}
              form={record.form}
            />
          </Preview>
        )
      }
      deletionWarning={can(PERM.mediaDelete) && deletionOf("image", title, `/media/${id}`)}
    >
      <UsedOn kind="image" uses={uses} />
    </RecordScreen>
  );
}

function Preview({ image, form, children }: { image: MediaImage; form: FormState; children: ReactNode }) {
  return (
    <Card>
      <Card.Header>
        <SectionTitle>Preview</SectionTitle>
      </Card.Header>
      <Card.Content className="space-y-3">
        <FocalPointPicker image={image} form={form} />
        <div className="flex items-center justify-between gap-2" title={image.file_url}>
          <div className="min-w-0">
            <p className="text-sm font-medium">Stored file</p>
            <MutedText className="wrap-anywhere">{image.file_url}</MutedText>
          </div>
          <ExternalIcon label="Open the original in a new tab" icon={<ExternalLinkIcon className="size-4" />} href={image.file_url} />
        </div>
        {children}
      </Card.Content>
    </Card>
  );
}
