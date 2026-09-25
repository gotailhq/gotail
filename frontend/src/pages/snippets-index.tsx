import { useState } from "react";
import { Link } from "react-router-dom";
import { Table } from "@heroui/react";
import { ApiError } from "../api";
import { useApiQuery } from "../query";
import { EmptyState, ErrorBanner, IconLink, MutedText, PageHeader, TableSurface } from "../ui";
import { ChevronRightIcon, PlusIcon, SnippetIcon } from "../icons";
import { singularName } from "../format";
import { SNIPPET_TYPES_PATH, type SnippetType } from "../blocks/chooserdata";
import { useDocumentTitle } from "../hooks";

type Dash = { snippets: { name: string; count: number }[] };

// Directory of every registered snippet type. Snippet types are registered in
// Go code, so this screen is built from the API: one row per type, each opening
// its own list at /snippets/<table>.
export function SnippetsIndexPage() {
  // The registered types are one cached answer (see query.tsx): the sidebar, the
  // dashboard and every snippet picker read the same path. The screen keeps the
  // request's state, because it tells "not loaded" apart from "none registered".
  const { data: typesData, error: typesError, refetch } = useApiQuery<{ types: SnippetType[] }>(SNIPPET_TYPES_PATH);
  // The entry counts are a nice-to-have (they come from the dashboard summary,
  // keyed by display name), so a failure to load them shows nothing.
  const { data: dash } = useApiQuery<Dash>("/dashboard");
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  useDocumentTitle("Snippets");

  // Direct types live in the sidebar, so only the rest are listed here; when
  // none remain, the table is hidden entirely.
  const types = typesData?.types;
  const listed = (types ?? []).filter((t) => !t.direct);
  const failed = typesError ? (typesError instanceof ApiError ? typesError.message : "Failed to load snippet types") : "";
  const message = failed === dismissed ? "" : failed;
  const counts: Record<string, number> = Object.fromEntries((dash?.snippets ?? []).map((s) => [s.name, s.count]));

  const total = listed.length;

  return (
    <div>
      <PageHeader
        title="Snippets"
        description={
          total > 0
            ? `${total} type${total === 1 ? "" : "s"} of reusable content that pages and blocks can pick from.`
            : "Reusable content that pages and StreamField blocks can pick from."
        }
      />

      {message && (
        <ErrorBanner onDismiss={() => setDismissed(message)}>
          {message}
          <button type="button" onClick={() => void refetch()} className="ml-2 cursor-pointer underline">
            Retry
          </button>
        </ErrorBanner>
      )}
      
      {types && types.length === 0 && (
        <EmptyState
          icon={<SnippetIcon className="size-5" />}
          title="No snippet types registered"
          description="Snippet types are declared in the project's Go code with RegisterSnippet, then managed here."
        />
      )}

      {listed.length > 0 && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Snippet types">
                  <Table.Header>
                    <Table.Column isRowHeader style={{ minWidth: "220px" }}>Type</Table.Column>
                    <Table.Column style={{ minWidth: "180px" }}>Table</Table.Column>
                    <Table.Column>Entries</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {listed.map((t) => (
                      <Table.Row key={t.table}>
                        <Table.Cell>
                          <span className="flex items-center gap-2">
                            {t.icon === null ? (
                              <SnippetIcon className="size-4 shrink-0 text-muted" />
                            ) : t.icon ? (
                              <img src={t.icon} alt="" className="size-4 shrink-0" />
                            ) : null}
                            <Link to={`/snippets/${t.table}`} className="font-medium text-accent hover:underline">
                              {t.display_name}
                            </Link>
                          </span>
                        </Table.Cell>
                        <Table.Cell className="font-mono text-xs text-muted">{t.table}</Table.Cell>
                        <Table.Cell className="text-muted">
                          {counts[t.display_name] !== undefined ? counts[t.display_name] : "—"}
                        </Table.Cell>
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-2">
                            <IconLink
                              to={`/snippets/${t.table}`}
                              label={`Manage ${t.display_name}`}
                              icon={<ChevronRightIcon className="size-4" />}
                            />
                            <IconLink
                              to={`/snippets/${t.table}/new`}
                              label={`Add ${singularName(t.display_name) || "snippet"}`}
                              icon={<PlusIcon className="size-4" />}
                            />
                          </div>
                        </Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          <MutedText className="mt-3">
            Each type is a Go model registered with RegisterSnippet; editing an entry updates every page that uses it.
          </MutedText>
        </>
      )}
    </div>
  );
}
