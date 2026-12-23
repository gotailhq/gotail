import { screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

const TYPES: Record<string, string[]> = { "": ["Article", "Section"], "3": ["Article"], "4": [] };

function serveForm() {
  answer("get", "/pages/new", ({ query }) => {
    const parent = new URLSearchParams(query).get("parent") ?? "";
    return {
      crumbs: [{ label: "Pages", url: "/pages" }, { label: parent === "3" ? "Stories" : "Home", url: `/pages?section=${parent || 2}` }],
      parent_url: parent === "3" ? "/stories" : "/",
      fields: [
        { name: "parent", label: "Parent page", kind: "page", value: parent || "2", required: true, is_parent: true },
        { name: "content_type", label: "Page type", kind: "select", required: true, options: TYPES[parent].map((t, i) => ({ value: `models.${t}`, label: t, selected: i === 0 })) },
        { name: "title", label: "Title", kind: "text", required: true },
        { name: "slug", label: "Slug", kind: "text", required: true },
      ],
    };
  });
  const row = (id: number, title: string, takes_pages: boolean) => ({ id, title, type: "models.Page", type_label: "Page", live: true, numchild: 0, takes_pages });
  answer("get", "/pages", ({ query }) =>
    query.includes("id=2") ? { rows: [row(2, "Home", true)], total: 1 } : query.includes("id=3") ? { rows: [row(3, "Stories", true)], total: 1 } : { rows: [row(3, "Stories", true), row(4, "Imprint", false)], total: 2 }
  );
}

it("another parent page brings its own types, and keeps what was typed", async () => {
  serveForm();
  const sent = answer("post", "/pages", { id: 9 }, 201);
  answer("get", "/pages/9", { page: { id: 9, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 }, crumbs: [], fields: [] });
  const user = await openAdmin("/pages/new");
  await user.type(await screen.findByLabelText(/^Title/), "Port at night");
  expect(screen.getByLabelText(/^Slug/)).toHaveValue("port-at-night");
  expect(screen.getByText("/port-at-night")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: /Page type/ }));
  await user.click(await screen.findByRole("option", { name: "Section" }));

  await user.click(screen.getByRole("button", { name: "Change page" }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(await dialog.findByTitle("No page goes below this one.")).toHaveTextContent("Imprint");
  await user.click(dialog.getByRole("button", { name: "Stories" }));
  await user.click(dialog.getByRole("button", { name: "Select page" }));
  expect(await screen.findByText("/stories/port-at-night")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: /Page type/ })).toHaveTextContent("Article");
  expect(screen.getByLabelText(/^Title/)).toHaveValue("Port at night");
  expect(within(screen.getByRole("navigation", { name: "Breadcrumbs" })).getAllByRole("listitem").map((c) => c.textContent)).toEqual(["Pages", "Stories", "New page"]);

  await user.click(screen.getByRole("button", { name: "Create page" }));
  await waitFor(() => expect(currentPath()).toBe("/pages/9"));
  expect(sent.map((r) => r.body)).toEqual([{ parent: "3", content_type: "models.Article", title: "Port at night", slug: "port-at-night" }]);
});

it("says so when no page goes below the parent", async () => {
  serveForm();
  await openAdmin("/pages/new?parent=4");
  expect(await screen.findByText(/No page goes below this one/)).toBeInTheDocument();
  expect(screen.queryByLabelText(/^Title/)).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Create page" })).toBeDisabled();
});
