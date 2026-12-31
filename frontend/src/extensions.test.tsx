import { act, screen, waitFor, within } from "@testing-library/react";
import { startTransition } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { currentPath, openAdmin } from "../test/admin";
import { answer, signedIn, superuser } from "../test/server";
import type { User } from "./auth";
import type { ActionSpec } from "./actions";
import type { Extras } from "./extensions";
import type { FieldView, PageRow } from "./types";

// Runs before the admin's own code, like the scripts of a project.
const early = await vi.hoisted(async () => {
  const { readFileSync } = await import("node:fs");
  new Function(/bootstrap = `([^`]+)`/.exec(readFileSync("../internal/spa/added.go", "utf8"))![1])();
  const g = (window as any).gotailAdmin;
  const ready = vi.fn();
  g.ready(ready);
  return { functions: { ...g }, ready };
});

const gotail = (window as any).gotailAdmin;
const register = (name: string, ...args: unknown[]) => act(() => void gotail[name](...args));
const action = (screenName: string, spec: Partial<ActionSpec>) =>
  register(`register${screenName}Action`, { key: spec.label, run() {}, ...spec });

// The button of a row or a block also says what it acts on: "Share: About".
const named = (label: string) => ({ name: new RegExp(`^${label}(: .+)?$`) });
const button = (label: string) => screen.getByRole("button", named(label));
const says = async (text: string) => expect(await screen.findByText(text)).toBeInTheDocument();

const viewer: User = { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view"] };

const title = (): FieldView => ({ name: "title", label: "Title", kind: "text", value: "About" });

// servePage answers for page 7, which keeps what is saved.
function servePage(type: string, fields = [title()]) {
  answer("get", "/pages/7", () => ({ page: { id: 7, title: "About", type, live: false, numchild: 0 }, crumbs: [{ label: "Pages", url: "/pages" }, { label: "About" }], fields }));
  return answer("put", "/pages/7", ({ body }) => {
    fields = fields.map((f) => ({ ...f, value: body[f.name] }));
    return {};
  });
}

async function openPage(type: string, fields?: FieldView[]) {
  answer("get", "/pages", { rows: [], total: 0 });
  const sent = servePage(type, fields);
  const user = await openAdmin("/pages/7");
  await screen.findByRole("button", { name: "Save draft" });
  return { user, sent };
}

async function openPages(rows: Partial<PageRow>[] = [{}], as?: User) {
  const asked = answer("get", "/pages", { rows: rows.map((r, i) => ({ id: i + 7, title: "About", live: false, numchild: 0, ...r })), total: rows.length });
  const user = await openAdmin("/pages", as);
  await screen.findByRole("link", { name: rows[0].title ?? "About" });
  return { user, asked };
}

afterEach(() => void vi.restoreAllMocks());

describe("a script that runs before the admin", () => {
  it("is called back once somebody is signed in", async () => {
    await openPages();
    expect(early.ready).toHaveBeenCalledOnce();
    expect(early.ready.mock.calls[0][0].hasPerm("page:view")).toBe(true);
  });

  it("is told to wait when it uses the admin too early", () => {
    for (const name of ["api", "hasPerm", "navigate", "toast", "ui"])
      expect(early.functions[name]).toThrow(`gotailAdmin.${name} is available inside gotailAdmin.ready()`);
  });

  it("finds every function it could call before", () => {
    for (const [name, queued] of Object.entries(early.functions).filter(([, v]) => typeof v === "function")) {
      expect(gotail[name], name).toBeTruthy();
      expect(gotail[name], name).not.toBe(queued);
    }
  });
});

describe("ready and the signIn event", () => {
  it("wait until somebody has signed in", async () => {
    const heard: string[] = [];
    const user = await openAdmin("/login", null);
    await screen.findByLabelText("Email");
    register("ready", ({ hasPerm }: Extras) => {
      heard.push(`ready ${hasPerm("page:view")}`);
      gotail.on("signIn", (ctx: any) => heard.push(ctx.user.email));
    });
    expect(heard).toEqual([]);

    answer("get", "/dashboard", {});
    answer("post", "/login", () => (signedIn(), {}));
    await user.type(screen.getByLabelText("Email"), "admin@example.com");
    await user.type(screen.getByLabelText("Password"), "secret123");
    await user.click(button("Sign in"));
    await waitFor(() => expect(heard).toEqual(["ready true", "admin@example.com"]));
  });

  it("ready runs at once for somebody who is signed in", async () => {
    await openPages();
    const ready = vi.fn();
    register("ready", ready);
    expect(ready).toHaveBeenCalledOnce();
  });
});

it("the screen event names every screen that opens", async () => {
  const paths: string[] = [];
  register("on", "screen", ({ path }: { path: string }) => paths.push(path));
  answer("get", "/media", { images: [], total: 0 });
  const { user } = await openPages();
  await user.click(screen.getByRole("link", { name: "Images" }));
  await says("No images yet");
  expect(paths).toEqual(["/pages", "/media"]);
});

describe("an action for pages", () => {
  it("is what a viewer selects pages for, who can do nothing else with them", async () => {
    const { user } = await openPages([{ title: "Long" }], viewer);
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    action("Page", { label: "Count words", place: "toolbar", when: ({ pages }) => pages![0]?.label === "Long" });
    await user.click(screen.getByRole("checkbox", { name: "Select Long" }));
    expect(button("Count words")).toBeEnabled();
  });

  it("is offered above the selected pages, or says why it does not fit them", async () => {
    action("Page", {
      label: "SEO check",
      place: "toolbar",
      types: ["fx.Article", "fx.HomePage"],
      run: ({ pages, place, toast, refresh }) => {
        toast("ok", `Checked ${pages!.map((p) => p.label).join(" and ")} from the ${place}`);
        refresh();
      },
    });
    action("Page", { label: "Article only", place: "toolbar", types: ["fx.Article"] });
    action("Page", { label: "Live only", place: "toolbar", applies: (page) => !!page.live });
    const { user, asked } = await openPages([{ type: "fx.Article", live: true }, { title: "Home", type: "fx.HomePage" }]);
    expect(screen.queryByRole("button", { name: "SEO check" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("checkbox", { name: "Select About" }));
    for (const name of ["SEO check", "Article only", "Live only"]) expect(button(name)).toBeEnabled();

    await user.click(screen.getByRole("checkbox", { name: "Select Home" }));
    expect(within(screen.getByTitle("Only Article.")).getByRole("button", { name: "Article only" })).toBeDisabled();
    expect(within(screen.getByTitle("Live only is unavailable here.")).getByRole("button", { name: "Live only" })).toBeDisabled();

    await user.click(button("SEO check"));
    await says("Checked About and Home from the toolbar");
    await waitFor(() => expect(asked).toHaveLength(2));
  });

  it("is left out of the rows it does not fit", async () => {
    action("Page", { label: "Share", place: "row", types: ["fx.Post"], applies: (page) => !!page.live });
    await openPages([
      { title: "Live post", type: "fx.Post", live: true },
      { title: "Draft post", type: "fx.Post" },
      { title: "Live note", type: "fx.Note", live: true },
    ]);
    expect(button("Share").closest("tr")).toHaveTextContent("Live post");
  });

  it("may refuse the list and run in the editor", async () => {
    action("Page", {
      label: "Where am I",
      place: ["row", "form"],
      types: ["fx.Place"],
      why: ({ place }) => (place === "row" ? "Not from the list." : ""),
      run: ({ place, pages, toast }) => toast("ok", `Ran for page ${pages![0].id} from the ${place}`),
    });
    servePage("fx.Place");
    const { user } = await openPages([{ type: "fx.Place" }]);
    expect(within(screen.getByTitle("Where am I — Not from the list.")).getByRole("button")).toBeDisabled();

    await user.click(screen.getByRole("link", { name: "About" }));
    await screen.findByRole("button", { name: "Save draft" });
    await user.click(button("Where am I"));
    await says("Ran for page 7 from the form");
  });

  it("is hidden from somebody without its permission", async () => {
    action("Page", { label: "Boost", place: "row", types: ["fx.Perm"], perm: "page:publish" });
    action("Page", { label: "Peek", place: "row", types: ["fx.Perm"], perm: "page:view" });
    await openPages([{ type: "fx.Perm" }], viewer);
    expect(button("Peek")).toBeEnabled();
    expect(screen.queryByRole("button", named("Boost"))).not.toBeInTheDocument();
  });

  it("saves the draft with what was typed last", async () => {
    const saved = vi.fn();
    register("on", "save", saved);
    action("Page", { label: "Save it", place: "form", types: ["fx.Saved"], run: ({ save }) => save!() });
    const { user, sent } = await openPage("fx.Saved");
    await user.type(screen.getByLabelText("Title"), " edited");
    await says("Unsaved edits");

    await user.click(button("Save it"));
    await says("Draft saved");
    expect(sent.map((r) => r.body)).toEqual([{ title: "About edited" }]);
    expect(saved).toHaveBeenCalledExactlyOnceWith({ id: "7", type: "fx.Saved", data: { title: "About edited" } });
    expect(screen.getByText("Unsaved edits")).not.toBeVisible();
  });

  it("shows its error when it fails", async () => {
    action("Page", { label: "Fail", place: "form", types: ["fx.Fail"], run: () => Promise.reject(new Error("The robot is asleep")) });
    const { user } = await openPage("fx.Fail");
    await user.click(button("Fail"));
    await says("The robot is asleep");
    expect(button("Fail")).toBeEnabled();
  });

  it("stays a button next to one other, and a third one opens a menu", async () => {
    for (const label of ["First", "Second"]) action("Page", { label, place: "form", types: ["fx.Bar"] });
    const { user } = await openPage("fx.Bar");
    expect(button("First")).toBeEnabled();
    expect(button("Second")).toBeEnabled();
    expect(screen.queryByRole("button", { name: "More actions" })).not.toBeInTheDocument();

    action("Page", { label: "Third", place: "form", types: ["fx.Bar"], run: ({ toast }) => toast("ok", "Third ran") });
    expect(button("First")).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Second" })).not.toBeInTheDocument();
    await user.click(button("More actions"));
    expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual(["Second", "Third"]);
    await user.click(screen.getByRole("menuitem", { name: "Third" }));
    await says("Third ran");
  });
});

it("more than three actions of a row share a menu that says what each one does", async () => {
  const image = { id: 3, title: "Harbour", mime: "image/png", width: 8, height: 8, size: 1024, file_url: "/m/3", thumb_url: "/m/3t" };
  answer("get", "/media", { images: [image], total: 1 });
  action("Media", { label: "Check image", description: "Look for a missing alt text.", place: "row", run: ({ media, toast }) => toast("ok", `Checked ${media![0].label}`) });
  action("Media", { label: "Suggest a title", description: "Never shown.", place: "row", why: ({ media }) => media![0].label && "This image has a title." });
  action("Media", { label: "Show metadata", place: "row", types: ["image/png"] });
  action("Media", { label: "Never offered", place: "row", when: () => false });
  const user = await openAdmin("/media");

  expect(await screen.findByTitle("Check image — Look for a missing alt text.")).toBeInTheDocument();
  expect(button("Show metadata")).toBeEnabled();
  expect(screen.queryByRole("button", named("Never offered"))).not.toBeInTheDocument();

  action("Media", { label: "Rename", place: "row", run: ({ media, toast }) => toast("ok", `Renamed ${media![0].label}`) });
  expect(screen.queryByRole("button", named("Check image"))).not.toBeInTheDocument();
  await user.click(button("More actions"));
  expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
    "Check imageLook for a missing alt text.",
    "Suggest a titleThis image has a title.",
    "Show metadata",
    "Rename",
  ]);
  expect(screen.getByRole("menuitem", { name: /Suggest a title/ })).toHaveAttribute("aria-disabled", "true");
  await user.click(screen.getByRole("menuitem", { name: /Check image/ }));
  await says("Checked Harbour");
  await waitFor(() => expect(screen.queryByRole("menu")).not.toBeInTheDocument());

  // In a narrow card GoTail's own ones come below them.
  await user.click(button("Actions"));
  expect(screen.getAllByRole("menuitem").slice(3).map((item) => item.textContent)).toEqual(["Rename", "Edit", "Open in a new tab", "Delete"]);
  await user.click(screen.getByRole("menuitem", { name: "Rename" }));
  await says("Renamed Harbour");
});

it("a document's row offers its actions too", async () => {
  answer("get", "/documents", { documents: [{ id: 4, title: "Report", mime: "application/pdf", file_url: "/m/4", size: 1024 }], total: 1 });
  action("Document", { label: "Word count", place: "row", run: ({ documents, toast }) => toast("ok", `Counted ${documents![0].label}`) });
  const user = await openAdmin("/documents");
  await user.click(await screen.findByRole("button", { name: "Word count: Report" }));
  await says("Counted Report");
});

describe("an action in a form", () => {
  const openSite = () => {
    answer("get", "/sites/new", { fields: [{ name: "hostname", label: "Hostname", kind: "text" }] });
    return openAdmin("/settings/sites/new");
  };

  it("asks first, and runs only when the answer is yes", async () => {
    const run = vi.fn();
    action("Site", { label: "Audit site", place: "form", confirm: ({ sites }) => `Audit ${sites![0].label}?`, confirmLabel: "Run the audit", run });
    const user = await openSite();
    await user.type(await screen.findByLabelText("Hostname"), "example.com");
    for (const [answered, times] of [["Cancel", 0], ["Run the audit", 1]] as const) {
      await user.click(button("Audit site"));
      const dialog = await screen.findByRole("alertdialog", { name: "Audit site" });
      expect(dialog).toHaveTextContent("Audit example.com?");
      await user.click(within(dialog).getByRole("button", { name: answered }));
      await waitFor(() => expect(dialog).not.toBeInTheDocument());
      expect(run).toHaveBeenCalledTimes(times);
    }
  });

  it("is off until a field is filled in, and reads what was typed", async () => {
    action("Site", {
      label: "Ping host",
      description: "Ask the host whether it answers.",
      place: "form",
      why: ({ data }) => (data!.hostname ? "" : "Set a hostname first."),
      run: ({ data, toast }) => toast("ok", `Pinged ${data!.hostname}`),
    });
    const user = await openSite();
    const hostname = await screen.findByLabelText("Hostname");
    expect(within(screen.getByTitle("Set a hostname first.")).getByRole("button", { name: "Ping host" })).toBeDisabled();

    await user.type(hostname, "example.com");
    expect(within(await screen.findByTitle("Ask the host whether it answers.")).getByRole("button", { name: "Ping host" })).toBeEnabled();
    await user.click(button("Ping host"));
    await says("Pinged example.com");
  });

  it("may give another reason whenever it is asked", async () => {
    let asked = 0;
    action("Page", { label: "Wait", place: "form", types: ["fx.Waiting"], why: () => `Asked ${++asked} times.` });
    const { user } = await openPage("fx.Waiting");
    const before = asked;
    await user.type(screen.getByLabelText("Title"), "!");
    await waitFor(() => expect(Number(/\d+/.exec(screen.getByTitle(/^Asked/).title))).toBeGreaterThan(before));
  });
});

describe("a script's own editor", () => {
  const view = { type: "fx.colour", label: "Colour", kind: "text" };
  const stream = (value: string) => JSON.stringify({ items: [{ type: "fx.colour", value }] });

  it.each([
    ["field", "registerFieldEditor", { name: "shade", label: "Shade", kind: "fx.colour", value: "red" }, "blue"],
    ["block", "registerBlockEditor", { name: "shade", label: "Shade", kind: "stream", value: stream("red"), allowed_blocks: [view] }, stream("blue")],
  ])("replaces the admin's one for a %s, and what it sets is saved", async (_, name, field, stored) => {
    const { user, sent } = await openPage("fx.Edited", [field]);
    expect(screen.getByDisplayValue("red")).toBeInTheDocument();

    const render = vi.fn((el: HTMLElement, { value, onChange }: { value: string; onChange: (v: string) => void }) => {
      const input = el.appendChild(document.createElement("button"));
      input.type = "button";
      input.textContent = `${value} to blue`;
      input.onclick = () => onChange("blue");
    });
    register(name, "fx.colour", { render });
    expect(screen.queryByDisplayValue("red")).not.toBeInTheDocument();
    await user.click(button("red to blue"));
    await user.click(button("Save draft"));
    await says("Draft saved");
    expect(sent[0].body).toEqual({ shade: stored });
    expect(render).toHaveBeenCalledOnce();
  });

  it("may send a number for a number field", async () => {
    const sends: ((v: unknown) => void)[] = [];
    register("registerFieldEditor", "fx.number", { render: (_: HTMLElement, { onChange }: any) => void sends.push(onChange) });
    const { user, sent } = await openPage("fx.Counted", [{ name: "stars", label: "Stars", kind: "fx.number", value: "3" }]);
    for (const [value, text] of [[4, "4"], [NaN, ""]] as const) {
      act(() => sends[0](value));
      await user.click(button("Save draft"));
      await waitFor(() => expect(sent.at(-1)?.body).toEqual({ stars: text }));
    }
  });

  it.each([
    ["field", "registerFieldEditor", { name: "tone", label: "Tone", kind: "fx.tone", value: "" }],
    ["block", "registerBlockEditor", { name: "tone", label: "Tone", kind: "stream", value: '{"items":[{"type":"fx.tone","value":""}]}', allowed_blocks: [{ ...view, type: "fx.tone" }] }],
  ])("of a %s is not drawn again for what it sends in a transition", async (_, name, field) => {
    const render = vi.fn((el: HTMLElement, { onChange }: { onChange: (v: string) => void }) => {
      const input = el.appendChild(document.createElement("input"));
      input.oninput = () => startTransition(() => onChange(input.value));
      input.className = "tone";
    });
    register(name, "fx.tone", { render });
    const { user } = await openPage("fx.Toned", [field]);
    await user.type(document.querySelector(".tone")!, "warm");
    expect(document.querySelector(".tone")).toHaveValue("warm");
    expect(render).toHaveBeenCalledOnce();
  });
});

it("the save event also tells of edits that are saved before publishing", async () => {
  const saved = vi.fn();
  register("on", "save", saved);
  answer("post", "/pages/7/publish", {});
  const { user } = await openPage("fx.Published");
  await user.type(screen.getByLabelText("Title"), "!");
  await user.click(button("Publishing actions"));
  await user.click(await screen.findByRole("menuitem", { name: /^Publish(?! later)/ }));
  await says("Page published");
  expect(saved).toHaveBeenCalledExactlyOnceWith({ id: "7", type: "fx.Published", data: { title: "About!" } });
});

it("two editors of one block may send in the same moment", async () => {
  const sends: ((v: string) => void)[] = [];
  register("registerBlockEditor", "fx.half", { render: (_: HTMLElement, { onChange }: any) => void sends.push(onChange) });
  const half = { type: "fx.half", label: "Half", kind: "text" };
  const pair = { type: "fx.pair", label: "Pair", kind: "struct", fields: [{ name: "left", label: "Left", block: half }, { name: "right", label: "Right", block: half }] };
  const value = '{"items":[{"type":"fx.pair","value":{"left":"","right":""}}]}';
  const { user, sent } = await openPage("fx.Paired", [{ name: "parts", label: "Parts", kind: "stream", value, allowed_blocks: [pair] }]);
  act(() => sends.forEach((send, i) => send(`new ${i}`)));
  await user.click(button("Save draft"));
  await says("Draft saved");
  expect(JSON.parse(sent[0].body.parts).items[0].value).toEqual({ left: "new 0", right: "new 1" });
});

it("a slot in the page header is told the page, and is not redrawn while somebody types", async () => {
  const slot = vi.fn((el: HTMLElement, { pageId, type }: any) => void (el.textContent = `Header of ${type} ${pageId}`));
  register("registerSlot", "page.header", slot);
  const { user } = await openPage("fx.Slot");
  await says("Header of fx.Slot 7");
  slot.mockClear();
  await user.type(screen.getByLabelText("Title"), "!");
  await says("Unsaved edits");
  expect(slot).not.toHaveBeenCalled();
});

it("the dashboard shows a script's section and cards, also next to a card that fails", async () => {
  const error = vi.spyOn(console, "error").mockImplementation(() => {});
  const failure = new Error("no numbers today");
  register("registerSlot", "dashboard.afterStats", (el: HTMLElement) => void (el.textContent = "A section"));
  register("registerDashboardCard", {
    title: "Broken",
    render: () => {
      throw failure;
    },
  });
  register("registerDashboardCard", { title: "Sales", render: (el: HTMLElement) => void (el.textContent = "42 sold") });
  answer("get", "/dashboard", { live_pages: 2 });
  await openAdmin("/");
  await says("Published pages");
  for (const text of ["A section", "Broken", "Sales", "42 sold"]) expect(screen.getByText(text)).toBeInTheDocument();
  expect(error).toHaveBeenCalledWith('gotailAdmin: card "Broken" failed', failure);
});

describe("a sidebar entry", () => {
  it("opens the script's page, and cleans up when it is left", async () => {
    const cleaned = vi.fn();
    register("registerNavItem", {
      label: "Reports",
      to: "/reports",
      render: (el: HTMLElement) => {
        el.textContent = "Nothing to report";
        return cleaned;
      },
    });
    const { user } = await openPages();
    await user.click(screen.getByRole("link", { name: "Reports" }));
    expect(await screen.findByRole("heading", { name: "Reports", level: 1 })).toBeInTheDocument(); // as on every screen
    await says("Nothing to report");
    expect(currentPath()).toBe("/reports");
    expect(screen.getByRole("link", { name: "Reports" })).toHaveAttribute("aria-current", "page");
    expect(cleaned).not.toHaveBeenCalled();

    await user.click(screen.getByRole("link", { name: "Pages" }));
    await screen.findByRole("table", { name: "Pages" });
    expect(cleaned).toHaveBeenCalledOnce();
    expect(screen.queryByText("Nothing to report")).not.toBeInTheDocument();
  });

  it("and its page are hidden from somebody without its permission", async () => {
    const render = vi.fn();
    register("registerNavItem", { label: "Payroll", to: "/payroll", perm: "user:manage", render });
    await openAdmin("/payroll", viewer);
    await says("Not found");
    expect(screen.queryByRole("link", { name: "Payroll" })).not.toBeInTheDocument();
    expect(render).not.toHaveBeenCalled();
  });
});

it.each([
  ["registerNavItem", { label: "No address" }],
  ["registerDashboardCard", { title: "No render" }],
  ["registerSlot", "page.header"],
  ["registerFieldEditor", "text", {}],
  ["registerBlockEditor", "char"],
  ["registerPageAction", { key: "a", label: "No place", run() {} }],
  ["registerMediaAction", { key: "a", label: "No run", place: "row" }],
  ["registerBlockAction", { label: "No key", run() {} }],
  ["registerRichTextAction", { key: "a", run() {} }],
  ["registerRichTextEditor", {}],
  ["on", "screen"],
  ["ready"],
])("%s refuses a call that lacks something, and says so", (name, ...args) => {
  const error = vi.spyOn(console, "error").mockImplementation(() => {});
  register(name, ...args);
  expect(error).toHaveBeenCalledExactlyOnceWith(`gotailAdmin.${name}: something is missing in`, ...args);
});
