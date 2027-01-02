import type { Page } from "@playwright/test";
import { editor, expect, holdAnswers, holdSaves, parts, PNG, saveDraft, saveKey, stored, test, waitForScreens, type CMS } from "./site";

const title = (page: Page) => page.getByRole("textbox", { name: /^Title/ });
const number = (page: Page, name: string) => page.getByRole("textbox", { name });
const unsaved = (page: Page) => page.getByText("Unsaved edits", { exact: true });
const save = (page: Page) => page.getByRole("button", { name: "Save", exact: true });
const blocks = async (cms: CMS, path: string) => JSON.parse(await cms.field(path, "parts")).items;

test("text typed while a save is running is kept", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const { held, release } = await holdSaves(page);
  const headline = page.getByLabel("Headline");
  await headline.fill("New");
  await saveKey(page);
  await held;
  await headline.fill("Newer");
  release();
  await expect(page.getByText("Draft saved")).toBeVisible();
  await expect(headline).toHaveValue("Newer");
  await expect(unsaved(page)).toBeVisible();
  expect(await cms.field(path, "headline")).toBe("New");
});

for (const [kind, make, label] of [
  ["page", (cms: CMS) => cms.page(), "Headline"],
  ["entry", (cms: CMS) => cms.snippet("authors", { Name: "Old" }), "Name"],
] as const) {
  test(`Ctrl+S while a save is running saves what was typed since, for a ${kind}`, async ({ page, cms }) => {
    const path = await make(cms);
    await page.goto(`.${path}`);
    const { held, release } = await holdSaves(page);
    const field = page.getByLabel(label);
    await field.fill("New");
    await saveKey(page);
    await held;
    await field.fill("Newer");
    await saveKey(page);
    release();
    await expect(unsaved(page)).toBeHidden();
    await page.reload();
    await expect(field).toHaveValue("Newer");
  });
}

test("whoever leaves while a save is running gets there when it is done", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const { held, release } = await holdSaves(page);
  await title(page).fill("Saved in time");
  await saveKey(page);
  await held;
  await page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link", { name: "Pages" }).click();
  await expect(page.getByRole("alertdialog", { name: "Unsaved changes" })).toBeVisible();
  const errors = await page.evaluateHandle(() => {
    const seen = new Set<string>();
    new MutationObserver(() => void document.querySelectorAll("main p").forEach((p) => /went wrong/.test(p.textContent) && seen.add(p.textContent))).observe(document.body, { childList: true, subtree: true });
    return seen;
  });
  release();
  await expect(page).toHaveURL(/\/pages$/);
  await expect(page.getByRole("link", { name: "Saved in time", exact: true })).toBeVisible();
  expect(await errors.evaluate((seen) => [...seen])).toEqual([]);
});

for (const discards of [false, true]) {
  test(`a page that is about to be published ${discards ? "stays offline when its edits are discarded" : "goes online also when its editor is leaving already"}`, async ({ page, cms }) => {
    const path = await cms.page();
    await page.goto(`.${path}`);
    const { held, release } = await holdSaves(page);
    await title(page).fill("In a hurry");
    await page.getByRole("button", { name: "Publishing actions" }).click();
    await page.getByRole("menuitem", { name: /^Publish(?! later)/ }).click();
    await held;
    await page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link", { name: "Pages" }).click();
    await expect(page.getByRole("alertdialog", { name: "Unsaved changes" })).toBeVisible();
    if (discards) await page.getByRole("button", { name: "Discard changes" }).click();
    release();
    await expect(page).toHaveURL(/\/pages$/);
    if (discards) await page.waitForTimeout(500);
    else await expect(page.getByText("Page published")).toBeVisible();
    expect((await cms.send("GET", path)).page.live).toBe(!discards);
  });
}

test("Ctrl+S twice creates one entry", async ({ page }) => {
  await waitForScreens(page);
  await page.goto("./snippets/authors/new");
  await page.getByLabel("Name").fill("Once");
  let created = 0;
  page.on("request", (request) => void (request.method() === "POST" && created++));
  const go = await holdAnswers(page, /api\/snippets\/authors\/\d+$/);
  await saveKey(page);
  await expect(page).toHaveURL(/authors\/\d+$/);
  await saveKey(page); // the form of the new entry is still on its way
  go();
  await expect(page.getByRole("heading", { name: "Once" })).toBeVisible();
  expect(created).toBe(1);
});

test("a saved form never shows the old text again", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const headline = page.getByLabel("Headline");
  await headline.fill("New");
  await title(page).fill("Renamed");
  await page.route(`**/admin/api${path}`, async (route) => {
    if (route.request().method() === "GET") await expect(page.getByText("Draft saved")).toBeVisible();
    await route.fallback();
  });
  const seen = await page.evaluateHandle(() => {
    const values = new Set<string | undefined>();
    const look = () => {
      values.add(document.querySelector<HTMLInputElement>("[name=headline]")?.value);
      requestAnimationFrame(look);
    };
    look();
    return values;
  });
  await saveKey(page);
  await expect(page.getByRole("heading", { name: "Renamed" })).toBeVisible();
  await expect(headline).toHaveValue("New");
  expect(await seen.evaluate((values) => [...values])).toEqual(["New"]);
});

test("the screens for redirects and sites have the new name of a site and of its front page at once", async ({ page, cms }) => {
  const front = await cms.page({ title: "Quay" });
  await cms.send("POST", `${front}/publish`);
  await cms.send("PUT", "/sites/1", { root_page: front.split("/").pop() });
  await cms.send("POST", "/redirects", { site: "1", old_path: "/gone", url: "https://example.com" });
  const settings = async (...names: string[]) => {
    await page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Settings" }).click();
    for (const name of names) await page.locator("main").getByRole("link", { name: new RegExp(`^${name}`) }).click();
  };
  await page.goto("./");
  await settings("Redirects", "/gone");
  await expect(page.getByText("Answers for").locator("..")).toContainText("localhost");
  await settings("Sites", "localhost");
  await page.getByLabel("Hostname").fill("harbour.example");
  await save(page).click();
  await expect(page.getByText("Site saved")).toBeVisible();
  await settings("Redirects", "/gone");
  await expect(page.getByText("Answers for").locator("..")).toContainText("harbour.example");

  await settings("Sites");
  await expect(page.getByRole("row").nth(1)).toContainText("Quay");
  await page.getByRole("link", { name: "Pages", exact: true }).click();
  await page.getByRole("link", { name: "Quay", exact: true }).click();
  await title(page).fill("The harbour");
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: "Publish changes" }).click();
  await expect(page.getByText("Changes published")).toBeVisible();
  await settings("Sites");
  await expect(page.getByRole("row").nth(1)).toContainText("The harbour");
});

test("a setting can be saved twice", async ({ page, cms }) => {
  await page.goto("./settings/options");
  const motto = page.getByLabel("Motto");
  for (const text of ["Second", "Third"]) {
    await motto.fill(text);
    await stored(page, () => saveKey(page));
    await expect(unsaved(page)).toBeHidden();
    await expect(save(page)).toBeEnabled();
    await expect(motto).toHaveValue(text);
    expect(await cms.field("/settings/options", "Motto")).toBe(text);
  }
  await expect(page).toHaveTitle(/^Options · /);
});

test("two people at one setting do not undo what the other one has saved", async ({ page, cms }) => {
  await page.goto("./settings/options");
  await page.getByLabel("Motto").fill("Mine");
  await cms.send("PUT", "/settings/options", { Motto: "First", Notes: "Theirs" });
  await save(page).click();
  await expect(page.getByText("Settings saved")).toBeVisible();
  expect(await cms.field("/settings/options", "Motto")).toBe("Mine");
  expect(await cms.field("/settings/options", "Notes")).toBe("Theirs");
});

test("two windows with one group, site or redirect do not undo what the other one has saved", async ({ page, context, cms }) => {
  const redirect = `/redirects/${(await cms.send("POST", "/redirects", { site: "1", old_path: "/gone", url: "https://example.com" })).id}`;
  const other = await context.newPage();
  const both = async (path: string, theirs: (at: Page) => Promise<void>, mine: (at: Page) => Promise<void>) => {
    await page.goto(`./settings${path}`);
    await other.goto(`./settings${path}`);
    for (const [at, change] of [[other, theirs], [page, mine]] as const) {
      await change(at);
      await stored(at, () => save(at).click());
      await expect(unsaved(at)).toBeHidden();
    }
  };
  const mayDelete = (at: Page) => at.getByRole("checkbox", { name: "Delete pages." });
  await both("/groups/editor", (at) => mayDelete(at).uncheck({ force: true }), (at) => at.getByRole("textbox", { name: "Description" }).fill("Mine"));
  await expect(mayDelete(page)).not.toBeChecked();
  expect((await cms.send("GET", "/roles/editor")).permissions.selected).not.toContain("page:delete");
  expect(await cms.field("/roles/editor", "description")).toBe("Mine");

  await both("/sites/1", (at) => at.getByLabel("Hostname").fill("theirs.example"), (at) => at.getByLabel("Site name").fill("Mine"));
  await expect(page.getByLabel("Hostname")).toHaveValue("theirs.example");
  expect(await cms.field("/sites/1", "site_name")).toBe("Mine");

  await both(redirect, (at) => at.getByLabel("…or to an address").fill("https://example.com/theirs"), (at) => at.getByText("Temporary redirect").click());
  await expect(page.getByLabel("…or to an address")).toHaveValue("https://example.com/theirs");
  expect((await cms.send("GET", redirect)).redirect.temporary).toBe(true);
});

test("every kind of record can be changed", async ({ page, cms, request }) => {
  const upload = async (kind: string, file: { name: string; mimeType: string; buffer: Buffer }) => (await request.post(`api/${kind}/upload`, { multipart: { file } })).json();
  const { image } = await upload("media", { name: "dot.png", mimeType: "image/png", buffer: PNG });
  const { document } = await upload("documents", { name: "dot.txt", mimeType: "text/plain", buffer: Buffer.from("dot") });
  const { id: account } = await cms.send("POST", "/users", { email: "changed@example.com", password: "secret123" });
  const { id: redirect } = await cms.send("POST", "/redirects", { site: "1", old_path: "/gone", url: "https://example.com" });
  for (const [path, label, text] of [
    ["/settings/options", "Motto", "Changed"],
    ["/settings/sites/1", "Site name", "Changed"],
    ["/settings/groups/viewer", "Name", "Changed"],
    [`/settings/redirects/${redirect}`, "…or to an address", "https://example.com/changed"],
    [`/users/${account}`, "First name", "Changed"],
    [`/media/${image.id}`, "Title", "Changed"],
    [`/documents/${document.id}`, "Title", "Changed"],
    [await cms.snippet("movies", { Name: "Solaris" }), "Name", "Changed"],
  ]) {
    await page.goto(`.${path}`);
    const field = page.getByRole("textbox", { name: new RegExp(`^${label}( \\(required\\))?$`) });
    await field.fill(text);
    await stored(page, () => save(page).click());
    await expect(unsaved(page), path).toBeHidden();
    await page.reload();
    await expect(field, path).toHaveValue(text);
  }
});

test("a value that the server corrects is shown", async ({ page, cms }) => {
  const { id } = await cms.send("POST", "/users", { email: "trim@example.com", password: "secret123", first_name: "Ann" });
  await page.goto(`./users/${id}`);
  const name = page.getByLabel("First name");
  await name.fill("Ann  ");
  await save(page).click();
  await expect(page.getByText("Account saved")).toBeVisible();
  await expect(name).toHaveValue("Ann");
});

test("text typed while an entry is saved stays an unsaved edit", async ({ page, cms }) => {
  const path = await cms.snippet("movies", { Name: "Mirror" });
  await page.goto(`.${path}`);
  const { held, release } = await holdSaves(page);
  await page.getByLabel("Name").fill("Mirror 2");
  await saveKey(page);
  await held;
  await page.keyboard.type("x");
  release();
  await expect(page.getByText("Entry saved")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Mirror 2", exact: true })).toBeVisible();
  await expect(page.getByLabel("Name")).toHaveValue("Mirror 2x");
  await expect(unsaved(page)).toBeVisible();
  expect(await cms.field(path, "Name")).toBe("Mirror 2");
});

test("a new record opens once it is made", async ({ page }) => {
  await page.goto("./snippets/movies");
  await page.getByRole("link", { name: "New entry" }).first().click();
  await page.getByLabel("Name").fill("Nostalghia");
  await page.getByRole("button", { name: "Create entry" }).click();
  await expect(page).toHaveURL(/\/movies\/\d+$/);
  await expect(page.getByRole("heading", { name: "Nostalghia" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("listitem")).toHaveText(["Movies", "Nostalghia"]);
  await page.getByRole("link", { name: "New entry" }).click();
  await expect(page.getByLabel("Name")).toHaveValue("");
  await page.goBack();
  await page.goBack();
  await expect(page).toHaveURL(/\/movies$/);
});

test("a new group gets its identifier from its name, and keeps its form open when that changes", async ({ page }) => {
  const identifier = page.getByRole("textbox", { name: /^Identifier/ });
  await page.goto("./settings/groups/new");
  await page.getByRole("textbox", { name: /^Name/ }).fill("Night writers");
  await expect(identifier).toHaveValue("night-writers");
  await page.getByRole("checkbox", { name: "Change the content of existing pages." }).check({ force: true });
  await expect(page.getByRole("checkbox", { name: "See the page tree and open pages." })).toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Sign in to the admin." })).toBeChecked();
  await page.getByRole("button", { name: "Create group" }).click();
  await expect(page).toHaveURL(/\/groups\/night-writers$/);
  await expect(save(page)).toBeVisible();
  await identifier.fill("authors");
  await save(page).click();
  await expect(page).toHaveURL(/\/groups\/authors$/);
  await expect(identifier).toHaveValue("authors");
  await expect(unsaved(page)).toBeHidden();
});

test("a text says how much room is left", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "Short" }) })}`);
  const block = page.getByRole("listitem").filter({ has: page.getByRole("textbox", { name: "Short text" }) });
  await expect(block.getByText(/left|too many/)).toBeHidden();
  await block.getByRole("textbox").fill("a".repeat(195));
  await expect(block.getByText("5 characters left")).toBeVisible();
  await block.getByRole("textbox").fill("a".repeat(201));
  await expect(block.getByText("1 character too many")).toBeVisible();
});

test("a record that is not there leads back to its list", async ({ page }) => {
  for (const [path, noun, back] of [
    ["settings/nothing", "setting", /\/settings$/],
    ["settings/sites/999", "site", /\/sites$/],
    ["settings/groups/nobody", "group", /\/groups$/],
    ["settings/redirects/999", "redirect", /\/redirects$/],
    ["snippets/movies/999", "entry", /\/movies$/],
    ["users/999", "account", /\/users$/],
  ] as const) {
    await page.goto(`./${path}`);
    await expect(page.getByRole("alert")).toContainText(`This ${noun} does not exist`);
    await page.getByRole("link", { name: "Back" }).click();
    await expect(page).toHaveURL(back);
  }
});

test("a record that did not arrive can be asked for again", async ({ page, cms }) => {
  const path = await cms.snippet("movies", { Name: "Late" });
  await page.route(`**/admin/api${path}`, (route) => route.abort()); // also if a slow screen asks twice
  await page.goto(`.${path}`);
  await expect(page.getByText("The entry could not be loaded")).toBeVisible();
  await page.unroute(`**/admin/api${path}`);
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByLabel("Name")).toHaveValue("Late");
});

test("an error goes away once a save works", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const error = page.getByRole("alert").filter({ hasText: "Title is required." });
  await title(page).fill(" ");
  await saveKey(page);
  await expect(error).toBeVisible();
  await title(page).fill("Better");
  await saveDraft(page);
  await expect(page.getByRole("heading", { name: "Better" })).toBeVisible();
  await expect(error).toBeHidden();
});

test("a dismissed error comes back when it happens again", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const error = page.getByRole("alert").filter({ hasText: "Title is required." });
  for (const text of [" ", "  "]) {
    await title(page).fill(text);
    await saveKey(page);
    await expect(error).toBeVisible();
    await page.getByRole("button", { name: "Dismiss" }).click();
    await expect(error).toBeHidden();
  }
});

test("a refused text has the keyboard, and says at the field what is wrong with it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ body: "" })}`);
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: /^Publish(?! later)/ }).click();
  await expect(page.getByRole("alert")).toContainText("Body is required.");
  await expect(editor(page)).toBeFocused();
  const field = page.getByRole("group", { name: "Body (required)" });
  await expect(field).toHaveAccessibleDescription("Body is required.");
  await expect(field.getByText("Body is required.")).toBeVisible();
  await editor(page).fill("Here it is");
  await expect(field).toHaveAccessibleDescription("");
  await saveDraft(page);
});

test("a refusal does not take the keyboard from somebody who has gone on writing", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await title(page).fill("");
  const headline = page.getByLabel("Headline");
  await headline.fill("The ferry leaves at ten.");
  const go = await holdAnswers(page, "**/api/pages/*");
  await saveKey(page);
  await page.keyboard.type(" It comes", { delay: 30 });
  go();
  await expect(page.getByRole("alert")).toContainText("Title is required.");
  await page.keyboard.type(" back at noon.");
  await expect(headline).toHaveValue("The ferry leaves at ten. It comes back at noon.");
  await expect(title(page)).toHaveValue("");
  await saveKey(page); // and waits
  await expect(title(page)).toBeFocused();
});

// refusals answers a save with an error about the blocks, and red has the numbers of the cards that are marked for it.
function refusals(page: Page) {
  const cards = page.locator("[data-block-card]");
  return {
    cards,
    red: () =>
      page.locator("[data-block-card], .rich-text-frame").evaluateAll((all) => {
        const cards = all.filter((el) => el.matches("[data-block-card]"));
        return all.filter((el) => getComputedStyle(el).outlineStyle === "solid" && !el.closest("[inert]")).map((el) => (cards.includes(el) ? cards.indexOf(el) : "a text"));
      }),
    refuse: async (error: string) => {
      await page.route("**/api/pages/*", (route) => (route.request().method() === "PUT" ? route.fulfill({ status: 400, json: { error, fields: ["parts"] } }) : route.continue()));
      await saveKey(page);
      await expect(page.getByRole("alert")).toContainText(error);
    },
  };
}
const char = (value: string) => ({ type: "char", value });

test("of a refused list of blocks the one that is wrong is red and has the keyboard, also inside another", async ({ page, cms }) => {
  const text = { type: "rich_text", value: "<p>Fine</p>" };
  const box = { type: "struct.box", value: { title: "Box", parts: { items: [char("a"), char("b")] } } };
  await page.goto(`.${await cms.page({ parts: parts(text, char("Wrong"), text, box) })}`);
  const { cards, red, refuse } = refusals(page); // 4 and 5 are in the box
  await expect(cards).toHaveCount(6);
  const notes = page.getByRole("textbox", { name: "Notes" });
  await notes.fill("Refused");

  await refuse("Parts is not valid: block 2 (Short text): the text is too long.");
  await expect(cards.nth(1).getByRole("textbox")).toBeFocused();
  await expect.poll(red).toEqual([1]);

  await refuse("Parts is not valid: block 4 (Box): Parts: block 2 (Short text): the text is too long.");
  await expect(cards.nth(5).getByRole("textbox")).toBeFocused();
  await expect.poll(red).toEqual([5]);
  await cards.nth(3).getByTitle("Collapse block").first().click();
  await expect.poll(red).toEqual([3]); // what is wrong is hidden in it
  await notes.fill("Refused once more");
  await expect.poll(red).toEqual([3]);
  await cards.nth(1).getByRole("textbox").fill("Another word");
  await expect.poll(red).toEqual([]);
});

test("only the list that a refusal names is red, and a block that shows no others inside is red itself", async ({ page, cms }) => {
  const columns = { type: "struct.columns", value: { left: { items: [char("a"), char("Wrong")] }, right: { items: [char("b"), char("Fine")] } } };
  await page.goto(`.${await cms.page({ parts: parts(columns, { type: "struct.byline", value: {} }, ...Array(12).fill(char("d"))) })}`);
  const { cards, red, refuse } = refusals(page); // 1 and 2 are on the left, 3 and 4 on the right
  await expect(cards).toHaveCount(18);
  await page.getByRole("textbox", { name: "Notes" }).fill("Refused");

  await refuse("Parts is not valid: block 1 (Columns): Left: block 2 (Short text): the text is too long.");
  await expect(cards.nth(2).getByRole("textbox")).toBeFocused();
  await expect.poll(red).toEqual([2]);
  await refuse("Parts is not valid: block 2 (Byline): block 1 (Short text): a script draws what is in it.");
  await expect(cards.nth(5).getByRole("button", { name: "Choose", exact: true })).toBeFocused(); // and not what folds the block
  await expect.poll(red).toEqual([5]);

  await cards.first().getByTitle("Collapse block").first().click();
  await cards.last().getByRole("textbox").click();
  await expect(cards.first()).not.toBeInViewport();
  await refuse("Parts is not valid: block 1 (Columns): Right: block 1 (Short text): the text is too long.");
  await expect(cards.first().getByTitle("Expand block")).toBeFocused();
  await expect(cards.first()).toBeInViewport();
  await expect.poll(red).toEqual([0]);
});

test("a quote that is not finished can wait in a draft, and publishing asks for it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "Fine" }, { type: "block_quote", value: { content: "Come", citation: "Ines" } }) })}`);
  const quote = page.locator("[data-block-card]").nth(1);
  const words = quote.getByLabel("Content");
  await words.fill("");
  await saveDraft(page);
  await page.reload();
  await expect(quote.getByLabel("Citation")).toHaveValue("Ines");
  await expect(words).toHaveValue("");
  const publish = async () => {
    await page.getByRole("button", { name: "Publishing actions" }).click();
    await page.getByRole("menuitem", { name: /^Publish(?! later)/ }).click();
  };
  await publish();
  await expect(page.getByRole("alert")).toContainText("Parts is not valid: block 2 (Quote): the quote is empty.");
  await expect(words).toBeFocused();
  await expect(quote).toHaveCSS("outline-style", "solid");
  await words.fill("Come early");
  await publish();
  await expect(page.getByText("Page published")).toBeVisible();
});

test("a block that is not finished is marked in the form after asking for a later time or a review", async ({ page, cms, browser, site, baseURL }) => {
  const path = await cms.page({ parts: parts(char("Fine"), { type: "block_quote", value: { content: "", citation: "Ines" } }) });
  const words = (page: Page) => page.locator("[data-block-card]").nth(1).getByLabel("Content");
  const isMarked = async (page: Page) => {
    await expect(page.getByRole("alert")).toContainText("Parts is not valid: block 2 (Quote): the quote is empty.");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(words(page)).toBeFocused();
    expect(await refusals(page).red()).toEqual([1]);
  };
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: "Publish later" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Publish later" }).click();
  await isMarked(page);

  await cms.send("POST", "/users", { email: "ines@example.com", password: "secret123", first_name: "Ines", role: "editor", is_active: "1" });
  const editor = await (await browser.newContext({ storageState: await site.signIn("ines@example.com"), baseURL })).newPage();
  const note = editor.getByLabel("Note for the reviewer (optional)");
  const submit = async () => {
    await editor.getByRole("button", { name: "Submit for review" }).click();
    await note.waitFor();
  };
  await editor.goto(`.${path}`);
  await submit();
  await note.fill("Please look");
  await editor.getByRole("button", { name: "Submit", exact: true }).click();
  await isMarked(editor);
  await words(editor).fill("Come early");
  await submit();
  await expect(note).toHaveValue("Please look");
  await editor.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(editor.getByRole("region", { name: "Review" })).toContainText("You asked for a review");
});

test("the field that has the keyboard after a refusal is above the message", async ({ page, cms }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  await page.goto(`.${await cms.page({ parts: parts(...Array(9).fill(char("Fine"))) })}`);
  const { cards, refuse } = refusals(page);
  await expect(cards).toHaveCount(9);
  await page.getByRole("textbox", { name: "Notes" }).fill("Refused");
  const field = cards.nth(4).getByRole("textbox");
  const room = async () => (await page.locator(".action-bar").boundingBox())!.y - (await field.evaluate((el) => el.getBoundingClientRect().bottom));
  await page.evaluate((by) => scrollBy(0, by), 20 - (await room())); // just above the buttons, where the message comes
  await refuse("Parts is not valid: block 5 (Short text): the text is too long.");
  await expect(field).toBeFocused();
  expect(await room()).toBeGreaterThan(0);
});

test("at the end of a long form the reason of a refusal is in view, and messages do not cover the buttons", async ({ page, cms }) => {
  await page.setViewportSize({ width: 390, height: 700 });
  await page.goto(`.${await cms.page()}`);
  await title(page).fill(" ");
  await page.mouse.wheel(0, 5000);
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByRole("alert")).toBeInViewport({ ratio: 1 });
  await expect(title(page)).toBeFocused();
  await expect(title(page)).toBeInViewport({ ratio: 1 });
  await title(page).fill("Better");
  await saveDraft(page);
  const bar = await page.locator(".action-bar").boundingBox();
  const bottom = async () => {
    const message = await page.getByText("Draft saved").boundingBox();
    return message!.y + message!.height;
  };
  await expect.poll(bottom).toBeLessThan(bar!.y); // it slides in
});

for (const [name, label, typed] of [
  ["Ctrl+S saves the number that is being typed", "Rating", "4"],
  ["a decimal is not rounded", "Price", "12.34567"],
]) {
  test(name, async ({ page, cms }) => {
    const path = await cms.page();
    await page.goto(`.${path}`);
    await number(page, label).fill(typed);
    await saveDraft(page);
    await expect(number(page, label)).toHaveValue(typed);
    expect(await cms.field(path, label.toLowerCase())).toBe(typed);
  });
}

for (const locale of ["uk-UA", "fr-FR"]) {
  test.describe(locale, () => {
    test.use({ locale });
    test("a point is as good as a comma where it means nothing else", async ({ page, cms }) => {
      const path = await cms.page();
      await page.goto(`.${path}`);
      await number(page, "Price").clear();
      await number(page, "Price").pressSequentially("-12.5");
      await expect(number(page, "Price")).toHaveValue("-12,5");
      await saveDraft(page);
      expect(await cms.field(path, "price")).toBe("-12.5");
    });
  });
}

for (const [locale, copied, shown] of [["en-US", "€12,50", "12.50"], ["de-DE", "$1,250.99", "1250,99"]]) {
  test.describe(locale, () => {
    test.use({ locale });
    test("a price from another country keeps its decimals when it is pasted", async ({ page, cms }) => {
      const path = await cms.page();
      await page.goto(`.${path}`);
      await number(page, "Price").selectText();
      await number(page, "Price").evaluate((input, copied) => {
        const clipboardData = new DataTransfer();
        clipboardData.setData("text", copied);
        input.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
      }, copied);
      await expect(number(page, "Price")).toHaveValue(shown);
      await saveDraft(page);
      expect(await cms.field(path, "price")).toBe(String(Number(shown.replace(",", "."))));
    });
  });
}

test("a whole number takes no decimals", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const rating = number(page, "Rating");
  await rating.clear();
  await rating.pressSequentially("2.4");
  await expect(rating).toHaveValue("24");
});

test("a number outside its range is shown as it is", async ({ page, cms }) => {
  const path = await cms.page();
  await page.route(`**/admin/api${path}`, async (route) => {
    const response = await route.fetch();
    const form = await response.json();
    form.fields.find((f: { name: string }) => f.name === "rating").value = "9"; // from before there was a limit
    await route.fulfill({ response, json: form });
  });
  await page.goto(`.${path}`);
  await expect(number(page, "Rating")).toHaveValue("9");
});

test("a number that has to be 1 or more begins empty, and a draft can be saved without it", async ({ page, cms }) => {
  const { id } = await cms.send("POST", "/pages", { parent: "1", content_type: "models.Article", title: "Unrated", slug: "unrated" });
  await page.goto(`./pages/${id}`);
  await expect(number(page, "Rating")).toHaveValue("");
  await page.getByRole("textbox", { name: "Headline" }).fill("Soon");
  await saveDraft(page);
  expect(await cms.field(`/pages/${id}`, "headline")).toBe("Soon");
});

test("a number out of range is explained", async ({ page, cms }) => {
  await page.goto(`.${await cms.snippet("movies", { Name: "Stalker" })}`);
  await number(page, "Stars").fill("7");
  await save(page).click();
  await expect(page.getByRole("alert").getByText("must be at most 5")).toBeVisible();
});

test("a decimal does not block the save button", async ({ page, cms }) => {
  const path = await cms.snippet("movies", { Name: "Solaris" });
  await page.goto(`.${path}`);
  await expect(number(page, "Stars")).toHaveValue("");
  await number(page, "Price").fill("1.5");
  await save(page).click();
  await expect(page.getByText("Entry saved")).toBeVisible();
  expect(await cms.field(path, "Price")).toBe("1.5");
});

test("the year of a date can be typed again", async ({ page, cms }) => {
  const path = await cms.page({ starts: "2024-03-14" });
  await page.goto(`.${path}`);
  await page.getByRole("spinbutton", { name: /^year/ }).pressSequentially("2025");
  await saveDraft(page);
  expect(await cms.field(path, "starts")).toMatch(/^2025-03-14/);
});

test("a date is typed as people write it, and a short year is one of this century", async ({ page, cms }) => {
  const path = await cms.page({ starts: "" });
  await page.goto(`.${path}`);
  await page.getByRole("spinbutton", { name: /^month/ }).click();
  await page.keyboard.type("3/1/26");
  await saveDraft(page); // while the keyboard is in the year
  expect(await cms.field(path, "starts")).toBe("2026-03-01");
  await expect(page.getByRole("spinbutton", { name: /^year/ })).toHaveText("2026");
});

test("half a date is not lost without a word", async ({ page, cms }) => {
  const path = await cms.page({ starts: "2024-03-14" });
  await page.goto(`.${path}`);
  const year = page.getByRole("spinbutton", { name: /^year/ });
  await year.click();
  for (let i = 0; i < 4; i++) await page.keyboard.press("Backspace");
  await saveKey(page);
  await expect(page.getByRole("alert").getByText("Starts must be a date.")).toBeVisible();
  await page.getByRole("button", { name: "Dismiss" }).click();
  await year.pressSequentially("202");
  await saveKey(page);
  await expect(page.getByRole("alert").getByText("Starts must be a date.")).toBeVisible();
  expect(await cms.field(path, "starts")).toBe("2024-03-14");
  await title(page).click();
  await year.pressSequentially("2025");
  await saveDraft(page);
  expect(await cms.field(path, "starts")).toBe("2025-03-14");
  for (const part of ["month", "day", "year"]) {
    await page.getByRole("spinbutton", { name: new RegExp(`^${part}`) }).click();
    for (let i = 0; i < 4; i++) await page.keyboard.press("Backspace");
  }
  await saveDraft(page);
  expect(await cms.field(path, "starts")).toBe("");
});

test("a day that does not exist is not saved as another one", async ({ page, cms }) => {
  const path = await cms.page({ starts: "2026-05-20" });
  await page.goto(`.${path}`);
  const day = page.getByRole("spinbutton", { name: /^day/ });
  for (const typed of ["04312026", "02292025"]) {
    await page.getByRole("spinbutton", { name: /^month/ }).click();
    await page.keyboard.type(typed);
    await saveKey(page);
    await expect(page.getByRole("alert").getByText("Starts must be a date.")).toBeVisible();
    await expect(day).toHaveText(typed.slice(2, 4));
    await page.getByRole("button", { name: "Dismiss" }).click();
  }
  expect(await cms.field(path, "starts")).toBe("2026-05-20");
  await title(page).click(); // the picker takes the last day of the month
  await expect(day).toHaveText("28");
  await saveDraft(page);
  expect(await cms.field(path, "starts")).toBe("2025-02-28");
  await day.press("ArrowUp");
  await expect(day).toHaveText("29");
  await expect(unsaved(page)).toBeVisible();
  await title(page).click();
  await expect(day).toHaveText("28");
  await expect(unsaved(page)).toBeHidden();
});

test.describe("in Thailand", () => {
  test.use({ locale: "th-TH" });
  test("a date is typed in the calendar of the browser", async ({ page, cms }) => {
    const path = await cms.page({ starts: "2026-05-20" });
    await page.goto(`.${path}`);
    await expect(page.locator("[data-type=year]")).toHaveText("2569");
    await page.locator("[data-type=day]").click();
    await page.keyboard.type("21");
    await saveDraft(page);
    expect(await cms.field(path, "starts")).toBe("2026-05-21");
    await page.locator("[data-type=day]").click();
    await page.keyboard.type("3/6/2570");
    await saveDraft(page);
    expect(await cms.field(path, "starts")).toBe("2027-06-03");
  });
});

test("a date stays when somebody with an iPhone touches it", async ({ page, cms }) => {
  const path = await cms.page({ starts: "2026-05-20" });
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "platform", { get: () => "iPhone" });
    Object.defineProperty(navigator, "userAgentData", { get: () => undefined });
  });
  await page.goto(`.${path}`);
  await page.getByRole("textbox", { name: /^day/ }).click(); // no spinbutton there
  await title(page).fill("New");
  await saveDraft(page);
  expect(await cms.field(path, "starts")).toBe("2026-05-20");
});

test("an old block shows what is stored, not today's default", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "struct.card", value: { title: "Old" } }) })}`);
  const card = page.getByRole("listitem").filter({ hasText: "Tone" });
  await expect(card.getByRole("textbox", { name: "Title" })).toHaveValue("Old");
  await expect(card.getByRole("textbox", { name: "Tone" })).toHaveValue("");
});

test("a block whose type is gone is hidden, and the next save removes it", async ({ page, cms }) => {
  const { rows } = await cms.send("GET", "/pages?flat=true&q=Old%20blocks");
  const path = `/pages/${rows[0].id}`;
  await page.goto(`.${path}`);
  await expect(page.getByRole("button", { name: "Remove block" })).toHaveCount(1);
  await expect(unsaved(page)).toBeHidden();
  await title(page).fill("Old blocks, and a new title");
  await saveDraft(page);
  expect(await blocks(cms, path)).toEqual([{ type: "char", value: "Stays" }]);
});

test("when the session ends, unsaved edits survive signing in again", async ({ page, context, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await title(page).fill("Written for an hour");
  await context.clearCookies();
  await saveKey(page);
  const dialog = page.getByRole("dialog", { name: "You have been signed out" });
  const password = dialog.getByRole("textbox", { name: /^Password/ });
  await expect(password).toBeFocused();
  await password.fill("wrong");
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("alert")).toHaveText("Invalid credentials or inactive account.");
  await password.fill("secret123");
  await dialog.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByText("You are signed in again. Your edits are not saved yet")).toBeVisible();
  await expect(title(page)).toHaveValue("Written for an hour");
  await expect(page.getByRole("main").getByRole("alert")).toHaveCount(0);
  await saveDraft(page);
  expect(await cms.field(path, "title")).toBe("Written for an hour");
});

test("without unsaved edits the sign-in screen opens when the session has ended", async ({ page, context, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await expect(title(page)).toBeVisible();
  await context.clearCookies();
  await page.getByRole("link", { name: "History" }).click();
  await expect(page).toHaveURL(/\/admin\/login$/);
  await page.getByLabel("Email").fill("admin@example.com");
  await page.getByLabel("Password", { exact: true }).fill("secret123");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/pages\/\d+\/revisions$/);
});

test("a page of the site that asks for an account is shown after the sign-in", async ({ page, context }) => {
  const signIn = async () => {
    await page.goto("./login?next=/archive");
    await page.getByLabel("Email").fill("admin@example.com");
    await page.getByLabel("Password", { exact: true }).fill("secret123");
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page).toHaveURL(/:\d+\/archive$/);
  };
  await signIn(); // with an account that the page may have refused
  await context.clearCookies();
  await signIn();
});

test("signing in again keeps what is typed in a dialog, and the kind of session", async ({ page, context, cms }) => {
  const path = await cms.page();
  await context.clearCookies();
  await page.goto(`.${path}`);
  await page.getByLabel("Email").fill("admin@example.com");
  await page.getByLabel("Password", { exact: true }).fill("secret123");
  await page.getByText("Remember me").click();
  await page.getByRole("button", { name: "Sign in" }).click();
  const lasts = async () => (await context.cookies()).find((cookie) => cookie.name === "gotail_session")!.expires;
  await expect(title(page)).toBeVisible();
  expect(await lasts()).toBe(-1); // until the browser is closed
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: "Submit for review" }).click();
  const note = page.getByRole("textbox", { name: /^Note\b/ });
  await note.fill("Please check the times");
  await context.clearCookies();
  await page.getByRole("button", { name: "Submit" }).click();
  const dialog = page.getByRole("dialog", { name: "You have been signed out" });
  await dialog.getByLabel("Password", { exact: true }).fill("secret123");
  await dialog.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByText("You are signed in again.")).toBeVisible();
  expect(await lasts()).toBe(-1);
  await expect(note).toHaveValue("Please check the times");
  await page.getByRole("button", { name: "Submit" }).click();
  await expect(page.getByText("Submitted for review")).toBeVisible();
  await cms.send("DELETE", path); // or it is counted as waiting in another test
});

test("after signing in again no dialog goes on saying that the session has ended", async ({ page, context, cms }) => {
  await cms.snippet("movies", { Name: "Alien" });
  await cms.image("quay.png");
  const signInAgain = async () => {
    const dialog = page.getByRole("dialog", { name: "You have been signed out" });
    await dialog.getByLabel("Password", { exact: true }).fill("secret123");
    await dialog.getByRole("button", { name: "Sign in" }).click();
    await expect(dialog).toHaveCount(0);
  };
  await page.goto("./snippets/movies");
  await page.getByRole("button", { name: "Delete: Alien" }).click();
  const question = page.getByRole("alertdialog", { name: "Delete “Alien”?" });
  await context.clearCookies();
  await question.getByRole("button", { name: "Delete" }).click();
  await signInAgain();
  await expect(question).toBeVisible();
  await expect(page.getByText("Session expired")).toHaveCount(0);
  await question.getByRole("button", { name: "Delete" }).click();
  await expect(page.getByText("Entry deleted")).toBeVisible();

  // What could not be loaded comes by itself.
  await page.goto(`.${await cms.page()}`);
  await expect(page.getByRole("button", { name: "Choose image" })).toBeVisible();
  await context.clearCookies();
  await page.getByRole("button", { name: "Choose image" }).click();
  await signInAgain();
  await expect(page.getByRole("dialog", { name: "Choose image" }).getByRole("option", { name: /quay/ })).toBeVisible();
  await expect(page.getByText("Session expired")).toHaveCount(0);
  await page.keyboard.press("Escape");

  const tags = page.getByRole("group", { name: "Tags", exact: true });
  await context.clearCookies();
  await tags.getByRole("combobox").fill("fog");
  await tags.getByRole("combobox").press("Enter");
  await signInAgain();
  await expect(tags.getByText("Press Enter to add “fog”.")).toBeVisible();
  await expect(page.getByText("Session expired")).toHaveCount(0);
});

test("the browser asks about a number that is still being typed", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto("./");
  await page.evaluate((to) => (window as any).gotailAdmin.navigate(to), path);
  await number(page, "Price").click();
  await page.keyboard.type("42");
  await page.goBack();
  const question = page.getByRole("alertdialog", { name: "Unsaved changes" });
  await question.getByRole("button", { name: "Keep editing" }).click();
  await expect(unsaved(page)).toBeVisible();
  let asked = 0;
  page.on("dialog", (dialog) => (asked++, void dialog.accept()));
  await number(page, "Price").click();
  await page.keyboard.type("1");
  await page.close({ runBeforeUnload: true });
  await expect.poll(() => asked).toBe(1);
  await expect.poll(() => page.isClosed()).toBe(true);
});

test("a save between two words keeps the space", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await title(page).fill("The ferry ");
  await saveDraft(page);
  await page.keyboard.type("leaves at ten");
  await expect(title(page)).toHaveValue("The ferry leaves at ten");
  await saveDraft(page);
  expect(await cms.field(path, "title")).toBe("The ferry leaves at ten");
});
