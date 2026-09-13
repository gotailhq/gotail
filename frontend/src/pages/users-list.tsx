import { useCallback, useEffect, useState } from "react";
import { Chip, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { UserRow } from "../types";
import { ErrorBanner, Loading, MutedText, PageHeader, TableSurface } from "../ui";

type ListData = { users: UserRow[] };

export function UsersListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api.get<ListData>("/users").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load users"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <div>
      <PageHeader title="Users" />

      {error && <ErrorBanner>{error}</ErrorBanner>}
      {!data && !error && <Loading />}

      {data && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Users">
                  <Table.Header>
                    <Table.Column style={{ minWidth: "220px" }}>Email</Table.Column>
                    <Table.Column style={{ minWidth: "160px" }}>Name</Table.Column>
                    <Table.Column>Status</Table.Column>
                    <Table.Column>Role</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.users.length === 0 && (
                      <Table.Row>
                        <Table.Cell colSpan={4} className="text-muted">
                          No users yet.
                        </Table.Cell>
                      </Table.Row>
                    )}
                    {data.users.map((u) => (
                      <Table.Row key={u.id}>
                        <Table.Cell className="font-medium">{u.email}</Table.Cell>
                        <Table.Cell className="text-muted">{u.name || "—"}</Table.Cell>
                        <Table.Cell>{u.is_active ? <Chip color="success" variant="soft">Active</Chip> : <Chip color="default" variant="soft">Inactive</Chip>}</Table.Cell>
                        <Table.Cell>
                          {u.is_superuser ? (
                            <Chip color="accent" variant="soft">
                              Superuser
                            </Chip>
                          ) : (
                            <span className="text-muted">—</span>
                          )}
                        </Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          {data.users.length > 0 && (
            <MutedText className="mt-3">
              {data.users.length} user{data.users.length === 1 ? "" : "s"}. Manage permissions from the site's root page.
            </MutedText>
          )}
        </>
      )}
    </div>
  );
}
