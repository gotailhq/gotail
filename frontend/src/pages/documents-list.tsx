import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { extOf, fileSize } from "../format";
import { RowActions } from "../extension-actions";
import { useDocumentTitle } from "../hooks";
import { DownloadIcon, FileIcon, PencilIcon } from "../icons";
import { ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { invalidateApi } from "../query";
import { useToast } from "../toast";
import type { MediaDocument } from "../types";
import { DeleteAction, EmptyState, FailureBanner, IconAction, IconLink, LinkButton, PageHeader } from "../ui";
import { UploadPanel } from "../upload";

export function DocumentsListPage() {
  const list = useSearchList<{ documents: MediaDocument[]; total: number }>("/documents", "documents");
  const { data, failure, q, total } = list;
  const toast = useToast();
  useDocumentTitle("Documents");

  async function remove(doc: MediaDocument) {
    await api.del(`/documents/${doc.id}`);
    toast("ok", "Document deleted");
    await invalidateApi("/documents");
  }

  return (
    <div>
      <PageHeader title="Documents" description="Upload a file once, and link to it from any page." />
      <FailureBanner failure={failure} retry={list.refetch} />
      <Allowed perm={PERM.mediaUpload}>
        <UploadPanel kind="document" />
      </Allowed>
      {data && total === 0 && !q ? (
        <EmptyState icon={<FileIcon className="size-5" />} title="No documents yet" description="The files you upload can be linked on every page." />
      ) : (
        <>
          <ListSearch list={list} placeholder="Search by title" noun="document" />
          <ListTable
            label="Documents"
            rows={data?.documents}
            error={list.error}
            id={(doc) => doc.id}
            nothing={q ? `No document matches “${q}”.` : undefined}
            columns={[
              {
                title: "Title",
                min: 200,
                cell: (doc) => (
                  <LinkButton to={`/documents/${doc.id}`} className="font-medium">
                    {doc.title}
                  </LinkButton>
                ),
              },
              { title: "Type", className: "text-muted", cell: (doc) => extOf(doc.file_url) || "File" },
              { title: "Size", className: "text-muted", cell: (doc) => fileSize(doc.size) },
            ]}
            actions={(doc) => (
              <>
                <RowActions resource="documents" target={{ id: doc.id, label: doc.title, type: doc.mime }} />
                <IconLink to={`/documents/${doc.id}`} label={`Edit ${doc.title}`} icon={<PencilIcon className="size-4" />} />
                <IconAction label={`Download ${doc.title}`} icon={<DownloadIcon className="size-4" />} href={doc.file_url} />
                <Allowed perm={PERM.mediaDelete}>
                  <DeleteAction
                    title="Delete this document?"
                    body={
                      <>
                        <strong>{doc.title}</strong> will be removed from the library. Links to it on pages will stop working.
                      </>
                    }
                    action={() => remove(doc)}
                  />
                </Allowed>
              </>
            )}
          />
          <ListPager list={list} />
        </>
      )}
    </div>
  );
}
