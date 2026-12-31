import { expect, holdAnswers, parts, saveDraft, saveKey, test, WIDE, type CMS } from "./site";
import type { Locator, Page } from "@playwright/test";

const idOf = (path: string) => path.split("/").pop()!;
const texts = (ids: string[]) => JSON.stringify(ids);
const group = (page: Page, name: string) => page.getByRole("group", { name, exact: true });
const titles = (field: Locator) => field.getByRole("list").getByRole("link");
const offers = (page: Page, name: string) => page.getByRole("listbox", { name, exact: true }).getByRole("option");
const withPNG = (...names: string[]) => names.map((name) => `${name}.png`);

async function pictures(cms: CMS, ...names: string[]) {
  const ids: string[] = [];
  for (const name of names) ids.push(idOf(await cms.image(`${name}.png`, WIDE)));
  return ids;
}

async function drag(page: Page, from: Locator, to: Locator) {
  const [a, b] = [(await from.boundingBox())!, (await to.boundingBox())!];
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(a.x + a.width / 2 + 8, a.y + a.height / 2 + 8);
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 8 });
  await page.mouse.up();
}

test("several images are added at once, dragged into order, and removed", async ({ page, cms }) => {
  const [quay, crane, ferry, nets] = await pictures(cms, "quay", "crane", "ferry", "nets");
  const path = await cms.page({ gallery: texts([quay]) });
  await page.goto(`.${path}`);
  const [gallery, dialog] = [group(page, "Gallery"), page.getByRole("dialog")];
  const picture = (name: string) => gallery.getByRole("listitem").filter({ hasText: name });
  await expect(titles(gallery)).toHaveText(withPNG("quay"));
  await expect(gallery.getByText("At most 6")).toBeVisible();
  await gallery.getByRole("button", { name: "Add images" }).click();
  const option = (name: string) => dialog.getByRole("option", { name: new RegExp(name) });
  await expect(option("quay")).toHaveAttribute("aria-disabled", "true"); // it is in the list already
  await expect(dialog.getByRole("button", { name: "Add images" })).toBeDisabled();
  await option("ferry").click();
  await option("nets").click();
  await option("crane").click();
  await option("nets").click(); // and not that one
  await expect(dialog.getByText("There is room for 3 more images.")).toBeVisible();
  await dialog.getByRole("button", { name: "Add 2 images" }).click();
  await expect(titles(gallery)).toHaveText(withPNG("quay", "ferry", "crane"));
  await saveDraft(page);
  expect(await cms.field(path, "gallery")).toBe(texts([quay, ferry, crane]));

  await drag(page, picture("crane"), picture("quay"));
  await expect(titles(gallery)).toHaveText(withPNG("crane", "quay", "ferry"));
  await gallery.getByRole("button", { name: "Move crane" }).focus();
  await page.keyboard.press("End");
  await expect(titles(gallery)).toHaveText(withPNG("quay", "ferry", "crane"));
  await page.keyboard.press("ArrowLeft");
  await expect(titles(gallery)).toHaveText(withPNG("quay", "crane", "ferry"));
  await expect(gallery.getByRole("button", { name: "Move crane" })).toBeFocused();
  await expect(gallery.getByText("crane.png, 2 of 3")).toBeAttached();
  await gallery.getByRole("button", { name: "Remove: crane.png" }).click();
  await expect(titles(gallery)).toHaveText(withPNG("quay", "ferry"));
  await expect(gallery.getByRole("button", { name: "Remove: ferry.png" })).toBeFocused();
  await saveDraft(page);
  expect(await cms.field(path, "gallery")).toBe(texts([quay, ferry]));
  expect(nets).toBeTruthy();
});

test("Escape closes the dialog for several, and ticks nothing that is in the list already", async ({ page, cms }) => {
  const [quay, crane] = await pictures(cms, "quay", "crane", "ferry");
  await page.goto(`.${await cms.page({ gallery: texts([quay, crane]) })}`);
  const [gallery, dialog] = [group(page, "Gallery"), page.getByRole("dialog")];
  await gallery.getByRole("button", { name: "Add images" }).click();
  await expect(dialog.getByRole("option")).toHaveCount(3);
  await page.keyboard.press("ArrowDown"); // from the search into the pictures
  await expect(dialog.getByRole("option", { name: /ferry/ })).toBeFocused();
  await page.keyboard.press("Space");
  await expect(dialog.getByRole("button", { name: "Add 1 image" })).toBeEnabled();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(titles(gallery)).toHaveText(withPNG("quay", "crane"));
});

test("several files are uploaded at once into a gallery, and there is only room for so many", async ({ page, cms }) => {
  const ids = await pictures(cms, "quay", "crane", "ferry");
  const path = await cms.page({ gallery: texts(ids) });
  await page.goto(`.${path}`);
  const [gallery, dialog] = [group(page, "Gallery"), page.getByRole("dialog")];
  await gallery.getByRole("button", { name: "Add images" }).click();
  await dialog.getByLabel("choose files").setInputFiles([...["one", "two"].map((name) => ({ name: `${name}.png`, mimeType: "image/png", buffer: WIDE })), { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("x") }]);
  await expect(dialog.getByRole("alert")).toContainText("notes.txt is not one of the types this field accepts");
  await expect(dialog.getByRole("button", { name: "Add 2 images" })).toBeEnabled();
  await dialog.getByLabel("choose files").setInputFiles([{ name: "three.png", mimeType: "image/png", buffer: WIDE }]); // one alone can have words
  await dialog.getByLabel("Alt text").fill("The third");
  await dialog.getByRole("button", { name: "Upload" }).click();
  await expect(dialog.getByText("There is no room for more.")).toBeVisible();
  await expect(dialog.getByRole("option", { name: /^one/ })).toHaveAttribute("aria-selected", "true");
  await dialog.getByRole("button", { name: "Add 3 images" }).click();
  await expect(titles(gallery)).toHaveText([...withPNG("quay", "crane", "ferry"), "one", "two", "three"]);
  await expect(gallery.getByRole("button", { name: "Add images" })).toHaveCount(0);
});

test("authors and pages are rows, and what is gone says so", async ({ page, cms }) => {
  const [ada, tomas] = [idOf(await cms.snippet("authors", { Name: "Ada" })), idOf(await cms.snippet("authors", { Name: "Tomas" }))];
  const seen: string[] = [];
  for (const title of ["The first ferry", "The second ferry"]) {
    const path = await cms.page({ title }, "2");
    await cms.send("POST", `${path}/publish`);
    seen.push(idOf(path));
  }
  const path = await cms.page({ authors: texts([ada]) }, "2");
  await page.goto(`.${path}`);
  const [authors, see, dialog] = [group(page, "Authors"), group(page, "See also"), page.getByRole("dialog")];
  await authors.getByRole("button", { name: "Add authors" }).click();
  await dialog.getByRole("option", { name: "Tomas" }).click();
  await dialog.getByRole("button", { name: "Add 1 entry" }).click();
  await expect(titles(authors)).toHaveText(["Ada", "Tomas"]);
  await expect(dialog).toHaveCount(0); // or the mouse would be on what is left of it
  await drag(page, authors.getByRole("button", { name: "Move Tomas" }), authors.getByRole("button", { name: "Move Ada" }));
  await expect(titles(authors)).toHaveText(["Tomas", "Ada"]);
  await authors.getByRole("button", { name: "Add authors" }).click();
  await dialog.getByRole("button", { name: "New entry" }).click();
  await dialog.getByLabel("Name").fill("Ines");
  await dialog.getByRole("button", { name: "Save and add" }).click();
  await expect(titles(authors)).toHaveText(["Tomas", "Ada", "Ines"]);

  await see.getByRole("button", { name: "Add pages" }).click();
  await dialog.getByRole("button", { name: "The second ferry", exact: true }).click();
  await dialog.getByRole("searchbox").fill("first");
  await dialog.getByRole("button", { name: "The first ferry", exact: true }).click(); // and the other one is still chosen
  await dialog.getByRole("button", { name: "Add 2 pages" }).click();
  await expect(titles(see)).toHaveText(["The second ferry", "The first ferry"]);
  await saveDraft(page);
  expect(await cms.field(path, "see")).toBe(texts([seen[1], seen[0]]));

  await cms.send("DELETE", `/snippets/authors/${tomas}`);
  await page.reload();
  await expect(authors.getByRole("listitem").first()).toContainText("This snippet was deleted");
  await authors.getByRole("button", { name: "Remove: This snippet was deleted" }).click();
  await expect(titles(authors)).toHaveText(["Ada", "Ines"]);
});

test("a tag is typed: a known one is offered, and another one is new", async ({ page, cms }) => {
  const known: Record<string, string> = {};
  for (const Title of ["winter", "Wind power", "harbour"]) known[Title] = idOf(await cms.snippet("tags", { Title }));
  const path = await cms.page({ tags: texts([known.harbour]) });
  await page.goto(`.${path}`);
  const tags = group(page, "Tags");
  const box = tags.getByRole("combobox");
  const offered = offers(page, "Tags");
  await expect(titles(tags)).toHaveText(["harbour"]);
  await box.pressSequentially("win");
  await expect(offered).toHaveText(["Wind power", "winter", "Add “win”"]);
  await expect(offered.first()).toHaveAttribute("aria-selected", "true");
  await box.press("ArrowDown");
  await box.press("Enter");
  await expect(titles(tags)).toHaveText(["harbour", "winter"]);
  await expect(box).toHaveValue("");
  await expect(offered).toHaveCount(0);

  // Whoever is quick does not wait for the answer, and capitals make no other tag.
  await box.pressSequentially("WIND POWER");
  await box.press("Enter");
  await expect(titles(tags)).toHaveText(["harbour", "winter", "Wind power"]);
  await box.pressSequentially("night ferry,"); // a comma ends a tag, as Enter does
  await expect(titles(tags)).toHaveText(["harbour", "winter", "Wind power", "night ferry"]);
  await expect(box).toHaveValue("");
  await box.pressSequentially("Harbour"); // there already
  await box.press("Enter");
  await expect(box).toHaveValue("");
  await expect(titles(tags)).toHaveCount(4);
  await box.press("Backspace");
  await expect(titles(tags)).toHaveText(["harbour", "winter", "Wind power"]);
  await tags.getByRole("button", { name: "Remove: winter" }).click();
  await expect(titles(tags)).toHaveText(["harbour", "Wind power"]);

  await box.pressSequentially("fog");
  await expect(offered.last()).toHaveText("Add “fog”");
  await page.getByLabel("Headline").focus();
  await expect(tags.getByText("Press Enter to add “fog”.")).toBeVisible();
  await box.press("Enter");
  await expect(titles(tags)).toHaveText(["harbour", "Wind power", "fog"]);
  await saveDraft(page);
  const { rows } = await cms.send("GET", "/snippets/tags");
  expect(rows.map((r: { cells: string[] }) => r.cells[0]).sort()).toEqual(["Wind power", "fog", "harbour", "night ferry", "winter"]);
  await page.reload();
  await expect(titles(tags)).toHaveText(["harbour", "Wind power", "fog"]);
});

test("the offered tags are in sight, also at the end of a panel and of the page", async ({ page, cms }) => {
  for (let i = 1; i < 9; i++) {
    await cms.snippet("tags", { Title: `ferry ${i}` });
    await cms.snippet("places", { Name: `ferry ${i}`, Town: "Oban" });
  }
  const covered = (name: string) =>
    offers(page, name).evaluateAll((all) => {
      const isSeen = (el: Element, { x, y, height } = el.getBoundingClientRect()) => el.contains(document.elementFromPoint(x + 20, y + height / 2));
      return all.filter((el) => !isSeen(el)).map((el) => el.textContent);
    });
  for (const [name, path] of [["Tags", await cms.snippet("boats", { Name: "Marie" })], ["Places", await cms.page()]]) {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(`.${path}`);
    const box = group(page, name).getByRole("combobox");
    await box.pressSequentially("ferry");
    await expect(offers(page, name)).toHaveCount(9);
    await expect.poll(() => covered(name)).toEqual([]);
    await expect(page.getByRole("region", { name: "Actions" })).toBeInViewport({ ratio: 1 });

    await page.setViewportSize({ width: 1280, height: 420 }); // where not all of them have room
    await box.press("ArrowUp");
    await expect(offers(page, name).last()).toHaveAttribute("aria-selected", "true");
    await expect(offers(page, name).last()).toBeInViewport({ ratio: 1 });
  }
});

test("in the form of a dialog the offered tags lie above it, and the dialog stays", async ({ page, cms }) => {
  for (const Title of ["harbour", "winter"]) await cms.snippet("tags", { Title });
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "boats", snippet_id: 0 } }) })}`);
  await page.getByRole("button", { name: "Choose snippet" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "New entry" }).click();
  await dialog.getByLabel("Name").fill("Marie");
  const [tags, box] = [dialog.getByRole("group", { name: "Tags" }), dialog.getByRole("combobox", { name: "Tags" })];
  await box.pressSequentially("har");
  await offers(page, "Tags").filter({ hasText: /^harbour$/ }).click();
  await expect(titles(tags)).toHaveText(["harbour"]);
  await box.pressSequentially("win");
  await expect(offers(page, "Tags").first()).toHaveText("winter");
  await box.press("Escape");
  await expect(offers(page, "Tags")).toHaveCount(0);
  await box.press("ArrowDown"); // opens it again
  await expect(offers(page, "Tags").first()).toHaveText("winter");
  await expect(offers(page, "Tags").first()).toHaveAttribute("aria-selected", "true");
  await box.press("Enter");
  await expect(titles(tags)).toHaveText(["harbour", "winter"]);
  await dialog.getByRole("button", { name: "Save and select" }).click();
  await expect(dialog).toHaveCount(0);
  expect((await cms.send("GET", "/snippets/boats")).total).toBe(1);
});

test("on a small phone a long word for a tag stays in its frame", async ({ page, cms }) => {
  await page.setViewportSize({ width: 320, height: 700 });
  await page.goto(`.${await cms.page()}`);
  const [places, long] = [group(page, "Places"), "Haushaltssatzung_2027_Entwurf_final_v3_mit_allen_Anlagen"];
  await places.getByRole("combobox").fill(long);
  await page.getByLabel("Headline").focus();
  await expect(places.getByText(`Press Enter to add “${long}”.`)).toBeVisible();
  expect(await page.evaluate(() => document.scrollingElement!.scrollWidth - document.scrollingElement!.clientWidth)).toBeLessThanOrEqual(0);
  await places.getByRole("combobox").press("Enter"); // and it needs more than its name
  const title = page.getByRole("dialog").getByRole("heading", { name: `Add “${long}”` });
  expect(await title.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
});

test("a comma ends a tag also with the keys of a phone, which do not say what they are, and in a list that is pasted", async ({ page, cms }) => {
  await cms.snippet("tags", { Title: "Fog" });
  await page.goto(`.${await cms.page()}`);
  const tags = group(page, "Tags");
  const box = tags.getByRole("combobox");
  await box.focus();
  for (const typed of ["s", "e", "a", ","]) await page.keyboard.insertText(typed); // there is a text, and no key was pressed
  await expect(titles(tags)).toHaveText(["sea"]);
  await expect(box).toHaveValue("");
  await page.keyboard.insertText("fog, night ferry,, ice");
  await expect(titles(tags)).toHaveText(["sea", "Fog", "night ferry"]);
  await expect(box).toHaveValue("ice");
  await box.press("Enter");
  await expect(titles(tags)).toHaveText(["sea", "Fog", "night ferry", "ice"]);
});

test("of a list that is longer than there is room for, the rest makes no entries", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "struct.columns", value: { left: { items: [] }, right: { items: [] }, days: [] } }) })}`);
  const tags = page.getByRole("group", { name: "Tags", exact: true }).first(); // that of the block, for three
  await tags.getByRole("combobox").focus();
  await page.keyboard.insertText("sea, ice, fog, rain, sun,");
  await expect(titles(tags)).toHaveText(["sea", "ice", "fog"]);
  await expect(tags.getByText("There is no room for “sun”.")).toBeVisible();
  expect((await cms.send("GET", "/snippets/tags")).total).toBe(3);
});

test("a save waits for a tag that is on its way, and nobody leaves without a question", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const [tags, unsaved] = [group(page, "Tags"), page.getByText("Unsaved edits", { exact: true })];
  const type = async (words: string) => {
    await tags.getByRole("combobox").pressSequentially(words);
    await tags.getByRole("combobox").press("Enter");
  };
  const arrive = await holdAnswers(page, "**/admin/api/snippets/tags*");
  await type("fog");
  await expect(unsaved).toBeVisible();
  await saveKey(page);
  await expect(page.getByText("Waiting for 1 tag to arrive…")).toBeVisible();
  arrive();
  await expect(page.getByText("Draft saved")).toBeVisible();
  await expect(unsaved).toBeHidden();
  const [{ id }] = (await cms.send("GET", "/snippets/tags")).rows;
  expect(await cms.field(path, "tags")).toBe(texts([String(id)]));

  const arriveToo = await holdAnswers(page, "**/admin/api/snippets/tags*");
  await type("sea");
  await page.getByRole("link", { name: "Images", exact: true }).click();
  await page.getByRole("alertdialog", { name: "Unsaved changes" }).getByRole("button", { name: "Keep editing" }).click();
  arriveToo();
  await expect(titles(tags)).toHaveText(["fog", "sea"]);
});

test("a word for a tag that nobody has pressed Enter after is not lost without a question", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const tags = group(page, "Tags");
  await tags.getByRole("combobox").pressSequentially("fog");
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(tags.getByText("Press Enter to add “fog”.")).toBeVisible();
  await page.getByRole("link", { name: "Images", exact: true }).click();
  await page.getByRole("alertdialog", { name: "Unsaved changes" }).getByRole("button", { name: "Keep editing" }).click();
  await tags.getByRole("combobox").press("Enter");
  await expect(titles(tags)).toHaveText(["fog"]);
  await saveDraft(page);
  await page.getByRole("link", { name: "Images", exact: true }).click();
  await expect(page).toHaveURL(/media$/);
});

test("Backspace takes the last tag away, but does not go on with the tags when it is held down for a word", async ({ page, cms }) => {
  const ids: string[] = [];
  for (const Title of ["harbour", "winter"]) ids.push(idOf(await cms.snippet("tags", { Title })));
  await page.goto(`.${await cms.page({ tags: texts(ids) })}`);
  const tags = group(page, "Tags");
  const box = tags.getByRole("combobox");
  await expect(titles(tags)).toHaveText(["harbour", "winter"]);
  await box.pressSequentially("fog");
  for (let i = 0; i < 6; i++) await page.keyboard.down("Backspace"); // the key repeats, and nobody lets it go in time
  await page.keyboard.up("Backspace");
  await expect(box).toHaveValue("");
  await expect(titles(tags)).toHaveText(["harbour", "winter"]);
  await box.press("Backspace");
  await expect(titles(tags)).toHaveText(["harbour"]);
});

test("a tag that needs more than its name opens its form, with the name in it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const [places, dialog] = [group(page, "Places"), page.getByRole("dialog")];
  await places.getByRole("combobox").pressSequentially("Old quay");
  await offers(page, "Places").filter({ hasText: "Add “Old quay”" }).click();
  await expect(dialog.getByLabel("Name")).toHaveValue("Old quay");
  await dialog.getByLabel("Town").fill("Harbour town");
  await dialog.getByRole("button", { name: "Add", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(titles(places)).toHaveText(["Old quay"]);
  await expect(places.getByRole("combobox")).toBeFocused();
});

test("the form of a tag asks before it loses what was typed in it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const [places, dialog] = [group(page, "Places"), page.getByRole("dialog", { name: "Add “Old quay”" })];
  const question = page.getByRole("alertdialog", { name: "Discard what you have typed?" });
  const open = async () => {
    await places.getByRole("combobox").pressSequentially("Old quay");
    await offers(page, "Places").filter({ hasText: "Add “Old quay”" }).click();
    await expect(dialog.getByLabel("Name")).toBeFocused();
  };
  await open();
  await page.keyboard.press("Escape"); // there is nothing in it yet
  await expect(dialog).toHaveCount(0);
  await open();
  await dialog.getByLabel("Town").fill("Harbour town");
  await page.keyboard.press("Escape");
  await question.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog.getByLabel("Town")).toHaveValue("Harbour town");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toHaveCount(0);
  expect((await cms.send("GET", "/snippets/places")).total).toBe(0);
});

test("lists in a block work like those of a page", async ({ page, cms }) => {
  const [quay, crane] = await pictures(cms, "quay", "crane");
  const path = await cms.page({ parts: parts({ type: "struct.columns", value: { left: { items: [] }, right: { items: [] }, days: [] } }) });
  await page.goto(`.${path}`);
  const [block, dialog] = [page.getByRole("listitem").filter({ hasText: "Pictures" }), page.getByRole("dialog")];
  await block.getByRole("button", { name: "Add images" }).click();
  await dialog.getByRole("option", { name: /crane/ }).click();
  await dialog.getByRole("option", { name: /quay/ }).click();
  await dialog.getByRole("button", { name: "Add 2 images" }).click();
  const box = block.getByRole("combobox", { name: "Tags" });
  await box.pressSequentially("fog");
  const add = offers(page, "Tags").filter({ hasText: "Add “fog”" });
  await add.click(); // also where the list is longer than the block
  for (const words of ["sea", "ice"]) {
    await box.pressSequentially(words);
    await box.press("Enter");
  }
  await expect(box).toHaveCount(0); // three are the most
  await saveDraft(page);
  const { items } = JSON.parse(await cms.field(path, "parts"));
  expect(items[0].value).toMatchObject({ pictures: [Number(crane), Number(quay)], tags: [1, 2, 3] });
});
