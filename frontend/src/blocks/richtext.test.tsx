import { act, screen, waitFor } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer } from "../../test/server";
import type { RichText, RichTextEditorSpec } from "../extensions";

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
