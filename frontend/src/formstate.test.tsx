import { act, renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useFormState } from "./formstate";
import type { FieldView } from "./types";

const text = (name: string, value: string): FieldView => ({ name, label: name, kind: "text", value });
const box = (name: string, checked: boolean): FieldView => ({ name, label: name, kind: "checkbox", checked });

function openForm(...fields: FieldView[]) {
  const view = renderHook((shown: FieldView[]) => useFormState(shown), { initialProps: fields });
  return {
    form: () => view.result.current,
    answer: (...next: FieldView[]) => view.rerender(next),
    edit: (name: string, value: string) => act(() => view.result.current.setValue(name, value)),
    tick: (name: string, on: boolean) => act(() => view.result.current.setCheckedValue(name, on)),
  };
}

type Form = ReturnType<typeof openForm>;

// save returns what was sent. meanwhile runs before the server answers.
async function save({ form }: Form, meanwhile = () => {}) {
  let sent = {};
  await act(async () => {
    await form().submit(async (body) => {
      sent = body;
      meanwhile();
    });
  });
  return sent;
}

describe("what is sent", () => {
  it("is every field as text, and a checkbox as 1 or nothing", async () => {
    const f = openForm(
      text("title", "Home"),
      { name: "notes", label: "Notes", kind: "textarea" },
      { name: "role", label: "Role", kind: "select", options: [{ value: "a", label: "A" }, { value: "b", label: "B", selected: true }] },
      box("live", true),
      box("hidden", false)
    );
    const body = { title: "Home", notes: "", role: "b", live: "1", hidden: "" };
    expect(f.form().data).toEqual(body);
    expect(await save(f)).toEqual(body);
  });

  it("includes an edit made right before the save", async () => {
    const f = openForm(text("title", "Old"), box("live", false));
    const send = vi.fn(async () => {});
    await act(async () => {
      f.form().setValue("title", "New");
      f.form().setCheckedValue("live", true);
      await f.form().submit(send);
    });
    expect(send).toHaveBeenCalledWith({ title: "New", live: "1" });
  });

  it("gives back what the server answered", async () => {
    const f = openForm(text("title", "Old"));
    expect(await act(() => f.form().submit(async () => 7))).toBe(7);
  });
});

describe("unsaved edits", () => {
  it("are known at once, also before the screen is drawn again", () => {
    const f = openForm(text("title", "Old"), box("live", false));
    const seen: boolean[] = [];
    act(() => {
      for (const edit of [
        () => f.form().setValue("title", "New"),
        () => f.form().setValue("title", "Old"),
        () => f.form().setCheckedValue("live", true),
      ]) {
        edit();
        seen.push(f.form().hasEdits());
      }
      expect(f.form().dirty).toBe(false);
    });
    expect(seen).toEqual([true, false, true]);
    expect(f.form().dirty).toBe(true);
  });

  it("are gone when the old value is back", () => {
    const f = openForm(text("title", "Old"), box("live", true));
    f.edit("title", "New");
    f.tick("live", false);
    f.edit("title", "Old");
    expect(f.form().dirty).toBe(true);
    f.tick("live", true);
    expect(f.form().dirty).toBe(false);
  });

  it("are gone the moment a save is done", async () => {
    const f = openForm(text("title", "Old"), box("live", false));
    f.edit("title", "New");
    f.tick("live", true);
    let after;
    await act(async () => {
      await f.form().submit(async () => {});
      after = [f.form().dirty, f.form().hasEdits()];
    });
    expect(after).toEqual([false, false]);
  });

  it("stay when the save is refused", async () => {
    const f = openForm(text("title", "Old"));
    f.edit("title", "New");
    await act(() => expect(f.form().submit(() => Promise.reject(new Error("no")))).rejects.toThrow("no"));
    expect(f.form()).toMatchObject({ values: { title: "New" }, dirty: true });
  });

  it("made while a save runs stay unsaved, and what was sent does not come back", async () => {
    const f = openForm(text("title", "Old"), text("notes", "Note"), box("live", false), box("hidden", false));
    f.edit("title", "New");
    f.tick("live", true);
    const sent = await save(f, () => {
      f.form().setValue("title", "Newer");
      f.form().setCheckedValue("hidden", true);
    });
    expect(sent).toEqual({ title: "New", notes: "Note", live: "1", hidden: "" });
    const now = { values: { title: "Newer", notes: "Note" }, checked: { live: true, hidden: true }, dirty: true };
    expect(f.form()).toMatchObject(now);

    f.answer(text("title", "New"), text("notes", "Note"), box("live", true), box("hidden", false));
    expect(f.form()).toMatchObject(now);
    f.edit("title", "New");
    f.tick("hidden", false);
    expect(f.form().dirty).toBe(false);
  });
});

describe("a new answer of the server", () => {
  it("fills a form that was still loading", () => {
    const f = openForm();
    expect(f.form().hasEdits()).toBe(false);
    f.answer(text("title", "Home"), box("live", true));
    expect(f.form()).toMatchObject({ values: { title: "Home" }, checked: { live: true }, dirty: false });
  });

  it("shows the value that the server corrected", async () => {
    const f = openForm(text("slug", "old"));
    f.edit("slug", " New Slug ");
    await save(f);
    f.answer(text("slug", "new-slug"));
    expect(f.form()).toMatchObject({ values: { slug: "new-slug" }, dirty: false });
  });

  it("replaces the untouched fields and keeps the edited ones", () => {
    const f = openForm(text("title", "Old"), text("notes", "Note"), box("live", false), box("hidden", false));
    f.edit("title", "Mine");
    f.tick("live", true);
    f.answer(text("title", "Theirs"), text("notes", "Their note"), box("live", false), box("hidden", true), text("added", "Yes"));
    expect(f.form()).toMatchObject({
      values: { title: "Mine", notes: "Their note", added: "Yes" },
      checked: { live: true, hidden: true },
      dirty: true,
    });
    f.edit("title", "Theirs");
    f.tick("live", false);
    expect(f.form().dirty).toBe(false);
  });
});

describe("a password", () => {
  const password: FieldView = { name: "password", label: "Password", kind: "password" };

  it("is sent once and then emptied", async () => {
    const f = openForm(text("email", "a@example.com"), password);
    f.edit("password", "secret123");
    expect(await save(f)).toEqual({ email: "a@example.com", password: "secret123" });
    expect(f.form()).toMatchObject({ values: { email: "a@example.com", password: "" }, dirty: false });
    expect(await save(f)).toMatchObject({ password: "" });
  });

  it("stays when a new one is typed while the save runs", async () => {
    const f = openForm(password);
    f.edit("password", "secret123");
    await save(f, () => f.form().setValue("password", "secret1234"));
    expect(f.form()).toMatchObject({ values: { password: "secret1234" }, dirty: true });
  });

  it("stays when the save is refused", async () => {
    const f = openForm(password);
    f.edit("password", "short");
    await act(() => expect(f.form().submit(() => Promise.reject(new Error("too short")))).rejects.toThrow());
    expect(f.form().values.password).toBe("short");
  });
});
