import { PERM } from "../auth";
import { RecordScreen, useRecordForm } from "../record-form";
import { MutedText } from "../ui";

export function UserFormPage() {
  const record = useRecordForm<{ fields: never[] }, { id: number }>({
    base: "/users",
    noun: "user",
    perm: PERM.userManage,
    whyNotReady: (typed) => (typed["email"]?.trim() && typed["password"] ? "" : "Email and password are required."),
    saved: (_, typed) => (typed["is_active"] === "" ? `${typed["email"]} was created, and cannot sign in yet` : `${typed["email"]} can now sign in`),
    invalidates: ["/users", "/roles"],
    next: ({ id }) => `/users/${id}`,
  });
  return (
    <RecordScreen
      record={record}
      title="New user"
      crumbs={[{ label: "Users", url: "/users" }, { label: "New user" }]}
      target={{ resource: "users", label: () => record.form.values["email"] || "New account" }}
      back="/users"
      heading="Account"
      note={<MutedText>The admin sends no email. Give the person the address of the admin and the password yourself.</MutedText>}
    />
  );
}
