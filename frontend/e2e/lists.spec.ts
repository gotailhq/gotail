import type { Page } from "@playwright/test";
import { expect, holdAnswers, PNG, test, WIDE } from "./site";

test("a list goes back when its last page is emptied", async ({ page, cms, request }) => {
  for (let { total } = await cms.send("GET", "/documents"); total < 21; total++) {
    const file = { name: `file-${total}.txt`, mimeType: "text/plain", buffer: Buffer.from(`text ${total}`) };
    await expect(await request.post("api/documents/upload", { multipart: { file } })).toBeOK();
  }
  await page.goto("./documents");
  const remove = page.getByRole("table", { name: "Documents" }).getByRole("button", { name: "Delete" });
  await expect(remove).toHaveCount(20);
  await page.getByRole("button", { name: "2", exact: true }).click();
  await expect(remove).toHaveCount(1);
  await remove.click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(remove).toHaveCount(20);
});

test("several files are uploaded at once, and a refused one says why", async ({ page }) => {
  const image = (name: string, buffer = PNG) => ({ name, mimeType: "image/png", buffer });
  await page.goto("./media");
  await page.getByLabel("choose files").setInputFiles([image("harbour.png"), image("notes.png", Buffer.from("notes")), image("port.at.night.png")]);
  await expect(page.getByText("2 images uploaded")).toBeVisible();
  for (const title of ["harbour", "port.at.night"]) await expect(page.getByRole("list", { name: "Images" }).getByRole("link", { name: title, exact: true })).toBeVisible();
  const refused = page.getByRole("list", { name: "Uploads" }).getByRole("listitem");
  await expect(refused).toHaveCount(1);
  await expect(refused).toContainText("notes.png");
  await expect(refused).toContainText("This is not a JPEG, PNG, GIF, WebP or SVG image.");
  await refused.getByRole("button", { name: "Dismiss notes.png" }).click();
  await expect(refused).toHaveCount(0);
});

test("a reload asks first while files are uploading, also from another screen, where the uploads go on", async ({ page }) => {
  await page.goto("./media");
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await page.getByLabel("choose files").setInputFiles(["harbour.png", "quay.png"].map((name) => ({ name, mimeType: "image/png", buffer: PNG })));
  await expect(page.getByRole("list", { name: "Uploads" }).getByRole("listitem")).toHaveCount(2);
  for (const screen of ["Images", "Documents"]) {
    await page.getByRole("link", { name: screen, exact: true }).click();
    await expect(page.getByRole("heading", { name: screen, exact: true })).toBeVisible();
    const asked = page.waitForEvent("dialog");
    await page.evaluate(() => void setTimeout(() => location.reload()));
    await (await asked).dismiss();
  }
  release();
  await expect(page.getByText("2 images uploaded")).toBeVisible();
  await page.reload(); // without a question
  await expect(page.getByRole("heading", { name: "Documents", exact: true })).toBeVisible();
});

test("images are shown as a grid or a list, and the choice stays", async ({ page, request }) => {
  await expect(await request.post("api/media/upload", { multipart: { file: { name: "quay.png", mimeType: "image/png", buffer: PNG } } })).toBeOK();
  await page.goto("./media");
  const card = page.getByRole("list", { name: "Images" }).getByRole("listitem").filter({ hasText: "quay" }).first();
  await expect(card).toContainText("No alt text");
  await page.getByRole("button", { name: "List", exact: true }).click();
  const alt = page.getByRole("textbox", { name: "Alt text for quay" }).first();
  await alt.fill("The quay at night");
  await alt.blur();
  await expect(page.getByText("Alt text saved")).toBeVisible();
  await page.reload();
  await expect(alt).toHaveValue("The quay at night");
  await page.getByRole("button", { name: "Grid", exact: true }).click();
  await expect(card).toContainText("1×1");
});

test("the buttons of an image are a menu where its card is narrow, and no word wraps", async ({ page, cms }) => {
  const path = await cms.image("crane.png", WIDE);
  await page.goto("./media");
  const card = page.getByRole("list", { name: "Images" }).getByRole("listitem");
  const [menu, pencil, item] = [card.getByRole("button", { name: "Actions: crane" }), card.getByRole("link", { name: "Edit crane" }), (name: string) => page.getByRole("menuitem", { name })];
  for (const width of [1280, 1024, 390, 360, 320]) {
    await page.setViewportSize({ width, height: 800 });
    await expect(menu).toBeVisible({ visible: width < 1280 });
    await expect(pencil).toBeVisible({ visible: width === 1280 });
    expect((await card.getByText("No alt text").boundingBox())!.height).toBeLessThan(20);
  }

  await menu.press("Enter");
  const tab = page.waitForEvent("popup");
  await item("Open in a new tab").click();
  expect((await tab).url()).toMatch(/\/crane\.png$/);
  await menu.click();
  await item("Edit").click();
  await expect(page).toHaveURL(new RegExp(`${path}$`));
  await page.goBack();

  const question = page.getByRole("alertdialog", { name: "Delete “crane.png”?" });
  for (const answer of ["Cancel", "Delete"]) {
    await menu.press("Enter");
    await item("Delete").press("Enter");
    await question.getByRole("button", { name: answer }).click();
    if (answer === "Cancel") await expect(menu).toBeFocused();
  }
  await expect(page.getByText("Image deleted")).toBeVisible();
  await expect(card).toHaveCount(0);
});

test("an alt text in the list of images is not lost when somebody leaves, reloads or has been signed out", async ({ page, cms, context }) => {
  const path = await cms.image();
  const go = (name: string) => page.getByRole("link", { name, exact: true }).click();
  const question = page.getByRole("alertdialog", { name: "Unsaved changes" });
  await page.goto("./documents");
  await go("Images");
  await page.getByRole("button", { name: "List", exact: true }).click();
  const alt = page.getByRole("textbox", { name: "Alt text for quay" });
  await alt.fill("The quay at night");
  const asked = page.waitForEvent("dialog");
  await page.evaluate(() => void setTimeout(() => location.reload()));
  await (await asked).dismiss();
  await page.route("**/api/media/*", (route) => route.abort());
  await go("Documents");
  await question.getByRole("button", { name: "Keep editing" }).click();
  await page.unroute("**/api/media/*");
  await expect(alt).toBeFocused();
  await page.goBack();
  await expect(page).toHaveURL(/documents$/);
  expect(await cms.field(path, "alt_text")).toBe("The quay at night");

  await go("Images");
  await alt.fill("The quay at dawn");
  await context.clearCookies();
  await go("Documents");
  const signIn = page.getByRole("dialog", { name: "You have been signed out" });
  await signIn.getByRole("textbox", { name: /^Password/ }).fill("secret123");
  await signIn.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByText("You are signed in again. Your edits are not saved yet")).toBeVisible();
  await expect(question).toHaveCount(0);
  await expect(alt).toBeFocused();
  await go("Documents");
  await expect(page).toHaveURL(/documents$/);
  expect(await cms.field(path, "alt_text")).toBe("The quay at dawn");
});

test("on a slow connection nobody is asked about an alt text that is just being saved", async ({ page, cms }) => {
  const path = await cms.image();
  await page.goto("./documents");
  await page.getByRole("link", { name: "Images", exact: true }).click();
  await page.getByRole("button", { name: "List", exact: true }).click();
  await page.getByRole("textbox", { name: "Alt text for quay" }).fill("The quay at night");
  await page.route("**/admin/api/**", async (route) => {
    await new Promise((done) => setTimeout(done, 600));
    await route.continue();
  });
  const wasAsked = await page.evaluateHandle(() => {
    const seen = { question: false };
    new MutationObserver(() => void (seen.question ||= document.body.innerText.includes("Unsaved changes"))).observe(document.body, { childList: true, subtree: true });
    return seen;
  });
  await page.getByRole("link", { name: "Documents", exact: true }).click();
  await expect(page).toHaveURL(/documents$/);
  await expect(page.getByText("Alt text saved")).toBeVisible();
  expect(await wasAsked.evaluate((seen) => seen.question)).toBe(false);
  expect(await cms.field(path, "alt_text")).toBe("The quay at night");
});

test("an image is beside its form, as the preview of a page is, and above it on a phone", async ({ page, cms }) => {
  await page.goto(`.${await cms.image()}`);
  const title = page.getByRole("textbox", { name: "Title" });
  const picture = page.locator("#admin-main img").first();
  await expect(title).toBeVisible();
  const [form, shown] = [(await title.boundingBox())!, (await picture.boundingBox())!];
  expect(shown.x).toBeGreaterThan(form.x + form.width);
  await page.setViewportSize({ width: 390, height: 800 });
  expect((await picture.boundingBox())!.y).toBeLessThan((await title.boundingBox())!.y);
});

test("a search that finds nothing keeps its box", async ({ page, cms }) => {
  await cms.snippet("movies", { Name: "Alien" });
  await page.goto("./snippets/movies");
  const box = page.getByRole("searchbox");
  await box.fill("zzz");
  await expect(page.getByText("No match for “zzz”")).toBeVisible();
  await expect(box).toBeFocused();
  await expect(box).toHaveValue("zzz");
});

for (const [path, what] of [["snippets/movies", "movies"], ["media", "images"], ["documents", "documents"], ["pages", "pages"]] as const) {
  test(`${what} are missing only when there are none, and not while a search is being typed again after a reload`, async ({ page, cms, request }) => {
    await cms.page({ title: "Quay" });
    await cms.snippet("movies", { Name: "Quay" });
    await cms.image("quay.png");
    await expect(await request.post("api/documents/upload", { multipart: { file: { name: "quay.txt", mimeType: "text/plain", buffer: Buffer.from("Quay") } } })).toBeOK();
    await page.goto(`./${path}?q=zzz`);
    await expect(page.getByText("“zzz”")).toBeVisible();
    const go = await holdAnswers(page);
    const box = page.getByRole("searchbox");
    await box.fill("");
    await expect(page).not.toHaveURL(/q=/);
    await expect(page.getByText(`No ${what} yet`)).toHaveCount(0);
    await page.keyboard.type("quay");
    go();
    await expect(box).toHaveValue("quay");
    await expect(page.getByRole("link", { name: /quay/i }).first()).toBeVisible();
  });
}

test("deleting several pages asks first", async ({ page, cms }) => {
  const paths = [await cms.page({ title: "Doomed one" }), await cms.page({ title: "Doomed two" })];
  await page.goto("./pages?q=doomed");
  for (const path of paths) {
    await page.getByRole("checkbox", { name: `Select ${await cms.field(path, "title")}`, exact: true }).check({ force: true });
  }
  await page.getByRole("button", { name: "Delete" }).click();
  const question = page.getByRole("alertdialog", { name: "Delete 2 pages?" });
  await expect(question).toBeVisible();
  await question.getByRole("button", { name: "Cancel" }).click();
  await expect(question).toBeHidden();
  for (const path of paths) await cms.send("GET", path);
});

for (const width of [360, 768, 1024]) {
  test(`no list is cut off on a screen of ${width} pixels`, async ({ page, cms }) => {
    await page.setViewportSize({ width, height: 800 });
    await cms.page({ title: "The keeper of the north pier light has retired" });
    await cms.snippet("movies", { Name: "The Umbrellas of Cherbourg" });
    await cms.send("POST", "/users", { email: `somebody.with-a-long-name.${width}@example.com`, password: "secret123", role: "viewer", is_active: "1" });
    await cms.send("DELETE", await cms.page({ title: "The keeper of the south pier light has retired, too" }));
    await cms.image("IMG_20260814_183012.png");
    await cms.image("Promenade.png");
    await page.goto("./media");
    await page.getByRole("button", { name: "List", exact: true }).click();
    const name = page.getByRole("rowheader").getByRole("link", { name: "Promenade" });
    expect((await name.boundingBox())!.height).toBeLessThan(30); // in one line
    for (const path of ["", "trash", "media", "pages", "snippets", "snippets/movies", "users", "settings/groups", "settings/sites", "audit"]) {
      await page.goto(`./${path}`);
      await expect(page.locator("tbody tr").first(), path).toBeVisible();
      await expect(page.locator("table[aria-busy=true]"), path).toHaveCount(0);
      const cut = await page.locator(".table__scroll-container").evaluateAll((all) => all.map((el) => el.scrollWidth - el.clientWidth));
      expect(Math.max(...cut), path).toBe(0);
    }
  });
}

// outside has the texts with this word that lie on the buttons of their row, or reach out of their question or the window.
const outside = (page: Page, word: string) =>
  page.evaluate((word) => {
    const found: string[] = [];
    const texts = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while (texts.nextNode()) {
      const el = texts.currentNode.parentElement!;
      if (!texts.currentNode.textContent!.includes(word) || el.closest("script, .sr-only") || getComputedStyle(el).textOverflow === "ellipsis") continue;
      const range = document.createRange();
      range.selectNodeContents(texts.currentNode);
      const text = range.getBoundingClientRect();
      const box = (el.closest("[role=alertdialog], tr") ?? document.documentElement).getBoundingClientRect();
      const buttons = el.closest("tr")?.querySelector(".item-buttons")?.getBoundingClientRect();
      if (text.right > (buttons && text.top < buttons.bottom ? buttons.left : box.right)) found.push(el.outerHTML);
    }
    return found;
  }, word);

for (const width of [320, 1280]) {
  test(`a name without a space stays in its row, its question and its page, ${width} pixels wide`, async ({ page, cms, request }) => {
    const word = "Haushaltssatzung_2027_Entwurf_Stand_2026-12-28_final_v3_ueberarbeitet_nach_der_Sitzung_des_Finanzausschusses_am_ersten_Dezember";
    await page.setViewportSize({ width, height: 800 });
    await expect(await request.post("api/documents/upload", { multipart: { file: { name: `${word}.pdf`, mimeType: "application/pdf", buffer: Buffer.from("%PDF") } } })).toBeOK();
    await cms.image(`${word}.png`);
    await cms.snippet("authors", { Name: word });
    const { id } = await cms.send("POST", "/redirects", { site: "1", old_path: `/archiv/${word}.html`, url: `/${word}` });
    const long = await cms.page({ title: word });
    await page.goto("./media");
    await page.getByRole("button", { name: "List", exact: true }).click();
    for (const path of ["media", "documents", "snippets/authors", "settings/redirects", "pages", `settings/redirects/${id}`, `.${long}`, `.${long}/revisions`]) {
      await page.goto(`./${path}`);
      await expect(page.locator("main").getByText(word).last(), path).toBeVisible();
      expect(await outside(page, word), path).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(width);
      const remove = page.getByRole("table").getByRole("button", { name: /^Delete/ });
      if ((await remove.count()) === 0) continue;
      await remove.click();
      await expect(page.getByRole("alertdialog").getByRole("button", { name: "Cancel" })).toBeVisible();
      expect(await outside(page, word), `the question in ${path}`).toEqual([]);
    }
  });
}

test("a label of a page does not break into two lines", async ({ page, cms }) => {
  await page.setViewportSize({ width: 1024, height: 800 });
  const title = "The keeper of the north pier light has retired after forty-one years, and nobody knows yet who will follow him or when that will be";
  await cms.page({ title: "Short" }, "2");
  const path = await cms.page({ title, slug: "the-keeper-of-the-north-pier-light-has-retired-after-forty-one-years" }, "2");
  await cms.send("POST", `${path}/publish`);
  await cms.send("PUT", path, { title, slug: "keeper", headline: "New", body: "<p>Text</p>", rating: "3", price: "1" });
  await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });
  await page.goto("./pages?section=2");
  await expect(page.locator(".chip")).toHaveCount(3);
  const heights = await page.locator(".chip").evaluateAll((all) => all.map((chip) => (chip as HTMLElement).offsetHeight));
  expect(new Set(heights).size).toBe(1);
  expect(await page.locator(".table__scroll-container").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
});

test("on a phone the pager of a long list is not wider than the screen", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.route("**/admin/api/pages?*", async (route) => {
    const answer = await route.fetch();
    await route.fulfill({ json: { ...(await answer.json()), total: 400 } });
  });
  await page.goto("./pages");
  const numbers = page.getByRole("navigation", { name: "pagination" }).getByRole("button", { name: /^\d+$/ });
  await expect(numbers).toHaveText(["1", "2", "3", "20"]);
  await page.goto("./pages?page=7");
  await expect(numbers).toHaveText(["1", "7", "20"]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  await page.setViewportSize({ width: 1000, height: 800 });
  await expect(numbers).toHaveText(["1", "5", "6", "7", "8", "9", "20"]);
});

test("on a phone every value of a list has its label", async ({ page, cms }) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await cms.page({ title: "Labelled" });
  await page.goto("./pages?q=labelled");
  const values = page.getByRole("row").filter({ hasText: "Labelled" }).locator("td[data-label]");
  await expect(values.first()).toBeVisible();
  const labels = await values.evaluateAll((all) => all.map((td) => `${getComputedStyle(td, "::before").content} ${td.textContent}`));
  expect(labels).toEqual(['"Type" Article', expect.stringMatching(/^"Changed" just now/), '"Status" Draft']);
});

test("the list of pages and the history of one say how long ago it was changed, also when they have been open for hours", async ({ page, cms }) => {
  await page.clock.install();
  const path = await cms.page({ title: "Quay" });
  await page.goto("./pages?show=changed");
  const changed = page.getByRole("row").filter({ hasText: "Quay" }).locator("[data-label=Changed]");
  await expect(changed).toContainText("just now");
  await page.clock.fastForward("03:00:00");
  await expect(changed).toContainText("3 hours ago");
  await page.goto(`.${path}/revisions`);
  await expect(page.getByText(/^#\d+ · .* · 3 hours ago$/)).not.toHaveCount(0);
  await page.clock.fastForward("02:00:00");
  await expect(page.getByText(/^#\d+ · .* · 5 hours ago$/)).not.toHaveCount(0);
});

test.describe("several sites", () => {
  test.use({ siteFlags: ["-base-url", "http://localhost"] });

  test("the search has a choice of the site as soon as there are two of them", async ({ page, cms }) => {
    await cms.page({ title: "Tickets for the ferry" }, "2");
    const other = await cms.page({ title: "Festival" }, "1");
    await cms.page({ title: "Tickets for the festival" }, other.split("/").at(-1));
    await page.goto("./settings/sites/new");
    const box = page.getByRole("dialog", { name: "Search" });
    const search = async () => {
      await page.getByRole("button", { name: /^Search/ }).click();
      await box.getByRole("searchbox").fill("tickets");
      await expect(box.getByRole("option")).toHaveCount(2);
    };
    const noChoice = async () => {
      await search();
      await expect(box.getByRole("button", { name: /Site/ })).toHaveCount(0);
      await box.getByRole("button", { name: "Close search" }).click();
      await expect(box).toHaveCount(0);
    };
    await noChoice();

    // Another name for the same pages is no other site.
    await page.getByRole("textbox", { name: "Hostname" }).fill("www.localhost");
    await page.getByRole("button", { name: "Create site" }).click();
    await expect(page.getByText("Site saved")).toBeVisible();
    await noChoice();

    await page.goto("./settings/sites/new");
    await page.getByRole("textbox", { name: "Hostname" }).fill("festival.localhost");
    await page.getByRole("textbox", { name: "Site name" }).fill("Festival");
    await page.getByRole("button", { name: /Change page|Choose page/ }).click();
    const chooser = page.getByRole("dialog", { name: /page/i });
    await chooser.getByText("Festival", { exact: true }).click();
    await chooser.getByRole("button", { name: /Select page|Change page/ }).click();
    await page.getByRole("button", { name: "Create site" }).click();
    await expect(page.getByText("Site saved")).toBeVisible();
    await search();
    await box.getByRole("button", { name: /Site/ }).click();
    await page.getByRole("option", { name: "Festival", exact: true }).click();
    await expect(box.getByRole("option")).toHaveText([/Tickets for the festival.*Festival/]);
    await page.keyboard.press("Enter");
    await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue("Tickets for the festival");
  });
});
