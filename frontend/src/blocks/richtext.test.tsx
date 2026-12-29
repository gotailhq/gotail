import { act, screen, waitFor } from "@testing-library/react";
import { expect, it, onTestFinished, vi } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";
import type { RichText } from "../actions";
import type { RichTextEditorSpec } from "../extensions";

const gotail = (window as any).gotailAdmin;
const register = (name: string, spec: unknown) => act(() => void gotail[name](spec));

// A plain text area in place of the built-in editor, the way a library would bring its own.
const plain: RichTextEditorSpec = {
  render(el, ctx) {
    const area = Object.assign(document.createElement("textarea"), { value: ctx.value, readOnly: ctx.readOnly });
    area.setAttribute("aria-label", ctx.label);
    area.oninput = () => ctx.onChange(area.value);
    el.append(ctx.actions, area);
    return {
      setValue: (value) => void (area.value = value),
      selection: () => area.value.slice(area.selectionStart, area.selectionEnd),
      insert: (value) => {
        if (!area.isConnected) throw new Error("the editor is gone");
        area.setRangeText(value);
        ctx.onChange(area.value);
      },
      destroy: () => area.remove(),
    };
  },
};

async function openPage(features?: object) {
  let stored = "one two";
  answer("get", "/pages/7", () => ({
    page: { id: 7, title: "About", type: "models.Page", live: false, numchild: 0 },
    crumbs: [],
    fields: [{ name: "body", label: "Body", kind: "rich_text", value: stored, features }],
  }));
  answer("put", "/pages/7", ({ body }) => {
    stored = body.body;
    return {};
  });
  const user = await openAdmin("/pages/7");
  const area = await screen.findByRole<HTMLTextAreaElement>("textbox", { name: "Body" });
  const save = async () => {
    await user.click(screen.getByRole("button", { name: "Save draft" }));
    await screen.findByText("Draft saved");
    return stored;
  };
  return { user, area, save };
}

it("a script's own editor gets the text, and what it reports is saved", async () => {
  register("registerRichTextEditor", plain);
  const { user, area, save } = await openPage();
  expect(area).toHaveValue("one two");
  await user.type(area, "!");
  expect(await save()).toBe("one two!");
});

// openMany shows five texts. The last one has html and no editor yet, and nothing comes near the window.
async function openMany(html: string) {
  vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} });
  onTestFinished(() => void vi.unstubAllGlobals());
  const text = (label: string, value: string) => ({ name: label, label, kind: "rich_text", value });
  answer("get", "/pages/7", {
    page: { id: 7, title: "About", type: "models.Page", live: false, numchild: 0 },
    crumbs: [],
    fields: [...Array.from({ length: 4 }, (_, i) => text(`Text ${i}`, "<p>Fog</p>")), text("Last", html)],
  });
  const user = await openAdmin("/pages/7");
  const last = () => screen.getByRole("textbox", { name: "Last" });
  await screen.findByRole("textbox", { name: "Last" });
  return { user, last };
}

it("a text that has no editor yet shows its words in their form, and nothing else of its HTML", async () => {
  const { last } = await openMany(`<h2 onclick="x()">Fog</h2><p></p><ul><li>By <a href="/x">train</a></li></ul><p><img src="/x.png" onerror="x()"></p><div style="color:red">In a <span>box</span></div>`);
  expect(last().firstElementChild!.innerHTML).toBe("<h2>Fog</h2><p><br></p><ul><li>By <a>train</a></li></ul><p><img></p>In a box");
});

it("the keyboard goes on into a script's own editor that comes only then", async () => {
  register("registerRichTextEditor", plain);
  const { user, last } = await openMany("one");
  expect(last()).not.toHaveValue("one");
  act(() => last().focus());
  await waitFor(() => expect(last()).toHaveFocus());
  await user.keyboard("!");
  expect(last()).toHaveValue("one!");
});

it("an editor finds the pages of a front end where visitors see them", async () => {
  let lookUp: (address: string) => Promise<{ url: string } | null>;
  const spec: RichTextEditorSpec = {
    render(el, ctx) {
      lookUp = ctx.lookUp;
      return plain.render(el, ctx);
    },
  };
  register("registerRichTextEditor", spec);
  answer("get", "/pages", { rows: [{ id: 3, title: "Cranes", url: "/cranes", link: "https://front.test/cranes" }], total: 1 });
  await openPage();
  expect(await lookUp!("page:3")).toMatchObject({ url: "https://front.test/cranes" });
});

it("the actions of scripts work on another editor as well", async () => {
  let late: RichText | undefined;
  register("registerRichTextAction", {
    key: "shout",
    label: "Shout",
    when: ({ richText }: { richText: RichText }) => richText.selection !== "",
    run: ({ richText }: { richText: RichText }) => richText.insert(richText.selection.toUpperCase()),
  });
  register("registerRichTextAction", { key: "all", label: "Replace all", run: ({ richText }: { richText: RichText }) => richText.setHTML(`${richText.html}, three`) });
  register("registerRichTextAction", { key: "late", label: "Later", run: ({ richText }: { richText: RichText }) => void (late = richText) });
  const { user, area, save } = await openPage();
  expect(screen.queryByRole("button", { name: "Shout" })).not.toBeInTheDocument();
  area.setSelectionRange(4, 7);
  act(() => void document.dispatchEvent(new Event("selectionchange")));
  await user.click(await screen.findByRole("button", { name: "Shout" }));
  expect(area).toHaveValue("one TWO");
  await user.click(screen.getByRole("button", { name: "Replace all" }));
  expect(area).toHaveValue("one TWO, three");
  expect(await save()).toBe("one TWO, three");

  await user.click(screen.getByRole("button", { name: "Later" }));
  await openAdmin("/pages/new");
  await waitFor(() => expect(area).not.toBeInTheDocument());
  expect(() => late!.insert("too late")).not.toThrow();
});

it.each([
  [{ only: ["bold", "late"] }, ["Later"]],
  [{ without: ["late", "table"] }, ["Shout", "Replace all"]],
  [undefined, ["Shout", "Replace all", "Later"]],
])("with the features %j a text has only these actions of scripts: %j", async (features, want) => {
  const { area } = await openPage(features);
  area.setSelectionRange(0, 3);
  act(() => void document.dispatchEvent(new Event("selectionchange")));
  const names = ["Shout", "Replace all", "Later"];
  await waitFor(() => expect(names.filter((name) => screen.queryByRole("button", { name }))).toEqual(want));
});

it("the save event tells what was sent, also when the text changes right after", async () => {
  const told = vi.fn();
  act(() => gotail.on("save", told));
  register("registerRichTextAction", {
    key: "sign",
    label: "Sign",
    run: ({ richText, save }: { richText: RichText; save: () => Promise<void> }) => {
      richText.setHTML("signed");
      const saved = save();
      richText.setHTML("signed twice");
      return saved;
    },
  });
  const { user } = await openPage({ only: ["sign"] });
  const sent = answer("put", "/pages/7", {});
  await user.click(screen.getByRole("button", { name: "Sign" }));
  await screen.findByText("Draft saved");
  expect(told).toHaveBeenCalledOnce();
  expect(told.mock.calls[0][0].data).toEqual(sent[0].body);
});

it("a script's own editor that fails does not take the form with it", async () => {
  const error = vi.spyOn(console, "error").mockImplementation(() => {});
  const selection = () => {
    throw new Error("nothing is selected");
  };
  register("registerRichTextEditor", { render: (el, ctx) => ({ ...plain.render(el, ctx), selection }) } satisfies RichTextEditorSpec);
  const { user, area, save } = await openPage();
  await user.type(area, "!");
  expect(await save()).toBe("one two!");
  expect(error).toHaveBeenCalledWith("gotailAdmin: rich text editor failed", new Error("nothing is selected"));
  error.mockRestore();
});

it("somebody who may not see images is told so, and gets no dialog", async () => {
  register("registerRichTextEditor", {
    render(el, ctx) {
      const { destroy, ...rest } = plain.render(el, ctx);
      const image = Object.assign(document.createElement("button"), { type: "button", textContent: "Image", onclick: () => void ctx.chooseImage() });
      el.append(image);
      return { ...rest, destroy: () => (image.remove(), destroy?.()) };
    },
  } satisfies RichTextEditorSpec);
  answer("get", "/settings/options", { label: "Options", fields: [{ name: "motto", label: "Motto", kind: "rich_text", value: "one" }] });
  const asked = answer("get", "/media", { error: "permission denied" }, 403);
  const user = await openAdmin("/settings/options", { ...superuser, is_superuser: false, permissions: ["admin:access", "settings:view", "settings:edit"] });
  await user.click(await screen.findByRole("button", { name: "Image" }));
  expect(await screen.findByText("Your group may not see images.")).toBeInTheDocument();
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(asked).toEqual([]);
});

it.each([
  ["may not see pages", undefined, { ...superuser, is_superuser: false, permissions: ["admin:access", "settings:view", "settings:edit"] }],
  ["changes an address", "https://example.com", superuser],
])("the link dialog does not ask for the pages when somebody %s", async (_, now, account) => {
  register("registerRichTextEditor", {
    render(el, ctx) {
      const { destroy, ...rest } = plain.render(el, ctx);
      const link = Object.assign(document.createElement("button"), { type: "button", textContent: "Link", onclick: () => void ctx.chooseLink(now) });
      el.append(link);
      return { ...rest, destroy: () => (link.remove(), destroy?.()) };
    },
  } satisfies RichTextEditorSpec);
  answer("get", "/settings/options", { label: "Options", fields: [{ name: "motto", label: "Motto", kind: "rich_text", value: "one" }] });
  const asked = answer("get", "/pages", { error: "You may not do this." }, 403);
  const user = await openAdmin("/settings/options", account);
  await user.click(await screen.findByRole("button", { name: "Link" }));
  expect(await screen.findByPlaceholderText("example.com/tickets")).toBeInTheDocument();
  await act(() => new Promise((done) => setTimeout(done, 50)));
  expect(asked).toEqual([]);
});
