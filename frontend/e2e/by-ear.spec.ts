// What a screen reader says of a screen, for people who do not see it: names, descriptions, and what is told by itself.
import type { Page } from "@playwright/test";
import { editor, expect, holdAnswers, parts, PNG, saveDraft, saveKey, test } from "./site";

const headline = (page: Page) => page.getByRole("textbox", { name: "Headline" });

const publishing = async (page: Page, name: RegExp) => {
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name }).click();
};

test("each entry that is added to a list is said, also when it is one again", async ({ page, cms }) => {
  for (const Name of ["Ada", "Ines"]) await cms.snippet("authors", { Name });
  await page.goto(`.${await cms.page()}`);
  const authors = page.getByRole("group", { name: "Authors", exact: true });
  for (const name of ["Ada", "Ines"]) {
    await authors.getByRole("button", { name: "Add authors" }).click();
    await expect(authors.locator("[role=status]")).toHaveText(""); // or nothing would change in there, and nobody would hear of it
    await page.getByRole("dialog").getByRole("option", { name }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Add 1 entry" }).click();
    await expect(authors.locator("[role=status]")).toHaveText("1 entry added");
  }
});

test("a dialog says more than its title when it opens", async ({ page, context, cms }) => {
  const path = await cms.page({ title: "The ferry" });
  await cms.send("POST", `${path}/publish`, {});
  await page.goto(`.${path}`);
  await headline(page).fill("New");
  await saveDraft(page);

  const says = async (role: "dialog" | "alertdialog", name: string, text: RegExp) => {
    await expect(page.getByRole(role, { name })).toHaveAccessibleDescription(text);
    await page.keyboard.press("Escape");
    await expect(page.getByRole(role, { name })).toHaveCount(0);
  };
  await page.getByRole("button", { name: "Delete" }).click();
  await says("alertdialog", "Delete “The ferry”?", /^You can restore it from the trash bin\.$/);
  await publishing(page, /^Discard draft/);
  await says("alertdialog", "Discard the draft?", /goes back to the version that visitors see/);
  await publishing(page, /^Publish later/);
  await says("dialog", "Publish later", /An edit before then cancels that/);
  await page.getByRole("button", { name: "Unpublished changes" }).click();
  await says("dialog", "Not published yet", /This is what publishing would change/);
  await headline(page).fill("Newer");
  await page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link", { name: "Pages" }).click();
  await says("alertdialog", "Unsaved changes", /Leaving now discards them/);
  await context.clearCookies();
  await headline(page).focus();
  await saveKey(page);
  await expect(page.getByRole("dialog", { name: "You have been signed out" })).toHaveAccessibleDescription(/What you have typed is still here/);
});

test("a field says how much room is left in it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "a".repeat(190) }) })}`);
  const text = page.getByRole("textbox", { name: "Short text" });
  const said = page.getByRole("listitem").filter({ has: text }).getByRole("status");
  await expect(text).toHaveAccessibleDescription("10 characters left");
  await text.press("End");
  await text.pressSequentially("bcd");
  await expect(text).toHaveAccessibleDescription("7 characters left");
  await expect(said).toHaveText("7 characters left");
  await text.fill("a".repeat(202));
  await expect(said).toHaveText("2 characters too many");
  await text.fill("Short");
  await expect(said).toHaveText("");
  await expect(text).toHaveAccessibleDescription("");
});

test("what somebody else does to a page that is open is said, and what one does oneself is not said twice", async ({ page, browser, site, cms, baseURL }) => {
  const path = await cms.page();
  await cms.send("POST", "/users", { email: "ines@ear.example", password: "secret123", first_name: "Ines", role: "moderator", is_active: "1" });
  const ines = (await browser.newContext({ storageState: await site.signIn("ines@ear.example"), baseURL })).request;
  const does = async (what: string, data = {}) => {
    const { version } = await cms.send("GET", path);
    await expect(await ines.post(`api${path}/${what}?version=${version}`, { data })).toBeOK();
    await page.mouse.move(200 + Math.random() * 50, 200);
    await page.clock.fastForward(21_000);
  };
  const said = (text: string) => page.getByRole("status").filter({ hasText: text });

  await page.clock.install();
  await page.goto(`.${path}`);
  await expect(headline(page)).toBeVisible();
  await does("schedule", { at: "2095-01-03T08:00:00Z" });
  await expect(said("The page goes live on Jan 3, 2095")).toBeAttached();
  await does("unschedule");
  await expect(said("It no longer goes live on Jan 3, 2095")).toBeAttached();

  await publishing(page, /^Submit for review/);
  await page.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(page.getByRole("region", { name: "Review" })).toContainText("You asked for a review");
  await expect(page.getByText("Submitted for review")).toBeVisible();
  await expect(said("You asked for a review")).toHaveCount(0);
  await does("send-back", { comment: "Say when it was" });
  await expect(said("Ines sent it back: Say when it was")).toBeAttached();

  await publishing(page, /^Publish(?! later)/);
  await expect(page.getByText("Page published")).toBeVisible();
  await expect(said("The page is live now.")).toHaveCount(0);
  await does("unpublish");
  await expect(said("The page is offline now.")).toBeAttached();

  await headline(page).fill("Mine");
  await cms.send("PUT", path, { ...Object.fromEntries((await cms.send("GET", path)).fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""])), headline: "Theirs" });
  await page.mouse.move(300, 300);
  await page.clock.fastForward(21_000);
  await expect(said("You changed this page in another window")).toBeVisible();
});

test("a chooser says what it has found, which file it was given, and what is chosen now", async ({ page, cms }) => {
  for (const name of ["quay.png", "ferry.png"]) await cms.image(name);
  await page.goto(`.${await cms.page()}`);
  const cover = page.getByRole("group", { name: "Cover" });
  await expect(cover.getByRole("button", { name: "Choose image" })).toHaveAccessibleDescription("No image chosen");
  await cover.getByRole("button", { name: "Choose image" }).click();
  const dialog = page.getByRole("dialog", { name: "Choose image" });
  const said = (text: string) => dialog.getByRole("status").getByText(text, { exact: true });
  await expect(said("2 images")).toBeAttached();
  await dialog.getByRole("searchbox").fill("quay");
  await expect(said("1 image")).toBeAttached();
  await dialog.getByRole("searchbox").fill("whale");
  await expect(dialog.getByRole("status").filter({ hasText: "No images match “whale”." })).toBeVisible();
  await dialog.locator("input[type=file]").setInputFiles({ name: "boat.png", mimeType: "image/png", buffer: PNG });
  await expect(dialog.getByRole("status").filter({ hasText: "boat.png" })).toBeVisible();
  await dialog.getByRole("button", { name: "Upload" }).click();
  await expect(said("Uploaded and selected")).toBeAttached();
  await expect(dialog.getByRole("button", { name: "Select image" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(cover.getByRole("button", { name: "Change image" })).toHaveAccessibleDescription("boat");
});

test("in the tree of a chooser one hears which level is open", async ({ page, cms }) => {
  await cms.page({}, "2");
  await page.goto("./settings/redirects/new");
  await page.getByRole("button", { name: "Choose page" }).click();
  const dialog = page.getByRole("dialog", { name: "Choose page" });
  await expect(dialog.getByRole("status")).toHaveText("2 pages");
  await dialog.getByRole("button", { name: "Open Home: 1 page" }).click();
  await expect(dialog.getByRole("status")).toHaveText("Home: 1 page");
  await expect(dialog.getByRole("navigation", { name: "Page location" }).locator("[aria-current]")).toHaveText("Home");
});

test("a text says what a key has switched on, how large a table is, and that an image is selected", async ({ page, cms }) => {
  const image = await cms.image("quay.png");
  await cms.send("PUT", image, { alt_text: "The quay at dawn" });
  await page.goto(`.${await cms.page({ body: `<p>Fog <img src="image:${image.split("/").at(-1)}"></p>` })}`);
  const said = page.locator(".rich-text-frame").filter({ has: editor(page) }).getByRole("status").last();
  await editor(page).focus();
  await page.keyboard.press("Control+Home");
  await expect(said).toHaveText("");
  await page.keyboard.press("Control+b");
  await expect(said).toHaveText("Bold on");
  await page.keyboard.type("Dense ");
  await page.keyboard.press("Control+b");
  await expect(said).toHaveText("Bold off");
  const toolbar = page.getByRole("toolbar", { name: "Formatting of Body" });
  await page.keyboard.press("ArrowLeft"); // into the bold word, which a screen reader reads
  await expect(toolbar.getByRole("button", { name: "Bold" })).toHaveAttribute("aria-pressed", "true");
  await expect(said).toHaveText("Bold off");
  await page.keyboard.press("Control+Alt+3");
  await expect(said).toHaveText("Heading 3 on");
  await page.keyboard.press("Control+Alt+2");
  await expect(said).toHaveText("Heading 2 on, Heading 3 off");
  await page.keyboard.press("Control+Alt+2");
  await expect(said).toHaveText("Heading 2 off");

  await page.keyboard.press("End");
  await page.keyboard.press("ArrowLeft");
  await expect(said).toHaveText("Image: The quay at dawn. The box for its alt text comes after the text.");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("textbox", { name: "Alt text" })).toBeFocused();

  await editor(page).focus();
  await page.keyboard.press("Control+End");
  await page.keyboard.press("Enter");
  await toolbar.getByRole("button", { name: "Table" }).click();
  await expect(said).toHaveText("Table with 3 rows and 3 columns");
  await page.getByRole("button", { name: "Add a row below" }).click();
  await expect(said).toHaveText("Table with 4 rows and 3 columns");
  await page.getByRole("button", { name: "Delete table" }).click();
  await expect(said).toHaveText("Table deleted");
});

test("what is ticked is said, and what to do with it", async ({ page, cms }) => {
  const paths = [await cms.page({}, "2"), await cms.page({}, "2")];
  await page.goto("./pages?section=2");
  await page.getByRole("checkbox", { name: /^Select Page/ }).first().press("Space");
  await expect(page.getByRole("status").filter({ hasText: "1 selected. What to do with them comes before the list." })).toBeAttached();

  await page.goto(`.${paths[0]}/revisions`);
  await expect(page.getByRole("status").filter({ hasText: "Tick two versions to compare them." })).toBeVisible();
  const [newest, first] = [page.getByRole("checkbox", { name: /^Compare version #\d+ of / }).first(), page.getByRole("checkbox", { name: /^Compare version #\d+ of / }).last()];
  expect(await newest.getAttribute("aria-label")).not.toBe(await first.getAttribute("aria-label")); // though they are of the same minute
  await newest.press("Space");
  await first.press("Space");
  await expect(page.getByRole("status").filter({ hasText: "2 versions ticked" })).toBeVisible();
});

test("a filter, a list that opens, and the boxes of a group say what they are about", async ({ page }) => {
  await page.goto("./audit");
  await page.getByRole("button", { name: "Any dates" }).click();
  const dates = page.getByRole("dialog", { name: "Dates" });
  await expect(dates.getByRole("button", { name: "Any dates" })).toHaveAttribute("aria-pressed", "true");
  await expect(dates.getByRole("button", { name: "Today", exact: true })).toHaveAttribute("aria-pressed", "false");
  await page.goto("./users/1");
  await page.getByRole("button", { name: /Time zone$/ }).click();
  await expect(page.getByRole("dialog", { name: "Time zones" })).toBeVisible();
  await page.goto("./settings/groups/editor");
  await expect(page.getByRole("checkbox", { name: "Clear all: Snippets" })).toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Select all: Users" })).not.toBeChecked();
});

test("a block says its place, and one hears what has become of it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "Quay" }, { type: "char", value: "" }, { type: "struct.card", value: { title: "Ferry", tone: "calm" } }) })}`);
  const said = (text: string) => page.getByRole("status").filter({ hasText: text });
  await expect(page.getByRole("button", { name: "Card", exact: true })).toHaveAccessibleDescription("Block 3 of 3");
  await page.getByRole("button", { name: "Remove block: Short text" }).last().dblclick();
  await expect(said("Short text removed, 2 blocks left")).toBeAttached();
  await page.getByRole("list", { name: "Parts" }).getByRole("button", { name: "Remove block: Short text" }).dblclick(); // and not in the copy that fades out
  await expect(page.getByText("Block removed")).toBeVisible();
  await page.getByRole("button", { name: "Undo", exact: true }).last().click();
  await expect(said("Short text is back, 1 of 2")).toBeAttached();

  await page.getByRole("button", { name: "Add block", exact: true }).click();
  await expect(page.getByRole("listbox", { name: "Add block" }).getByRole("option").first()).toBeFocused();
  await page.getByRole("option", { name: "Byline" }).click();
  await expect(said("Byline added, 3 of 3")).toBeAttached();
  const choose = page.getByRole("group", { name: "Byline" }).getByRole("group", { name: "Author" }).getByRole("button", { name: "Choose" });
  await expect(choose).toBeFocused();
  await expect(choose).toHaveAccessibleDescription("None chosen");
});

test("a screen that takes long says so, and its title when it is there", async ({ page, cms }) => {
  const path = await cms.page({ title: "Fog on the quay" }, "2");
  await page.goto("./pages?section=2");
  const go = await holdAnswers(page, `**/admin/api${path}`);
  await page.getByRole("link", { name: "Fog on the quay", exact: true }).click();
  await expect(page.getByRole("status").filter({ hasText: "Loading…" })).toBeAttached();
  go();
  await expect(page.getByRole("status").filter({ hasText: "Fog on the quay" })).toBeAttached();
});

test("the next page of a list is said", async ({ page, cms }) => {
  for (let i = 0; i < 21; i++) await cms.snippet("authors", { Name: `Author ${i}` });
  await page.goto("./snippets/authors");
  const said = page.getByRole("status").filter({ hasText: "21 entries" });
  await expect(said).toHaveText("21 entries, page 1 of 2");
  await page.getByRole("button", { name: "Next page" }).click();
  await expect(said).toHaveText("21 entries, page 2 of 2");
});

test("a link that is only an icon says its name once", async ({ page, cms }) => {
  await cms.page({ title: "Fog" }, "2");
  const chrome = await page.context().newCDPSession(page); // Playwright takes every tooltip for a description
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto("./pages?section=2");
    await expect(page.getByRole("link", { name: "Edit Fog" })).toBeVisible();
    const { nodes } = await chrome.send("Accessibility.getFullAXTree");
    expect(nodes.filter(({ name, description }) => description?.value && description.value === name?.value).map(({ name }) => name!.value)).toEqual([]);
  }
});
