import { useParams } from "react-router-dom";
import { PERM, useCan } from "../auth";
import { FileButtons } from "../files";
import { fileSize } from "../format";
import { ExternalLinkIcon, FileIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { DocumentDetailData } from "../types";
import { ExternalIcon } from "../buttons";
import { deletionOf } from "../trash";
import { MutedText } from "../ui";
import { UsedOn, useUses } from "../uses";

// The editable fields include those that the project's Config.DocumentModel adds.
export function DocumentDetailPage() {
  const { id = "" } = useParams();
  const can = useCan();
  const record = useRecordForm<DocumentDetailData>({
    base: "/documents",
    id,
    noun: "document",
    perm: PERM.mediaEdit,
    editsOnly: true,
    saved: () => "Document saved",
    invalidates: ["/documents"],
  });
  const uses = useUses(`/documents/${id}`);
  const doc = record.data?.document;
  const title = doc?.title || "Document";
  return (
    <RecordScreen
      record={record}
      title={title}
      description={doc && `${fileSize(doc.size)} · ${doc.mime}`}
      crumbs={[{ label: "Documents", url: "/documents" }, { label: title }]}
      target={{ resource: "documents", label: () => record.form.values["title"] || "Document", type: doc?.mime }}
      back="/documents"
      heading="Details"
      intro={
        doc && (
          <div className="mb-6 max-w-3xl space-y-3 rounded-xl border border-border bg-surface px-4 py-3">
            <div className="flex items-center gap-3">
              <span className="grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-surface-secondary text-muted">
                <FileIcon className="size-4" />
              </span>
              <div className="min-w-0 flex-1" title={doc.file_url}>
                <p className="text-sm font-medium">Stored file</p>
                <MutedText className="wrap-anywhere">{doc.file_url}</MutedText>
              </div>
              <ExternalIcon label="Download the original in a new tab" icon={<ExternalLinkIcon className="size-4" />} href={doc.file_url} />
            </div>
            <FileButtons
              kind="document"
              path={`/documents/${id}`}
              title={doc.title}
              now={{ name: record.form.saved["download_filename"] || doc.title, url: doc.file_url, size: doc.size, mime: doc.mime }}
              former={record.data?.former}
              uses={uses}
              form={record.form}
            />
          </div>
        )
      }
      deletionWarning={can(PERM.mediaDelete) && deletionOf("document", title, `/documents/${id}`)}
    >
      <UsedOn kind="document" uses={uses} />
    </RecordScreen>
  );
}
