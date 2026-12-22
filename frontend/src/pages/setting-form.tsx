import { useParams } from "react-router-dom";
import { PERM } from "../auth";
import { RecordScreen, useRecordForm } from "../record-form";
import type { FieldView } from "../types";
import { MutedText } from "../ui";

type SettingForm = { type_name: string; description: string; fields: FieldView[] };

// The form of one setting type, which has a single row: there is no list and no new form.
export function SettingFormPage() {
  const { table = "" } = useParams();
  const record = useRecordForm<SettingForm>({
    base: "/settings",
    id: table,
    noun: "setting",
    perm: PERM.settingsEdit,
    saved: () => "Settings saved",
    invalidates: ["/settings"],
  });
  const name = record.data?.type_name ?? "Setting";
  const description = record.data?.description;
  return (
    <RecordScreen
      record={record}
      title={name}
      tabTitle={`Settings — ${name}`}
      crumbs={[{ label: "Settings", url: "/settings" }, { label: name }]}
      target={{ resource: "settings", label: name, type: table }}
      back="/settings"
      heading="Details"
      intro={description && <MutedText className="mb-4 block max-w-3xl">{description}</MutedText>}
    />
  );
}
