import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";
import { invalidateApi } from "../query";

const news = (headline: string) => ({
  page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 },
  crumbs: [{ label: "All pages", url: "/pages" }, { label: "News" }],
  fields: [{ name: "headline", label: "Headline", kind: "text", value: headline }],
});

it("a refused publish does not bring the old text back", async () => {
  let headline = "Old";
  answer("get", "/pages/5", () => news(headline));
  answer("get", "/pages", { rows: [{ id: 5, title: "News", type: "models.Article", live: false, numchild: 0 }], total: 1 });
  answer("put", "/pages/5", ({ body }) => {
    headline = body.headline;
    return {};
  });
  answer("post", "/pages/5/publish", { error: "not today" }, 403);

  const user = await openAdmin("/pages/5");
  await user.clear(await screen.findByLabelText("Headline"));
  await user.type(screen.getByLabelText("Headline"), "New");
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Publish(?! later)/ }));
  expect(await screen.findByText("not today")).toBeInTheDocument();

  await user.click(screen.getByRole("link", { name: "All pages" }));
  await user.click(await screen.findByRole("link", { name: "News" }));
  expect(await screen.findByLabelText("Headline")).toHaveValue("New");
});

it("asks about an edit also when a link is pressed in the same moment", async () => {
  answer("get", "/pages/5", news("Old"));
  await openAdmin("/pages/5");
  const headline = await screen.findByLabelText("Headline");
  fireEvent.change(headline, { target: { value: "New" } });
  fireEvent.click(screen.getByRole("link", { name: "All pages" }));
  expect(await screen.findByRole("alertdialog", { name: "Unsaved changes" })).toBeInTheDocument();
  expect(headline).toHaveValue("New");
});

// live answers for a page that is online with a draft beside it, until that is discarded.
function live(more = {}) {
  let isDraft = true;
  answer("get", "/pages/5", () => {
    const { page, ...rest } = news(isDraft ? "Draft" : "Online");
    return { ...rest, version: isDraft ? "2" : "1", page: { ...page, live: true, has_unpublished_changes: isDraft }, ...(isDraft && more) };
  });
  return answer("post", "/pages/5/discard", () => {
    isDraft = false;
    return { message: "Draft discarded" };
  });
}

it("discarding a draft asks first, and brings the published version back", async () => {
  const sent = live();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByLabelText("Headline"), "!");
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Discard draft/ }));
  const question = within(await screen.findByRole("alertdialog", { name: "Discard the draft?" }));
  expect(question.getByText(/^The page goes back to the version that visitors see\./)).toHaveTextContent("The draft stays in the history, but your unsaved edits do not.");
  expect(sent).toHaveLength(0);
  await user.click(question.getByRole("button", { name: "Discard draft" }));
  expect(await screen.findByText("Draft discarded")).toBeInTheDocument();
  expect(sent.map((r) => r.query)).toEqual(["?version=2"]);
  expect(screen.getByLabelText("Headline")).toHaveValue("Online");
  expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await screen.findByRole("menuitem", { name: /^Unpublish/ });
  expect(screen.queryByRole("menuitem", { name: /^Discard draft/ })).not.toBeInTheDocument();
});

it("what publishing would change can be discarded where it is shown", async () => {
  const sent = live({ review: { status: "waiting", submitted_by: "Ines", submitted_at: "2026-12-01T09:00:00Z", own: true } });
  answer("get", "/pages/5/revisions/diff", { changes: [{ label: "Headline", status: "changed", old: "Online", new: "Draft" }] });
  const editor = { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit"] };
  const user = await openAdmin("/pages/5", editor);
  await user.click(await screen.findByRole("button", { name: "Unpublished changes" }));
  await user.click(within(await screen.findByRole("dialog", { name: "Not published yet" })).getByRole("button", { name: "Discard draft" }));
  const question = within(await screen.findByRole("alertdialog", { name: "Discard the draft?" }));
  expect(question.getByText(/^The page goes back/)).toHaveTextContent("The draft stays in the history. Nobody has to review it any more.");
  await user.click(question.getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(within(screen.getByRole("dialog", { name: "Not published yet" })).getByRole("button", { name: "Discard draft" })).toHaveFocus());
  await user.keyboard("{Enter}");
  await user.click(within(await screen.findByRole("alertdialog", { name: "Discard the draft?" })).getByRole("button", { name: "Discard draft" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(await screen.findByDisplayValue("Online")).toBeInTheDocument();
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Publishing actions" })).not.toBeInTheDocument(); // an editor has no other
});

it("the question about a draft keeps its words until it is gone", async () => {
  live({ review: { status: "waiting", submitted_by: "Ines", submitted_at: "2026-12-01T09:00:00Z", own: true } });
  const user = await openAdmin("/pages/5");
  await user.click(await screen.findByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Discard draft/ }));
  const question = await screen.findByRole("alertdialog", { name: "Discard the draft?" });
  const words: (string | null)[] = [];
  new MutationObserver(() => words.push(question.textContent)).observe(question, { subtree: true, childList: true, characterData: true });
  await user.click(within(question).getByRole("button", { name: "Discard draft" }));
  await waitFor(() => expect(question).not.toBeInTheDocument());
  expect(words.filter((text) => !text?.includes("Nobody has to review it any more."))).toEqual([]);
});

it("somebody who may only look cannot discard a draft", async () => {
  live();
  answer("get", "/pages/5/revisions/diff", { changes: [] });
  const user = await openAdmin("/pages/5", { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:publish"] });
  await user.click(await screen.findByRole("button", { name: "Unpublished changes" }));
  await screen.findByRole("dialog", { name: "Not published yet" });
  expect(screen.queryByRole("button", { name: "Discard draft" })).not.toBeInTheDocument();
});

it("the comparison goes when what it shows is published", async () => {
  let published = "2026-12-01T09:00:00Z";
  answer("get", "/pages/5", () => ({ ...news("New"), page: { ...news("New").page, live: true, has_unpublished_changes: published < "2026-12-02" }, version: "2", published }));
  answer("get", "/pages/5/revisions/diff", { changes: [{ label: "Headline", status: "changed", old: "Old", new: "New" }] });
  const user = await openAdmin("/pages/5");
  await user.click(await screen.findByRole("button", { name: "Unpublished changes" }));
  await screen.findByRole("dialog", { name: "Not published yet" });
  published = "2026-12-03T09:00:00Z";
  await act(() => invalidateApi("/pages/5"));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});
