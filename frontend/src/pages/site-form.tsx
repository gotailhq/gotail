import { useParams } from "react-router-dom";
import { PERM } from "../auth";
import { RecordScreen, useRecordForm } from "../record-form";
import type { FieldView } from "../types";
import { MutedText } from "../ui";

export function SiteFormPage() {
  const { id } = useParams();
  const record = useRecordForm<{ fields: FieldView[] }, { id: number }>({
    base: "/sites",
    id,
    noun: "site",
    perm: PERM.settingsEdit,
    saved: () => "Site saved",
    invalidates: ["/sites", "/pages"],
    next: id ? undefined : (made) => `/settings/sites/${made.id}`,
  });
  const title = id ? record.data?.fields.find((f) => f.name === "hostname")?.value || "Site" : "New site";
  return (
    <RecordScreen
      record={record}
      title={title}
      crumbs={[{ label: "Settings", url: "/settings" }, { label: "Sites", url: "/settings/sites" }, { label: title }]}
      target={{ resource: "sites", label: record.form.values["hostname"] || "Site" }}
      back="/settings/sites"
      heading="Site"
      note={<MutedText>The root page answers at the start of the address, and the pages below it at the addresses below.</MutedText>}
    />
  );
}
