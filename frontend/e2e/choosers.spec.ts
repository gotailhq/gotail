import { devices } from "@playwright/test";
import { expect, parts, PNG, saveDraft, saveKey, test, WIDE, type CMS } from "./site";

const count = async (cms: CMS, table: string, q: string) => (await cms.send("GET", `/snippets/${table}?q=${q}`)).total;

test("a snippet made two choosers deep is the one that is saved", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "movies", snippet_id: 0 } }) })}`);
  const dialog = page.getByRole("dialog").last();
  const add = dialog.getByRole("button", { name: "New entry" });
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await add.click();
  await dialog.getByLabel("Name").fill("Outer movie");
  await dialog.getByRole("button", { name: "Choose snippet" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(2);
  await add.click();
  await dialog.getByLabel("Name").fill("Inner author");
  await dialog.getByRole("button", { name: "Save and select" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(1);
  await expect(dialog.getByText("Inner author", { exact: true })).toBeVisible();
  expect([await count(cms, "authors", "Inner"), await count(cms, "movies", "Outer")]).toEqual([1, 0]);
});

test("a snippet made in a chooser is chosen, and does not send the form behind it", async ({ page, cms }) => {
  for (let i = 0; i < 21; i++) await cms.snippet("authors", { Name: `Before her ${i}` }); // so that she is not on the first page
  await page.goto("./snippets/movies/new");
  const dialog = page.getByRole("dialog");
  await page.getByLabel("Name").fill("Half done");
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await expect(page.getByRole("dialog", { name: "Choose from authors" })).toBeVisible();
  await dialog.getByRole("searchbox", { name: "Search authors" }).fill("Ann");
  await expect(dialog.getByText("No authors match “Ann”.")).toBeVisible();
  await dialog.getByRole("button", { name: "New entry" }).click();
  await expect(page.getByRole("dialog", { name: "New entry in Authors" })).toBeVisible();
  await expect(dialog.getByLabel("Name")).toHaveValue("Ann"); // as it was typed into the search
  await page.keyboard.type("a");
  await dialog.getByRole("button", { name: "Save and select" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Anna", { exact: true })).toBeVisible();
  await expect(page.getByLabel("Name")).toHaveValue("Half done");
  expect(await count(cms, "movies", "Half")).toBe(0);
});

test("a click beside a chooser leaves what was typed in it, and Escape asks first", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: 0 } }) })}`);
  const [dialog, question] = [page.getByRole("dialog"), page.getByRole("alertdialog", { name: "Discard what you have typed?" })];
  const beside = () => page.mouse.click(5, 5);
  await page.getByRole("button", { name: "Choose snippet" }).click();
  const [add, back] = [dialog.getByRole("button", { name: "New entry" }), dialog.getByRole("button", { name: "Back" })];
  await add.click();
  const name = dialog.getByLabel("Name");
  await name.pressSequentially("Ines Mor");
  await beside();
  await page.waitForTimeout(300);
  await expect(name).toHaveValue("Ines Mor");
  await name.press("Escape");
  await question.getByRole("button", { name: "Cancel" }).click();
  await expect(question).toHaveCount(0);
  await expect(name).toHaveValue("Ines Mor");
  await back.click();
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(add).toBeFocused();
  await add.click();
  await expect(name).toHaveValue("");
  await back.click(); // with nothing to ask about
  await add.click();
  await name.fill("Ines");
  await name.press("Escape");
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toHaveCount(0);

  // With nothing typed there both close it at once.
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await add.click();
  await expect(name).toHaveValue("");
  await beside();
  await expect(dialog).toHaveCount(0);
});

test("Ctrl+S in the form of a new entry saves the entry, and not the page below it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await page.getByLabel("Headline").fill("Half done");
  const authors = page.getByRole("group", { name: "Authors", exact: true });
  await authors.getByRole("button", { name: "Add authors" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "New entry" }).click();
  await page.getByRole("dialog").getByLabel("Name").fill("Ines Mor");
  await saveKey(page);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(authors.getByRole("link", { name: "Ines Mor" })).toBeVisible();
  expect(await count(cms, "authors", "Ines")).toBe(1);
  expect(await cms.field(path, "headline")).toBe("Old");
  await saveDraft(page);
  expect(await cms.field(path, "headline")).toBe("Half done");
});

test("Ctrl+S saves a new entry also from the button of its dialog, and after something was chosen in it", async ({ page, cms }) => {
  await cms.snippet("authors", { Name: "Ada" });
  const path = await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "movies", snippet_id: 0 } }) });
  await page.goto(`.${path}`);
  await page.getByLabel("Headline").fill("Half done");
  const dialog = page.getByRole("dialog").last();
  await page.getByRole("button", { name: "Add authors" }).click();
  await dialog.getByRole("button", { name: "New entry" }).click();
  await dialog.getByLabel("Name").fill("Ines Mor");
  await dialog.getByRole("button", { name: "Save and add" }).focus();
  await saveKey(page);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Ines Mor" })).toBeVisible();

  await page.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("button", { name: "New entry" }).click();
  await dialog.getByLabel("Name").fill("Mirror");
  await dialog.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("option", { name: "Ada" }).dblclick();
  await expect(page.getByRole("dialog")).toHaveCount(1);
  await saveKey(page);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByText("Mirror", { exact: true })).toBeVisible();
  expect([await count(cms, "authors", "Ines"), await count(cms, "movies", "Mirror"), await cms.field(path, "headline")]).toEqual([1, 1, "Old"]);
});

test("Back asks before the words in a dialog are lost, and not after they were discarded", async ({ page, cms }) => {
  await cms.page({ title: "The first ferry" }, "2");
  await page.goto("./pages?section=2");
  await page.getByRole("link", { name: "The first ferry", exact: true }).click();
  const [dialog, question] = [page.getByRole("dialog"), page.getByRole("alertdialog", { name: "Unsaved changes" })];
  await page.getByRole("button", { name: "Add authors" }).click();
  await dialog.getByRole("button", { name: "New entry" }).click();
  await dialog.getByLabel("Name").fill("Ines Mor");
  await page.goBack(); // on a phone the usual way to close something
  await question.getByRole("button", { name: "Keep editing" }).click();
  await expect(question).toHaveCount(0);
  await expect(dialog.getByLabel("Name")).toHaveValue("Ines Mor");

  await dialog.getByLabel("Name").press("Escape");
  await page.getByRole("alertdialog", { name: "Discard what you have typed?" }).getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toHaveCount(0);
  await page.goBack();
  await expect(page).toHaveURL(/pages\?section=2$/);
  await expect(question).toHaveCount(0);
});

test("what was pasted or chosen in the form of a new entry is not lost without a question either", async ({ page, cms }) => {
  await cms.snippet("authors", { Name: "Ines Mor" });
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "movies", snippet_id: 0 } }) })}`);
  const [dialog, question] = [page.getByRole("dialog").last(), page.getByRole("alertdialog", { name: "Discard what you have typed?" })];
  await page.getByRole("button", { name: "Add authors" }).click();
  await dialog.getByRole("button", { name: "New entry" }).click();
  const bio = dialog.getByRole("textbox", { name: "Bio" });
  await bio.click();
  await bio.evaluate((el) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData("text/plain", "She lives by the harbour.");
    el.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
  });
  await expect(bio).toHaveText("She lives by the harbour.");
  await page.keyboard.press("Escape");
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await page.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("button", { name: "New entry" }).click();
  await dialog.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("option", { name: "Ines Mor" }).dblclick();
  await expect(page.getByRole("dialog")).toHaveCount(1);
  await dialog.getByRole("button", { name: "Back" }).click();
  await question.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog.getByText("Ines Mor", { exact: true })).toBeVisible();
});

test("the dialog for images asks before it closes only when words were typed", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const [dialog, question] = [page.getByRole("dialog", { name: "Choose image" }), page.getByRole("alertdialog", { name: "Discard what you have typed?" })];
  const open = async (name: string) => {
    await page.getByRole("button", { name: "Choose image" }).first().click();
    await dialog.getByLabel("choose a file").setInputFiles({ name, mimeType: "image/png", buffer: PNG });
  };
  await open("quay.png");
  await expect(dialog.getByLabel("Title")).toHaveValue("quay");
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);

  await open("quay.png");
  const alt = dialog.getByLabel("Alt text");
  await alt.fill("The quay");
  await page.keyboard.press("Escape");
  await question.getByRole("button", { name: "Cancel" }).click();
  await expect(question).toHaveCount(0);
  await expect(alt).toHaveValue("The quay");
  await alt.fill("");
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
});

test("whoever takes another image is asked about the words for a file that is not uploaded yet", async ({ page, cms }) => {
  await cms.image("quay.png");
  await page.goto(`.${await cms.page()}`);
  const [dialog, question] = [page.getByRole("dialog", { name: "Choose image" }), page.getByRole("alertdialog", { name: "Discard what you have typed?" })];
  await page.getByRole("button", { name: "Choose image" }).first().click();
  await dialog.getByLabel("choose a file").setInputFiles({ name: "crane.png", mimeType: "image/png", buffer: PNG });
  await dialog.getByLabel("Alt text").fill("The crane at the quay");
  for (const take of [() => dialog.getByRole("option", { name: /quay/ }).dblclick(), () => dialog.getByRole("button", { name: "Select image" }).click()]) {
    await take();
    await question.getByRole("button", { name: "Cancel" }).click();
    await expect(question).toHaveCount(0);
    await expect(dialog.getByLabel("Alt text")).toHaveValue("The crane at the quay");
  }
  await dialog.getByRole("button", { name: "Select image" }).click();
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("quay.png", { exact: true })).toBeVisible();
});

test("a field says that its image was deleted", async ({ page, cms }) => {
  const image = await cms.image();
  const path = await cms.page({ cover: image.split("/").pop() });
  await cms.send("DELETE", image);
  await page.goto(`.${path}`);
  await expect(page.getByText("This image was deleted")).toBeVisible();
});

test("cancelling a chooser keeps the choice", async ({ page, cms }) => {
  const id = Number((await cms.snippet("authors", { Name: "Kept" })).split("/").pop());
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: id } }) })}`);
  await page.getByRole("button", { name: "Change snippet" }).click();
  const dialog = page.getByRole("dialog", { name: "Choose snippet" });
  await dialog.getByRole("button", { name: "Authors" }).click();
  await page.getByRole("option", { name: "Movies" }).click();
  await expect(dialog.getByRole("button", { name: "Movies" })).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Kept", { exact: true })).toBeVisible();
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeHidden();
});

for (const width of [1280, 320])
  test(`a dialog to choose from only scrolls when it has to, and its buttons are in one line, ${width} pixels wide`, async ({ page, cms }) => {
    await page.setViewportSize({ width, height: 900 });
    await cms.snippet("authors", { Name: "Ada" });
    await cms.image("quay.png", WIDE);
    await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: 0 } }) })}`);
    const dialog = page.getByRole("dialog");
    for (const [what, row] of [["snippet", "option"], ["image", "option"], ["page", "row"]] as const) {
      await page.getByRole("button", { name: `Choose ${what}` }).first().click();
      await expect(dialog.getByRole(row).first()).toBeVisible();
      const tooLarge = await dialog.evaluate((d) =>
        [...d.querySelectorAll("*")].filter((el) => /auto|scroll/.test(getComputedStyle(el).overflow) && (el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight)).map((el) => el.className),
      );
      expect(tooLarge, what).toEqual([]);
      const tops = await dialog.locator(".modal__footer").getByRole("button").evaluateAll((all) => all.map((b) => Math.round(b.getBoundingClientRect().top + b.clientHeight / 2)));
      expect(new Set(tops).size, what).toBe(1);
      await dialog.getByRole("button", { name: "Cancel" }).click();
      await expect(dialog).toHaveCount(0);
    }
  });

test("of many only the list scrolls, also in a low window, and pictures keep their size", async ({ page, cms }) => {
  await page.setViewportSize({ width: 1000, height: 560 });
  for (let i = 0; i < 21; i++) await Promise.all([cms.snippet("authors", { Name: `Author ${i}` }), cms.image(`quay-${i}.png`, WIDE)]);
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: 0 } }) })}`);
  const dialog = page.getByRole("dialog");
  for (const [what, height] of [["snippet", 38], ["image", 150]] as const) {
    await page.getByRole("button", { name: `Choose ${what}` }).first().click();
    await expect(dialog.getByRole("option")).toHaveCount(20);
    expect(await dialog.getByRole("option").first().evaluate((el) => (el as HTMLElement).offsetHeight), what).toBeGreaterThanOrEqual(height); // without the scale that the dialog has while it opens
    const scrolling = await dialog.evaluate((d) =>
      [...d.querySelectorAll("*")].filter((el) => /auto|scroll/.test(getComputedStyle(el).overflowY) && el.scrollHeight > el.clientHeight).map((el) => el.getAttribute("role")),
    );
    expect(scrolling, what).toEqual(["listbox"]);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toHaveCount(0);
  }
});

test("on a phone a long name stays on one line, and what is chosen can be opened", async ({ page, cms }) => {
  const id = Number((await cms.snippet("authors", { Name: "Wilhelmina Vandenberg" })).split("/").pop());
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: id } }) })}`);
  const name = page.getByText("Wilhelmina Vandenberg", { exact: true });
  await expect(name).toBeVisible();
  expect(await name.evaluate((e) => e.clientHeight / parseFloat(getComputedStyle(e).lineHeight))).toBe(1);
  await expect(page.getByRole("button", { name: "Change snippet" })).toBeVisible();
  const [tab] = await Promise.all([page.waitForEvent("popup"), page.getByRole("link", { name: "View snippet in a new tab" }).click()]);
  await expect(tab.getByLabel("Name")).toHaveValue("Wilhelmina Vandenberg");
});

test("the images to choose from are a grid, and the keyboard alone finds and takes one", async ({ page, cms }) => {
  for (const name of ["anchor", "beach", "crane", "dock", "eel", "ferry"]) await cms.image(`${name}.png`, WIDE);
  await page.goto(`.${await cms.page()}`);
  const dialog = page.getByRole("dialog", { name: "Choose image" });
  await page.getByRole("button", { name: "Choose image" }).press("Enter");
  const image = (name: string) => dialog.getByRole("option", { name });
  await expect(image("anchor")).toBeVisible();
  await expect(async () => { // the dialog grows while it opens
    const [first, second, below] = await Promise.all([0, 1, 4].map(async (i) => (await dialog.getByRole("option").nth(i).boundingBox())!));
    expect([second.y, below.x].map(Math.round)).toEqual([first.y, first.x].map(Math.round));
  }).toPass({ timeout: 5000 });

  // The newest comes first: ferry, eel, dock, crane, and below them beach and anchor.
  await expect(dialog.getByRole("searchbox")).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(image("ferry")).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowDown");
  await expect(image("anchor")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("anchor.png", { exact: true })).toBeVisible();

  // One can type at once.
  await page.getByRole("button", { name: "Change image" }).press("Enter");
  await expect(dialog.getByRole("searchbox")).toBeFocused();
  await page.keyboard.type("dock");
  await expect(dialog.getByRole("option")).toHaveCount(1);
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("dock.png", { exact: true })).toBeVisible();
});

test("a double click takes an image, and an entry of a list", async ({ page, cms }) => {
  await cms.image("quay.png", WIDE);
  await cms.image("lighthouse.png", WIDE);
  await cms.snippet("authors", { Name: "Ada" });
  await page.goto(`.${await cms.page({ parts: parts({ type: "any_snippet", value: { snippet_type: "authors", snippet_id: 0 } }) })}`);
  const dialog = page.getByRole("dialog");
  await page.getByRole("button", { name: "Choose image" }).click();
  await dialog.getByRole("option", { name: "quay" }).dblclick({ position: { x: 30, y: 20 } }); // on the picture
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("quay.png", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Choose snippet" }).click();
  await dialog.getByRole("option", { name: "Ada" }).dblclick({ position: { x: 4, y: 4 } });
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Ada", { exact: true })).toBeVisible();
});

test("on a phone the dialog does not speak of dragging, and does not call the keys", async ({ browser, admin, baseURL, cms }) => {
  await cms.image("quay.png", WIDE);
  const context = await browser.newContext({ ...devices["Pixel 7"], storageState: admin, baseURL });
  const page = await context.newPage();
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("button", { name: "Choose image" }).tap();
  const dialog = page.getByRole("dialog", { name: "Choose image" });
  await expect(dialog.getByRole("option", { name: "quay" })).toBeVisible();
  await expect(dialog.getByText("Drag an image here, or")).toBeHidden();
  await page.waitForTimeout(100);
  await expect(dialog.getByRole("searchbox")).not.toBeFocused();
  await dialog.getByRole("option", { name: "quay" }).tap();
  await dialog.getByRole("button", { name: "Select image" }).tap();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("quay.png", { exact: true })).toBeVisible();
  await page.goto("./media");
  await expect(page.getByText("choose files")).toBeVisible();
  await expect(page.getByText("Drag images here, or")).toBeHidden();
  await context.close();
});
