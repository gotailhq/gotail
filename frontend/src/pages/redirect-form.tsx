import { useParams, useSearchParams } from "react-router-dom";
import { PERM } from "../auth";
import { LinkIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { FieldView } from "../types";
import { MutedText } from "../ui";
import type { RedirectRow } from "./redirects";

type Form = {
  fields: FieldView[];
  // Set only when editing. The path and the site cannot change, so they are not fields.
  redirect?: RedirectRow;
};

export function RedirectFormPage() {
  const { id } = useParams();
  // ?path= fills in the old path of a new redirect.
  const oldPath = useSearchParams()[0].get("path");
  const record = useRecordForm<Form, { id: number }>({
    base: "/redirects",
    id,
    query: oldPath ? `?path=${encodeURIComponent(oldPath)}` : "",
    noun: "redirect",
    perm: PERM.settingsEdit,
    saved: () => (id ? "Redirect saved" : "Redirect added"),
    invalidates: ["/redirects"],
    next: id ? undefined : (made) => `/settings/redirects/${made.id}`,
  });
  const redirect = record.data?.redirect;
  const title = id ? redirect?.old_path ?? "Redirect" : "New redirect";
  return (
    <RecordScreen
      record={record}
      title={title}
      crumbs={[{ label: "Settings", url: "/settings" }, { label: "Redirects", url: "/settings/redirects" }, { label: title }]}
      target={{ resource: "redirects", label: redirect?.old_path ?? "New redirect", type: redirect?.to_kind }}
      back="/settings/redirects"
      heading={
        <span className="flex items-center gap-2">
          <LinkIcon className="size-4 text-muted" />
          Redirect
        </span>
      }
      intro={redirect && <OldAddress redirect={redirect} />}
      note={
        <MutedText>
          A page destination keeps working when the page moves again; a URL destination is for everything else, including paths that
          were never a page here.
        </MutedText>
      }
    />
  );
}

function OldAddress({ redirect }: { redirect: RedirectRow }) {
  return (
    <div className="mb-5 max-w-3xl">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <span className="text-muted">Answers for</span>
        <span className="font-mono font-medium">{redirect.old_path}</span>
        <span className="text-muted">on</span>
        {redirect.hostname ? (
          <span className="font-medium">{redirect.hostname}</span>
        ) : (
          <span className="text-muted">a site that no longer exists</span>
        )}
      </div>
      <MutedText className="mt-1 block">
        The path and the site cannot be changed here — delete this redirect and add another to move it.
      </MutedText>
      {redirect.broken && (
        <p className="mt-1 text-xs text-danger">
          The destination page is unpublished or no longer exists, so this redirect serves nobody — choose a new destination to fix it.
        </p>
      )}
    </div>
  );
}
