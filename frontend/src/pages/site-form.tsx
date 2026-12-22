import { useNavigate, useParams } from "react-router-dom";
import { PERM } from "../auth";
import { RecordScreen, useRecordForm } from "../record-form";
import { MutedText } from "../ui";

export function SiteFormPage() {
  const { id } = useParams();
  const nav = useNavigate();
  const record = useRecordForm({
    base: "/sites",
    id,
    noun: "site",
    perm: PERM.settingsEdit,
    saved: () => "Site saved",
    invalidates: ["/sites"],
    leave: () => nav("/settings/sites"),
  });
  return (
    <RecordScreen
      record={record}
      title={id ? "Edit site" : "Add site"}
      crumbs={[{ label: "Sites", url: "/settings/sites" }, { label: id ? "Edit site" : "New site" }]}
      target={{ resource: "sites", label: record.form.values["hostname"] || "Site" }}
      back="/settings/sites"
      heading="Site"
      saveLabel="Save site"
      note={
        <MutedText>
          A site maps a hostname to the page that serves <code className="font-mono">/</code> for that host. Exact hostnames win over
          the default site.
        </MutedText>
      }
    />
  );
}
