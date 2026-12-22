import { useNavigate } from "react-router-dom";
import { PERM } from "../auth";
import { RecordScreen, useRecordForm } from "../record-form";
import { MutedText } from "../ui";

export function UserFormPage() {
  const nav = useNavigate();
  const record = useRecordForm<{ fields: never[] }, { id: number }>({
    base: "/users",
    noun: "account",
    perm: PERM.userManage,
    whyNotReady: (typed) => (typed["email"]?.trim() && typed["password"] ? "" : "Email and password are required."),
    saved: (_, typed) => `${typed["email"]} can now sign in`,
    invalidates: ["/users", "/roles"],
    leave: ({ id }) => nav(`/users/${id}`, { replace: true }),
  });
  return (
    <RecordScreen
      record={record}
      title="Add user"
      description="The account is created straight away; share the password over a trusted channel."
      crumbs={[{ label: "Users", url: "/users" }, { label: "Add user" }]}
      target={{ resource: "users", label: record.form.values["email"] || "New account" }}
      back="/users"
      heading="Account"
      saveLabel="Create user"
      note={<MutedText>GoTail does not send invitation emails yet — pass the password on yourself.</MutedText>}
    />
  );
}
