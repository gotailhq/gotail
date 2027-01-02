import { devices } from "@playwright/test";
import { expect, holdAnswers, parts, PNG, test, WIDE } from "./site";

const focused = "document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent";

test("Tab reaches everything in the rows of a list, and Enter opens a page", async ({ page, cms }) => {
  const path = await cms.page();
  const title = await cms.field(path, "title");
  await page.goto("./pages");
  await page.getByRole("searchbox").fill(title);
  await expect(page.getByRole("row")).toHaveCount(2);
  const seen: string[] = [];
  for (let i = 0; i < 4; i++) {
    await page.keyboard.press("Tab");
    seen.push(String(await page.evaluate(focused)).trim());
  }
  expect(seen).toEqual(["Show", "Select all pages of this list", `Select ${title}`, title]);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${path}$`));
});

test("Ctrl+K opens the search from inside a list, and the arrows keep the chosen result in view", async ({ page, cms }) => {
  for (let i = 0; i < 12; i++) await cms.page({ headline: "Lighthouse" });
  await page.goto("./pages");
  await page.getByRole("checkbox", { name: "Select all pages of this list" }).focus();
  await page.keyboard.press("Control+k");
  const dialog = page.getByRole("dialog", { name: "Search" });
  await dialog.getByRole("searchbox").fill("Page");
  await expect(dialog.getByRole("option")).toHaveCount(5); // four pages, and the line that shows all of them
  await expect(dialog.getByRole("status")).toHaveText("12 pages");
  await page.keyboard.press("ArrowUp");
  await expect(dialog.getByRole("option", { selected: true })).toHaveAccessibleName("Show all 12 pages");
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("option")).toHaveCount(13);
  for (let i = 0; i < 10; i++) await page.keyboard.press("ArrowDown");
  const chosen = dialog.getByRole("option", { selected: true });
  await expect(chosen).toBeInViewport({ ratio: 1 });
  // A screen reader hears of it, although the keyboard stays in the search box.
  await expect(chosen).toHaveAccessibleName(/^Page \d+ \S.* Draft$/);
  await expect(dialog.getByRole("searchbox")).toBeFocused();
  await expect(dialog.getByRole("searchbox")).toHaveAttribute("aria-activedescendant", (await chosen.getAttribute("id"))!);
});

test("Enter opens the best result, also when the list of the search appears below the mouse", async ({ page, cms }) => {
  for (let i = 0; i < 4; i++) await cms.snippet("movies", { Name: `Night ferry ${i}` });
  const best = await cms.snippet("movies", { Name: "Ferry" });
  await page.goto("./");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await page.keyboard.press("Control+k");
  const dialog = page.getByRole("dialog", { name: "Search" });
  await dialog.getByRole("searchbox").fill("night");
  const box = (await dialog.getByRole("option").nth(2).boundingBox())!;
  await dialog.getByRole("searchbox").fill("");
  await page.mouse.move(box.x + 50, box.y + 20); // nothing is there now
  await dialog.getByRole("searchbox").fill("ferry");
  await expect(dialog.getByRole("option", { name: /^Night ferry/ }).first()).toBeVisible();
  await page.waitForTimeout(300); // a browser tells of the mouse a moment after the list has changed
  await expect(dialog.getByRole("option", { selected: true })).toHaveAccessibleName(/^Ferry/);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${best}$`));
});

test("the search begins with what was opened last", async ({ page, cms }) => {
  const [path, image] = [await cms.page(), await cms.image("quay.png")];
  for (const at of [image, path, "/pages"]) {
    await page.goto(`.${at}`);
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  }
  await page.keyboard.press("Control+k");
  const opened = page.getByRole("listbox", { name: "Opened last" });
  await expect(opened.getByRole("option")).toHaveText([new RegExp(await cms.field(path, "title")), /quay/]);
  await page.keyboard.press("Enter"); // so that one is back there with two keys
  await expect(page).toHaveURL(new RegExp(`${path}$`));
});

test("Ctrl+S saves the alt text that is being typed in the list of images", async ({ page, cms }) => {
  await page.goto("./media");
  await page.getByLabel("choose files").setInputFiles({ name: "crane.png", mimeType: "image/png", buffer: PNG });
  await expect(page.getByText("1 image uploaded")).toBeVisible();
  await page.getByRole("button", { name: "List" }).click();
  const box = page.getByRole("textbox", { name: /alt text/i }).first();
  await box.fill("A crane");
  await page.keyboard.press("Control+s");
  await expect(page.getByText("Alt text saved")).toBeVisible();
  await expect(box).toBeFocused();
  expect((await cms.send("GET", "/media")).images[0].alt_text).toBe("A crane");
});

test("a long title does not make the screen wider than the window", async ({ page, cms }) => {
  const path = await cms.page();
  const { fields } = await cms.send("GET", path);
  const values = Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""]));
  await cms.send("PUT", path, { ...values, title: "Summer timetable of the ferries between the islands and the mainland, with every stop and every price of the season" });
  for (const width of [390, 768, 1024]) {
    await page.setViewportSize({ width, height: 800 });
    for (const screen of [path, `${path}/revisions`]) {
      await page.goto(`.${screen}`);
      await expect(page.getByRole("navigation", { name: "Breadcrumbs" })).toBeVisible();
      expect(await page.evaluate("document.documentElement.scrollWidth - document.documentElement.clientWidth"), `${screen} at ${width}`).toBeLessThanOrEqual(0);
    }
  }
});

test("without a mouse the buttons of an image can be seen", async ({ browser, admin, baseURL, cms, page }) => {
  await page.goto("./media");
  await page.getByLabel("choose files").setInputFiles({ name: "quay.png", mimeType: "image/png", buffer: PNG });
  await expect(page.getByText("1 image uploaded")).toBeVisible();
  const { defaultBrowserType: _, ...tablet } = devices["iPad Pro 11 landscape"];
  const touch = await (await browser.newContext({ ...tablet, storageState: admin, baseURL })).newPage();
  await touch.goto("./media");
  const edit = touch.getByRole("link", { name: "Edit quay" });
  await expect(edit.locator("xpath=ancestor::span[contains(@class,'transition-opacity')]")).toHaveCSS("opacity", "1");
});

test("the keyboard focus on the button for a file in a chooser can be seen", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("button", { name: "Choose image" }).click();
  const input = page.getByRole("dialog").locator("input[type=file]");
  for (let i = 0; i < 5 && !(await input.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press("Tab");
  await expect(input).toBeFocused();
  await expect(input.locator("xpath=ancestor::*[contains(@class,'border-dashed')]")).toHaveCSS("outline-style", "solid");
});

test("a new screen begins at its title, and the way back leads to where one was", async ({ page, cms }) => {
  const [first, second] = [await cms.page({ title: "Quay" }, "2"), await cms.page({ title: "Tide" }, "2")];
  await page.goto("./pages?section=2");
  await page.evaluate(() => Object.assign(window, { isSame: true }));
  const link = page.getByRole("link", { name: "Tide", exact: true });
  await link.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Tide", level: 1 })).toBeFocused();
  await expect(page).toHaveURL(new RegExp(`${second}$`));
  await page.goBack();
  await expect(link).toBeFocused();
  await page.getByRole("link", { name: "Users" }).press("Enter");
  await expect(page.getByRole("heading", { name: "Users", level: 1 })).toBeFocused();
  expect(await page.evaluate(() => "isSame" in window)).toBe(true); // nothing has loaded the admin again

  await page.goto(`.${first}`);
  const title = page.getByRole("heading", { name: "Quay", level: 1 });
  await expect(title).toBeVisible();
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter"); // Skip to content
  await expect(title).toBeFocused();
});

test("the keyboard goes on beside what it has moved or taken away", async ({ page, cms }) => {
  for (const Name of ["Alien", "Brazil", "Casablanca"]) await cms.snippet("movies", { Name });
  await page.goto("./snippets/movies");
  const remove = async (name: string) => {
    await page.getByRole("button", { name: `Delete: ${name}` }).press("Enter");
    await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).press("Enter");
    await expect(page.getByRole("link", { name, exact: true })).toHaveCount(0);
  };
  await remove("Brazil");
  await expect(page.getByRole("link", { name: "Casablanca", exact: true })).toBeFocused();
  await remove("Casablanca");
  await expect(page.getByRole("link", { name: "Alien", exact: true })).toBeFocused();
  await remove("Alien");
  await expect(page.getByRole("heading", { name: "Movies", level: 1 })).toBeFocused();

  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "One" }, { type: "rich_text", value: "<p>Two</p>" }) })}`);
  await page.getByRole("button", { name: "Move down: Short text" }).press("Enter");
  await expect(page.getByRole("button", { name: "Move up: Short text" })).toBeFocused(); // it is the last one now
  await expect(page.getByRole("status").filter({ hasText: "Short text, 2 of 2" })).toBeAttached();
  for (let i = 0; i < 2; i++) await page.getByRole("button", { name: "Remove block: Short text" }).press("Enter");
  await expect(page.getByRole("list", { name: "Parts" }).getByRole("button", { name: "Text", exact: true })).toBeFocused();
});

test("a block that is moved to the end keeps the keyboard on its arrows", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "One" }, { type: "rich_text", value: "<p>Two</p>" }, { type: "char", value: "Three" }) })}`);
  await page.getByRole("button", { name: "Move down: Text" }).press("Enter");
  await expect(page.getByRole("button", { name: "Move up: Text" })).toBeFocused();
  for (let i = 0; i < 3; i++) await page.keyboard.press("Enter"); // whoever is quick does not remove it
  await expect(page.getByRole("list", { name: "Parts" }).getByRole("button", { name: "Text", exact: true })).toBeVisible();
});

test("a new block has the keyboard, also when there is something to choose in it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("option", { name: "Byline" }).press("Enter");
  await expect(page.getByRole("button", { name: "Choose", exact: true })).toBeFocused();
  await page.getByRole("button", { name: "Add block", exact: true }).press("Enter");
  await expect(page.getByRole("option").first()).toBeFocused();
  await page.keyboard.type("quote");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("textbox", { name: "Content" })).toBeFocused();
});

test("the kinds between two blocks take the keyboard, and give it back", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "One" }, { type: "char", value: "Two" }) })}`);
  const plus = page.getByRole("button", { name: "Add block below: Short text" });
  await page.getByRole("textbox", { name: "Short text" }).first().press("Tab");
  await expect(plus).toBeFocused();
  await expect(plus.locator("svg")).toHaveCSS("opacity", "1");
  await page.keyboard.press("Enter");
  await expect(plus).toHaveAttribute("aria-expanded", "true");
  const kinds = page.getByRole("listbox", { name: "Add block below: Short text" });
  await expect(kinds.getByRole("option").first()).toBeFocused();
  for (const [key, at] of [["ArrowRight", 1], ["ArrowDown", 2], ["ArrowUp", 1], ["ArrowLeft", 0]] as const) {
    await page.keyboard.press(key);
    await expect(kinds.getByRole("option").nth(at)).toBeFocused();
  }
  await page.keyboard.press("Escape");
  await expect(plus).toBeFocused();
  await expect(kinds).toHaveCount(0);

  await page.keyboard.press("Enter");
  await expect(kinds.getByRole("option").first()).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Close", exact: true })).toBeFocused();
  await page.keyboard.press("Tab"); // out of them
  await expect(kinds).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Short text", exact: true }).last()).toBeFocused();

  const last = page.getByRole("button", { name: "Add block", exact: true });
  await last.press("Enter");
  await page.keyboard.press("Escape");
  await expect(last).toBeFocused();
  await expect(last).toBeInViewport();
});

test("on a tablet the open navigation has the keyboard, and gives it back", async ({ page, cms }) => {
  await page.setViewportSize({ width: 820, height: 1100 });
  await page.goto(`.${await cms.page()}`);
  const open = page.getByRole("button", { name: "Open navigation" });
  await open.press("Enter");
  await expect(page.getByRole("button", { name: "Close navigation" })).toBeFocused();
  for (let i = 0; i < 30; i++) {
    await page.keyboard.press("Tab");
    expect(await page.evaluate(() => document.querySelector("main")!.contains(document.activeElement))).toBe(false);
  }
  await page.keyboard.press("Escape");
  await expect(open).toBeFocused();
  await open.press("Enter");
  await page.getByRole("link", { name: "Images", exact: true }).press("Enter");
  await expect(page.getByRole("heading", { name: "Images", level: 1 })).toBeFocused();

  await open.press("Enter");
  await page.setViewportSize({ width: 1280, height: 800 }); // it was turned
  await expect(page.getByRole("button", { name: "Close navigation" })).toHaveCount(0); // the links are others then
  await page.getByRole("link", { name: "Trash bin" }).press("Enter");
  await expect(page.getByRole("heading", { name: "Trash bin", level: 1 })).toBeFocused();
});

test("a long comparison can be scrolled with the keys", async ({ page, cms }) => {
  const path = await cms.page({}, "2");
  await cms.send("POST", `${path}/publish`, {});
  const { fields } = await cms.send("GET", path);
  const values = Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""]));
  await cms.send("PUT", path, { ...values, body: Array.from({ length: 60 }, (_, i) => `<p>Line ${i}</p>`).join("") });
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "Unpublished changes" }).press("Enter");
  const last = page.getByRole("dialog").getByText("Line 59");
  await expect(last).toBeAttached();
  for (let i = 0; i < 2; i++) await page.keyboard.press("Tab");
  await page.keyboard.press("End");
  await expect(last).toBeInViewport();
});

test("Ctrl+Z takes back what was removed, and the keyboard is on it again", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "One" }, { type: "rich_text", value: "<p>Two</p>" }) })}`);
  const list = page.getByRole("list", { name: "Parts" });
  for (let i = 0; i < 2; i++) await page.getByRole("button", { name: "Remove block: Short text" }).press("Enter");
  await expect(list.getByRole("button", { name: "Text", exact: true })).toBeFocused();
  await page.keyboard.press("Control+z");
  await expect(list.getByRole("button", { name: "Short text", exact: true })).toBeFocused();
  await expect(page.getByText("Block removed")).toHaveCount(0);

  for (let i = 0; i < 2; i++) await page.getByRole("button", { name: "Remove block: Short text" }).press("Enter");
  await expect(page.getByText("Block removed")).toBeVisible();
  const title = page.getByRole("textbox", { name: /^Title/ });
  await title.focus();
  await page.keyboard.type("x");
  await page.keyboard.press("Control+z"); // is for the text
  await expect(list.getByRole("button", { name: "Short text", exact: true })).toHaveCount(0);
});

test("the keyboard comes back from a message, and to a button that has worked", async ({ page, cms }) => {
  for (const Name of ["Alien", "Brazil"]) await cms.snippet("movies", { Name });
  await page.goto("./snippets/movies");
  await page.getByRole("button", { name: "Delete: Brazil" }).press("Enter");
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).press("Enter");
  await expect(page.getByRole("link", { name: "Alien", exact: true })).toBeFocused();
  await page.getByRole("button", { name: "Undo" }).press("Enter");
  await expect(page.getByRole("link", { name: "Brazil", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Alien", exact: true })).toBeFocused();

  const path = await cms.page({}, "2");
  await page.goto(`.${path}`);
  const actions = page.getByRole("button", { name: "Publishing actions" });
  const release = await holdAnswers(page, `**${path}/publish*`);
  await actions.press("Enter");
  await page.keyboard.press("Enter");
  await expect(actions).toBeDisabled();
  await expect(async () => expect(await page.evaluate(() => document.activeElement!.tagName)).toBe("BODY")).toPass();
  release();
  await expect(page.getByText("Page published")).toBeVisible();
  await expect(actions).toBeFocused();
});

test("the keyboard stays in its row, also when the thing that it was on was no stop for the Tab key", async ({ page, cms }) => {
  await cms.snippet("movies", { Name: "Alien" });
  await page.goto("./snippets/movies");
  await page.getByRole("row", { name: /Alien/ }).evaluate((row) => {
    const option = row.lastElementChild!.appendChild(document.createElement("span"));
    option.tabIndex = -1; // as the kind of a block in WebKit, at the moment in which it is chosen
    option.focus();
    setTimeout(() => option.remove(), 50);
  });
  await expect(page.getByRole("link", { name: "Alien", exact: true })).toBeFocused();
});

test("F6 leads from the text to the buttons and back, and from a list to what can be done with the selected pages", async ({ page, cms }) => {
  const path = await cms.page({ title: "Quay" });
  await page.goto(`.${path}`);
  await expect(page.getByRole("heading", { name: "Quay", level: 1 })).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(page.getByText("F6 goes to the next part of the screen")).toBeInViewport();
  const body = page.getByRole("textbox", { name: "Body" });
  await body.focus();
  await page.keyboard.press("F6");
  await expect(page.getByRole("button", { name: "Save draft" })).toBeFocused();
  await page.keyboard.press("F6");
  await expect(body).toBeFocused();

  await page.goto("./pages");
  const box = page.getByRole("checkbox", { name: "Select Quay" });
  await box.press("Space");
  await page.keyboard.press("F6");
  await expect(page.getByRole("button", { name: "Publish", exact: true })).toBeFocused();
  await page.keyboard.press("Shift+F6");
  await expect(box).toBeFocused();
});

test("after a refusal the keyboard is in the field that is wrong, whatever its kind", async ({ page, cms }) => {
  const path = await cms.page({}, "2");
  await page.goto(`.${path}`);
  const rating = page.getByRole("textbox", { name: "Rating" });
  await rating.fill("");
  await page.getByRole("button", { name: "Publishing actions" }).press("Enter");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("alert")).toContainText("Rating is required");
  await expect(rating).toBeFocused();

  await page.goto("./users/new");
  await page.getByRole("textbox", { name: "Email" }).fill("eve@example.com");
  await page.keyboard.press("Control+s");
  await expect(page.getByRole("alert")).toContainText("Password is required");
  await expect(page.getByLabel(/^Password/)).toBeFocused();
});

test("in the chooser of a page the keyboard goes along, level by level and from page to page", async ({ page, cms }) => {
  const parent = (await cms.page({ title: "Archive" }, "2")).split("/").at(-1)!;
  for (let i = 0; i < 21; i++) await cms.page({ title: `Report ${i}` }, parent);
  await page.goto("./pages/new");
  await page.getByRole("button", { name: /Choose page|Change page/ }).press("Enter");
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("searchbox")).toBeFocused();
  await dialog.getByRole("button", { name: /^Open Home/ }).press("Enter");
  await expect(dialog.getByRole("navigation").getByRole("button", { name: "Home" })).toBeFocused();
  await dialog.getByRole("button", { name: /^Open Archive/ }).press("Enter");
  await expect(dialog.getByRole("navigation").getByRole("button", { name: "Archive" })).toBeFocused();
  await dialog.getByRole("button", { name: "Next page" }).press("Enter");
  await expect(dialog.getByRole("button", { name: "Report 20", exact: true })).toBeVisible();
  await page.keyboard.press("Tab");
  expect(await page.evaluate(() => document.querySelector("[role=dialog] table")!.contains(document.activeElement))).toBe(true);

  await page.goto(`./pages?section=${parent}`);
  await page.getByRole("button", { name: "Next page" }).press("Enter");
  await expect(page.getByRole("link", { name: "Report 20", exact: true })).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("checkbox", { name: "Select all pages of this list" })).toBeFocused();
  await expect(page.getByRole("columnheader", { name: "Title" })).toBeInViewport();
});

test("a new entry in a chooser begins in its first field", async ({ page, cms }) => {
  await cms.snippet("authors", { Name: "Ada" });
  await page.goto("./snippets/movies/new");
  await page.getByRole("button", { name: "Choose", exact: true }).press("Enter");
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "New entry" }).press("Enter");
  await expect(dialog.getByRole("textbox", { name: /^Name/ })).toBeFocused();
});

test("one can see where the keyboard is: on a tab, and in a field while there is a message", async ({ page, cms }) => {
  await page.setViewportSize({ width: 1280, height: 700 });
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("tab", { name: "Content" }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.getByRole("tab", { name: "Promote" })).toHaveCSS("box-shadow", /inset/);
  await page.keyboard.press("ArrowLeft");

  await page.keyboard.press("Control+s");
  const message = page.locator(".toast", { hasText: "No changes to save" });
  await expect(message).toBeVisible();
  const above = (await page.getByRole("region", { name: "Actions" }).boundingBox())!.y;
  await expect(async () => expect((await message.boundingBox())!.y).toBeLessThan(above - 60)).toPass(); // it has arrived
  const { y } = (await message.boundingBox())!;
  const rating = page.getByRole("textbox", { name: "Rating" });
  await page.getByRole("button", { name: "Choose image" }).focus();
  await rating.evaluate((el, y) => window.scrollBy(0, el.getBoundingClientRect().top - y - 5), y); // it is below the message now
  await page.keyboard.press("Tab");
  await expect(rating).toBeFocused();
  const box = (await rating.boundingBox())!;
  expect(box.y + box.height).toBeLessThanOrEqual(y);
});

test("the focal point says which keys move it to whoever has reached it with them", async ({ page, cms }) => {
  await page.goto(`.${await cms.image("quay.png", WIDE)}`);
  const hint = page.getByText("The arrow keys move it");
  await expect(hint).toHaveCSS("position", "absolute"); // for a screen reader only
  await page.getByRole("textbox", { name: "Alt text" }).focus();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("slider", { name: "Focal point" })).toBeFocused();
  await expect(hint).toHaveCSS("position", "static");
});

test("an icon shows its name to the keyboard as well", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("textbox", { name: "Body" }).focus();
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("Home");
  const name = page.locator(".tooltip");
  await expect(name).toHaveText("Heading 2");
  await page.keyboard.press("ArrowRight");
  await expect(name).toHaveText("Heading 3");
  await page.keyboard.press("Escape");
  await expect(name).toHaveCount(0);
  await page.getByRole("button", { name: "Save draft" }).press("Tab");
  await expect(name).toHaveCount(0); // it has its words on it
});

test("a choice that is cleared and a block that is removed leave the keyboard in their field", async ({ page, cms }) => {
  await cms.image();
  await page.goto(`.${await cms.page()}`);
  const cover = page.getByRole("group", { name: /^Cover/ });
  const choose = cover.getByRole("button", { name: "Choose image" });
  await choose.press("Enter");
  await page.getByRole("dialog").getByRole("option").first().press("Enter");
  await cover.getByRole("button", { name: "Clear selection" }).press("Enter");
  await expect(choose).toBeFocused();

  const parts = page.getByRole("group", { name: /^Parts/ });
  await parts.getByRole("option", { name: /^Short text/ }).press("Enter");
  await expect(parts.getByRole("textbox")).toBeFocused(); // or it takes the keyboard from the X, which is no longer red then
  for (let i = 0; i < 2; i++) await parts.getByRole("button", { name: /^Remove block/ }).press("Enter");
  await expect(parts.getByRole("option").first()).toBeFocused();
});
