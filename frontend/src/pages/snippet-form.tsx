import { useParams } from "react-router-dom";
import { PERM, useCan } from "../auth";
import { useSnippetTypes } from "../blocks/chooserdata";
import { HistoryIcon, PlusIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { Crumb, FieldView } from "../types";
import { ButtonLink } from "../buttons";
import { deletionOf } from "../trash";
import { kindOfEntry, UsedOn, useUses } from "../uses";

export function SnippetFormPage() {
  const { table = "", id } = useParams();
  const can = useCan();
  const list = `/snippets/${table}`;
  const type = useSnippetTypes().find((t) => t.table === table);
  const record = useRecordForm<{ title?: string; type_name: string; fields: FieldView[] }, { id: number }>({
    base: list,
    id,
    noun: "entry",
    perm: PERM.snippetEdit,
    saved: () => "Entry saved",
    invalidates: ["/snippets"],
    next: id ? undefined : (made) => `${list}/${made.id}`,
  });
  const uses = useUses(id ? `${list}/${id}` : "");
  const { data } = record;
  const title = id ? data?.title || "Entry" : "New entry";
  const crumbs: Crumb[] = [{ label: data?.type_name ?? type?.display_name ?? "Entries", url: list }, { label: title }];
  if (type && !type.direct) crumbs.unshift({ label: "Snippets", url: "/snippets" });
  return (
    <RecordScreen
      record={record}
      title={title}
      crumbs={crumbs}
      chips={
        id && can(PERM.snippetCreate) && (
          <ButtonLink to={`${list}/new`} variant="outline" icon={<PlusIcon className="size-4" />}>
            New entry
          </ButtonLink>
        )
      }
      target={{ resource: "snippets", label: () => title, type: table }}
      back={list}
      heading="Details"
      links={
        id && (
          <ButtonLink to={`${list}/${id}/revisions`} variant="tertiary" icon={<HistoryIcon className="size-4" />}>
            History
          </ButtonLink>
        )
      }
      deletionWarning={can(PERM.snippetDelete) && deletionOf(kindOfEntry(type), `${list}/${id}`, !type?.has_trash)}
    >
      {id && <UsedOn kind={kindOfEntry(type)} uses={uses} />}
    </RecordScreen>
  );
}
