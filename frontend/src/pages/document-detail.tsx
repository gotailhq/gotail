import { useParams } from "react-router-dom";
import { PERM, useCan } from "../auth";
import { fileSize } from "../format";
import { ExternalLinkIcon, FileIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { DocumentDetailData } from "../types";
import { IconAction, MutedText } from "../ui";

// The editable fields include those that the project's Config.DocumentModel adds.
export function DocumentDetailPage() {
  const { id = "" } = useParams();
  const can = useCan();
  const record = useRecordForm<DocumentDetailData>({
    base: "/documents",
    id,
    noun: "document",
    perm: PERM.mediaEdit,
    saved: () => "Document saved",
    invalidates: ["/documents"],
  });
  const doc = record.data?.document;
  const title = doc?.title || "Document";
  return (
    <RecordScreen
      record={record}
      title={title}
      description={doc && `${fileSize(doc.size)} · ${doc.mime}`}
      crumbs={[{ label: "Documents", url: "/documents" }, { label: title }]}
      target={{ resource: "documents", label: record.form.values["title"] || "Document", type: doc?.mime }}
      back="/documents"
      heading="Details"
      intro={
        doc && (
          <div className="mb-6 flex max-w-3xl items-center gap-3 rounded-xl border border-border bg-surface px-4 py-3">
            <span className="grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-surface-secondary text-muted">
              <FileIcon className="size-4" />
            </span>
            <div className="min-w-0 flex-1" title={doc.file_url}>
              <p className="text-sm font-medium">Stored file</p>
              <MutedText className="truncate">{doc.file_url}</MutedText>
            </div>
            <IconAction label="Download the original in a new tab" icon={<ExternalLinkIcon className="size-4" />} href={doc.file_url} />
          </div>
        )
      }
      note={<MutedText>Editing these fields never touches the stored file.</MutedText>}
      deletionWarning={
        can(PERM.mediaDelete) && (
          <>
            <strong>{title}</strong> will be removed from the library. Pages and blocks that reference it will lose the link.
          </>
        )
      }
    />
  );
}
