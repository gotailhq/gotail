import { useParams } from "react-router-dom";
import { PERM } from "../auth";
import { RecordScreen, useRecordForm } from "../record-form";
import type { FieldView } from "../types";

export function SiteFormPage() {
  const { id } = useParams();
  const record = useRecordForm<{ fields: FieldView[] }, { id: number }>({
    base: "/sites",
    id,
    noun: "site",
    perm: PERM.settingsEdit,
    editsOnly: true,
    saved: () => "Site saved",
    invalidates: ["/sites", "/pages", "/redirects", "/me"],
    next: id ? undefined : (made) => `/settings/sites/${made.id}`,
  });
  const title = id ? record.data?.fields.find((f) => f.name === "hostname")?.value || "Site" : "New site";
  return (
    <RecordScreen
      record={record}
      title={title}
      crumbs={[{ label: "Settings", url: "/settings" }, { label: "Sites", url: "/settings/sites" }, { label: title }]}
      target={{ resource: "sites", label: () => record.form.values["hostname"] || "Site" }}
      back="/settings/sites"
      heading="Site"
    />
  );
}
