import { useNavigate, useParams } from "react-router-dom";
import { PERM, useCan } from "../auth";
import { HistoryIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { FieldView } from "../types";
import { ActionButton } from "../ui";

export function SnippetFormPage() {
  const { table = "", id } = useParams();
  const nav = useNavigate();
  const can = useCan();
  const list = `/snippets/${table}`;
  const record = useRecordForm<{ type_name: string; fields: FieldView[] }>({
    base: list,
    id,
    noun: "entry",
    perm: PERM.snippetEdit,
    saved: () => "Entry saved",
    invalidates: ["/snippets"],
    leave: () => nav(list),
  });
  const { data, form } = record;
  const verb = id ? "Edit" : "New";
  return (
    <RecordScreen
      record={record}
      title={`${verb} entry`}
      tabTitle={`${verb} ${data?.type_name ?? "snippet"}`}
      crumbs={[{ label: data?.type_name ?? "Snippets", url: list }, { label: verb }]}
      target={{ resource: "snippets", label: form.values[data?.fields[0]?.name ?? ""] || "New entry", type: table }}
      back={list}
      heading="Details"
      links={
        id && (
          <ActionButton to={`${list}/${id}/revisions`} variant="tertiary" icon={<HistoryIcon className="size-4" />}>
            Revisions
          </ActionButton>
        )
      }
      deletionWarning={can(PERM.snippetDelete) && "This entry will be removed. Content that references it will lose it. This cannot be undone."}
    />
  );
}
