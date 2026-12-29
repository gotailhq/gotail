import { act, screen, waitFor, within } from "@testing-library/react";
import { HttpResponse } from "msw";
import { afterEach, expect, it, onTestFinished, vi } from "vitest";
import { openAdmin } from "../test/admin";
import { answer } from "../test/server";
import { router } from "./router";

afterEach(() => void vi.unstubAllGlobals());

function uploads(reply: (n: number) => Response | Promise<Response>) {
  const sent = { count: 0 };
  const real = window.fetch;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => (init?.body instanceof FormData ? reply(++sent.count) : real(url, init)));
  return sent;
}

const proxyPage = (status: number) => new Response("<h1>no</h1>", { status });
const file = (name: string) => new File(["x"], name, { type: "image/png" });

it("a file that a proxy refuses is sent once, and stays in the list with the reason", async () => {
  answer("get", "/media", { images: [], total: 0 });
  const sent = uploads(() => proxyPage(413));
  const user = await openAdmin("/media");
  await user.upload(await screen.findByLabelText("choose files"), file("large.png"));
  const list = within(await screen.findByRole("list", { name: "Uploads" }));
  expect(await list.findByText("This is too large for the server.")).toBeInTheDocument();
  expect(sent.count).toBe(1);
});

it("a file that is refused after the editor has left the screen is named there", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  let go = () => {};
  const gate = new Promise<void>((open) => (go = open));
  uploads(async (n) => (await gate, n === 2 ? Response.json({ error: "Not an image." }, { status: 400 }) : Response.json({ image: {} })));
  const user = await openAdmin("/media");
  await user.upload(await screen.findByLabelText("choose files"), [file("a.png"), file("b.png"), file("c.png")]);
  await act(() => router.navigate("/documents"));
  await screen.findByText("No documents yet");
  go();
  expect(await screen.findByText("b.png was not uploaded: Not an image.")).toBeInTheDocument();
  expect(screen.getByText("2 images uploaded")).toBeInTheDocument();
});

it("a page of a list that cannot be loaded says so, and can be loaded again", async () => {
  let isDown = true;
  const people = (from: number) => Array.from({ length: 20 }, (_, i) => ({ id: from + i, email: `person${from + i}@example.com`, is_active: true }));
  const asked = answer("get", "/users", ({ query }) => (query.includes("&page=2&") ? (isDown ? proxyPage(413) : { users: people(21), total: 40 }) : { users: people(1), total: 40 }));
  const user = await openAdmin("/users");
  await screen.findByText("person1@example.com");
  await user.click(screen.getByRole("button", { name: "Next page" }));
  expect(await screen.findByText("This is too large for the server.")).toBeInTheDocument();
  isDown = false;
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByText("person21@example.com")).toBeInTheDocument();
  expect(asked.at(-1)!.query).toContain("&page=2&");
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("without a connection a list says so, and comes by itself when it is back", async () => {
  answer("get", "/pages", { rows: [], total: 0 });
  const user = await openAdmin("/pages");
  answer("get", "/users", () => HttpResponse.error());
  window.dispatchEvent(new Event("offline"));
  await user.click(await screen.findByRole("link", { name: "Users" }));
  expect(await screen.findByText("The server does not answer. Check your connection and try again.")).toBeInTheDocument();
  answer("get", "/users", { users: [{ id: 1, email: "person@example.com", is_active: true }], total: 1 });
  window.dispatchEvent(new Event("online"));
  expect(await screen.findByText("person@example.com")).toBeInTheDocument();
});

const article = (fields: object[]) => ({ page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 }, crumbs: [], review: null, version: "v1", fields });

it("a chooser says that its list could not be loaded, instead of that it is empty", async () => {
  answer("get", "/pages/5", article([{ name: "cover", label: "Cover", kind: "image", value: "" }]));
  answer("get", "/media", { error: "The database does not answer." }, 400);
  const user = await openAdmin("/pages/5");
  await user.click(await screen.findByRole("button", { name: "Choose image" }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(await dialog.findByText("The database does not answer.")).toBeInTheDocument();
  expect(dialog.queryByText(/No images/)).not.toBeInTheDocument();
  answer("get", "/media", { images: [{ id: 3, title: "Harbour", file_url: "/m/3.png" }], total: 1 });
  await user.click(dialog.getByRole("button", { name: "Retry" }));
  expect(await dialog.findByText("Harbour")).toBeInTheDocument();
});

it("Retry is only offered for a list that could not be loaded", async () => {
  answer("get", "/roles", { roles: [{ name: "writers", label: "Writers", user_count: 0, sections: [] }] });
  answer("get", "/pages/5/revisions", { title: "News", crumbs: [], total: 2, page: 1, per_page: 20, rows: [2, 1].map((id) => ({ id, created_by: "Ada", created_at: `2026-12-0${id}T09:00:00Z`, status: "draft" })) });
  answer("get", "/pages/5/revisions/diff", { changes: [{ label: "Title", status: "changed", old: "a", new: "b" }] });
  answer("post", "/pages/5/revisions/1/restore", { error: "The type is gone." }, 400);
  const user = await openAdmin("/pages/5/revisions");
  await user.click(await screen.findByRole("button", { name: /^Restore: version/ }));
  const restore = await screen.findByRole("button", { name: "Restore this version" });
  await waitFor(() => expect(restore).toBeEnabled());
  await user.click(restore);
  expect(await screen.findByText("The type is gone.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
});

it("the reason of a refusal stands above the buttons, and the refused field gets the focus", async () => {
  const text = (name: string, tab: string) => ({ name, label: name, kind: "text", value: "", tab });
  answer("get", "/pages/5", article([text("Title", "Content"), text("Summary", "Promote")]));
  answer("post", "/pages/5/publish", { error: "Summary is required.", fields: ["Summary"] }, 400);
  const user = await openAdmin("/pages/5");
  await user.click(await screen.findByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Publish(?! later)/ }));
  const reason = await screen.findByRole("alert");
  expect(reason).toHaveTextContent("Summary is required.");
  expect(reason.closest(".action-bar")).not.toBeNull();
  const summary = screen.getByRole("textbox", { name: "Summary" });
  await waitFor(() => expect(summary).toHaveFocus());
  expect(summary).toHaveAccessibleDescription("Summary is required.");
  expect(screen.getByRole("tab", { name: "Promote, needs attention" })).toBeInTheDocument();
  await user.click(within(reason).getByRole("button", { name: "Dismiss" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(summary).not.toHaveAccessibleDescription();
  expect(screen.getByRole("tab", { name: "Promote" })).toBeInTheDocument();
});

it("every refused field is marked until somebody changes it", async () => {
  const text = (name: string) => ({ name, label: name, kind: "text", value: "" });
  answer("get", "/pages/5", article([text("Title"), text("Summary"), { ...text("Body"), kind: "rich_text" }]));
  answer("post", "/pages/5/publish", { error: "Summary and Body are required.", fields: ["Summary", "Body"] }, 400);
  const user = await openAdmin("/pages/5");
  const publish = async () => {
    await user.click(await screen.findByRole("button", { name: "Publishing actions" }));
    await user.click(await screen.findByRole("menuitem", { name: /^Publish(?! later)/ }));
  };
  await publish();
  expect(await screen.findAllByText("This is required.")).toHaveLength(2);
  const summary = screen.getByRole("textbox", { name: "Summary" });
  expect(summary).toBeInvalid();
  expect(screen.getByRole("textbox", { name: "Title" })).toBeValid();
  expect(screen.getByRole("group", { name: "Body" })).toHaveAccessibleDescription("This is required.");
  await user.type(summary, "At last");
  expect(summary).toBeValid();
  expect(summary).not.toHaveAccessibleDescription();
  expect(screen.getAllByText("This is required.")).toHaveLength(1);
  await user.clear(summary); // nothing has changed after all
  expect(summary).toBeInvalid();
});

for (const [kind, role, name] of [["number", "textbox", "Rating"], ["datetime", "spinbutton", /^month/], ["image", "button", "Choose image"]] as const) {
  it(`a refused ${kind} gets the focus, and says why before its help`, async () => {
    answer("get", "/pages/5", article([{ name: "title", label: "Title", kind: "text", value: "News" }, { name: "it", label: "Rating", kind, value: "", help_text: "Where it counts." }]));
    answer("put", "/pages/5", { error: "Rating is required.", fields: ["it"] }, 400);
    const user = await openAdmin("/pages/5");
    const control = await screen.findByRole(role, { name }); // some come a little later
    await user.type(await screen.findByRole("textbox", { name: "Title" }), "s");
    await user.keyboard("{Control>}s{/Control}");
    await waitFor(() => expect(control).toHaveFocus());
    expect(control.closest(kind === "image" ? "[role=group]" : "[aria-describedby]")).toHaveAccessibleDescription(/Rating is required\. ?Where it counts\./);
  });
}

it("a refused text gets the focus, also when there are so many that it has no editor yet", async () => {
  vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} }); // nothing comes near the window
  onTestFinished(() => void vi.unstubAllGlobals());
  const text = (name: string) => ({ name, label: name, kind: "rich_text", value: "<p>Fog</p>" });
  answer("get", "/pages/5", article([{ name: "title", label: "Title", kind: "text", value: "News" }, ...Array.from({ length: 5 }, (_, i) => text(`Part ${i}`)), text("Last")]));
  answer("put", "/pages/5", { error: "Last is required.", fields: ["Last"] }, 400);
  const user = await openAdmin("/pages/5");
  await waitFor(() => expect(document.querySelectorAll(".ProseMirror")).toHaveLength(4));
  expect(screen.getByRole("textbox", { name: "Last" })).not.toHaveAttribute("contenteditable");
  await user.type(screen.getByRole("textbox", { name: "Title" }), "s");
  await user.keyboard("{Control>}s{/Control}");
  await waitFor(() => expect(screen.getByRole("textbox", { name: "Last" })).toHaveFocus());
  expect(screen.getByRole("textbox", { name: "Last" })).toHaveAttribute("contenteditable", "true");
});
