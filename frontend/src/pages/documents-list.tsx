import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { extOf, fileSize } from "../format";
import { RowActions } from "../action-buttons";
import { useDocumentTitle } from "../hooks";
import { DownloadIcon, FileIcon } from "../icons";
import { EditLink, ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { invalidateApi } from "../query";
import type { MediaDocument } from "../types";
import { DeleteAction } from "../confirm";
import { EmptyState, FailureBanner, PageHeader } from "../ui";
import { IconAction, TextLink } from "../buttons";
import { toastDeleted, TrashLink, WhatHappens, type Trashed } from "../trash";
import { UploadPanel } from "../upload";

export function DocumentsListPage() {
  const list = useSearchList<{ documents: MediaDocument[]; total: number }>("/documents", "documents");
  const { data, failure, q, total } = list;
  useDocumentTitle("Documents");

  async function remove(doc: MediaDocument) {
    const gone = await api.del<Trashed>(`/documents/${doc.id}`);
    toastDeleted("Document deleted", [gone], "/documents");
    await invalidateApi("/documents");
  }

  return (
    <div>
      <PageHeader title="Documents" description="Upload a file once, and link to it wherever you need it.">
        <TrashLink kind="document" perm={PERM.mediaDelete} />
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />
      <Allowed perm={PERM.mediaUpload}>
        <UploadPanel kind="document" />
      </Allowed>
      {data && total === 0 && !q ? (
        <EmptyState icon={<FileIcon className="size-5" />} title="No documents yet" description="The files you upload are listed here." />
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
                cell: (doc) => (
                  <TextLink to={`/documents/${doc.id}`} className="font-medium">
                    {doc.title}
                  </TextLink>
                ),
              },
              { title: "Type", className: "text-muted", cell: (doc) => extOf(doc.file_url) || "File" },
              { title: "Size", className: "whitespace-nowrap text-muted", cell: (doc) => fileSize(doc.size) },
            ]}
            actions={(doc) => (
              <>
                <RowActions resource="documents" target={{ id: doc.id, label: doc.title, type: doc.mime }} />
                <EditLink to={`/documents/${doc.id}`} name={doc.title} perm={PERM.mediaEdit} />
                <IconAction label={`Download ${doc.title}`} icon={<DownloadIcon className="size-4" />} href={doc.file_url} />
                <Allowed perm={PERM.mediaDelete}>
                  <DeleteAction
                    title="Delete this document?"
                    body={
                      <WhatHappens name={doc.title}>Links to it stop working.</WhatHappens>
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
