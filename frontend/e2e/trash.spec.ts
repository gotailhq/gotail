import { expect, test, type CMS } from "./site";

const idOf = (path: string) => Number(path.split("/").at(-1));

const trashed = async (cms: CMS) => (await cms.send("GET", "/trash")).rows.map((row: { title: string }) => row.title);

test("a deleted page comes back with Undo, together with the pages below it", async ({ page, cms }) => {
  const section = await cms.page({ title: "Harbour" }, "2");
  const below = await cms.page({ title: "Lighthouse" }, String(idOf(section)));
  await cms.send("POST", `${section}/publish`);
  await page.goto(`.${section}`);
  await page.getByRole("button", { name: "Delete" }).click();
  const question = page.getByRole("alertdialog", { name: "Delete “Harbour” and everything below it?" });
  await expect(question).toHaveAccessibleDescription("You can restore it all from the trash bin.");
  await question.getByRole("button", { name: "Delete page" }).click();
  await expect(page).toHaveURL(/pages\?section=2$/);
  await expect(page.getByText("0 pages")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Harbour", exact: true })).toHaveCount(0);

  await page.getByText("Undo", { exact: true }).click(); // and not the one of the editor, which has only an icon
  await expect(page.getByText("It is back")).toBeVisible();
  await expect(page.getByRole("row").filter({ hasText: "Harbour" })).toContainText("Published");
  expect(await cms.field(below, "title")).toBe("Lighthouse");
  expect(await trashed(cms)).toEqual([]);
});

test("an image in the trash cannot be seen any more, and is at its address again when it is restored", async ({ page, cms, request, site }) => {
  const path = await cms.image("quay.png");
  const file = site.url + (await cms.send("GET", path)).image.file_url;
  await page.goto("./media");
  const card = page.getByRole("list", { name: "Images" }).getByRole("listitem").filter({ hasText: "quay" });
  await card.hover();
  await card.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(card).toHaveCount(0);
  expect((await request.get(file)).status()).toBe(404);

  await page.getByRole("link", { name: "Trash bin" }).click();
  await expect(page).toHaveURL(/trash\?kind=image$/);
  await expect(page.getByRole("row").filter({ hasText: "quay.png" })).toContainText("30 days");
  await page.getByRole("button", { name: "Restore quay.png" }).click();
  await expect(page.getByText("Image restored")).toBeVisible();
  await expect(page.getByText("The trash bin is empty")).toBeVisible();
  expect((await request.get(file)).status()).toBe(200);
  await page.getByRole("button", { name: "Open", exact: true }).click();
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue("quay.png");
});

test("a redirect to a deleted page stays in the list, and says why it leads nowhere", async ({ page, cms }) => {
  const path = await cms.page({ title: "Harbour", slug: "harbour" }, "2");
  await cms.send("POST", `${path}/publish`);
  await cms.send("POST", "/redirects", { site: "1", old_path: "/port", page: String(idOf(path)) });
  const { trashed: entry } = await cms.send("DELETE", path);
  await page.goto("./settings/redirects");
  await expect(page.getByRole("row").filter({ hasText: "/port" })).toContainText("HarbourThis page is in the trash bin, so the redirect leads nowhere.");
  await cms.send("POST", `/trash/${entry}/restore`, {});
  await page.reload();
  await expect(page.getByRole("row").filter({ hasText: "/port" })).not.toContainText("leads nowhere");
});

test("the dashboard and the redirects know at once that a page is in the trash bin, or back", async ({ page, cms, browser, site }) => {
  await cms.send("POST", "/users", { email: "yann@example.com", password: "secret123", role: "editor", is_active: "1" });
  const path = await cms.page({ title: "Harbour", slug: "harbour" }, "2");
  await cms.send("POST", `${path}/publish`);
  await cms.send("POST", "/redirects", { site: "1", old_path: "/port", page: String(idOf(path)) });
  await cms.send("PUT", path, { title: "Harbour", slug: "harbour", headline: "New" });
  const yann = await browser.newContext({ storageState: await site.signIn("yann@example.com") });
  await expect(await yann.request.post(`${site.url}/admin/api${path}/submit`, { data: { note: "" } })).toBeOK();
  await yann.close();

  const waiting = page.getByRole("table", { name: "Waiting for review" });
  const redirect = page.getByRole("row").filter({ hasText: "/port" });
  await page.goto("./settings/redirects");
  await expect(redirect).toContainText("Harbour");
  await page.getByTitle("Dashboard").click();
  await waiting.getByRole("link", { name: "Review" }).click();
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete page" }).click();
  await expect(page.getByText("Page deleted")).toBeVisible();
  await page.getByTitle("Dashboard").click();
  await expect(page.getByText("Nothing has been edited yet")).toBeVisible();
  await expect(waiting).toHaveCount(0);
  const settings = async (name: string) => {
    await page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Settings" }).click();
    await page.getByRole("link", { name: new RegExp(`^${name}`) }).click();
  };
  await settings("Redirects");
  await expect(redirect).toContainText("This page is in the trash bin");
  await settings("Trash bin");
  await page.getByRole("button", { name: "Restore Harbour" }).click();
  await settings("Redirects");
  await expect(redirect).not.toContainText("This page is in the trash bin");
  await page.getByTitle("Dashboard").click();
  await expect(waiting).toBeVisible();
});

test("the redirects know at once that a page has gone offline, or online with another title", async ({ page, cms }) => {
  const path = await cms.page({ title: "Harbour", slug: "harbour" }, "2");
  await cms.send("POST", `${path}/publish`);
  await cms.send("POST", "/redirects", { site: "1", old_path: "/port", page: String(idOf(path)) });
  const redirect = page.getByRole("row").filter({ hasText: "/port" });
  await page.goto("./settings/redirects");
  await expect(redirect).toContainText("Harbour");
  const press = async (action: RegExp, title: string) => {
    await page.getByTitle("Dashboard").click();
    await page.getByRole("link", { name: "Harbour", exact: true }).click();
    await page.getByRole("textbox", { name: /^Title/ }).fill(title);
    await page.getByRole("button", { name: "Publishing actions" }).click();
    await page.getByRole("menuitem", { name: action }).click();
    await expect(page.getByText(/^Page (un)?published$/).first()).toBeVisible();
    await page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Settings" }).click();
    await page.getByRole("link", { name: /^Redirects/ }).click();
  };
  await press(/^Unpublish/, "Harbour");
  await expect(redirect).toContainText("This page is not published");
  await press(/^Publish(?! later)/, "Quay");
  await expect(redirect).toContainText("Quay");
  await expect(redirect).not.toContainText("This page is not published");
});

test("a redirect goes with its page when that is deleted for good", async ({ page, cms }) => {
  const path = await cms.page({ title: "Harbour", slug: "harbour" }, "2");
  await cms.send("POST", `${path}/publish`);
  await cms.send("POST", "/redirects", { site: "1", old_path: "/port", page: String(idOf(path)) });
  await cms.send("DELETE", path);
  await page.goto("./settings/redirects");
  await expect(page.getByRole("row").filter({ hasText: "/port" })).toContainText("This page is in the trash bin");
  const settings = page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Settings" });
  await settings.click();
  await page.getByRole("link", { name: /^Trash bin/ }).click();
  await page.getByRole("button", { name: "Delete for good" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete for good" }).click();
  await expect(page.getByText("The trash bin is empty")).toBeVisible();
  await settings.click();
  await page.getByRole("link", { name: /^Redirects/ }).click();
  await expect(page.getByText("No redirects yet")).toBeVisible();
});

test("a double click on Restore brings back one thing, and not the next one as well", async ({ page, cms }) => {
  for (const title of ["Harbour", "Lighthouse", "Ferry"]) await cms.send("DELETE", await cms.page({ title }, "2"));
  await page.goto("./trash");
  const first = (await page.getByRole("button", { name: "Restore Ferry" }).boundingBox())!;
  const [x, y] = [first.x + first.width / 2, first.y + first.height / 2];
  await page.mouse.click(x, y);
  await expect(page.getByText("2 items")).toBeVisible();
  await page.mouse.down({ clickCount: 2 });
  await page.mouse.up({ clickCount: 2 });
  await page.waitForTimeout(300);
  expect(await trashed(cms)).toEqual(["Lighthouse", "Harbour"]);
  await page.getByRole("button", { name: "Restore Lighthouse" }).click();
  await expect.poll(() => trashed(cms)).toEqual(["Harbour"]);
});

test("of two people at the trash, the second hears that the first was faster", async ({ page, cms }) => {
  for (const name of ["Alien", "Brazil"]) await cms.send("DELETE", await cms.snippet("movies", { Name: name }));
  await page.goto("./trash");
  await expect(page.getByText("2 items")).toBeVisible();
  const [brazil] = (await cms.send("GET", "/trash")).rows;
  await cms.send("POST", `/trash/${brazil.id}/restore`, {});
  await cms.send("DELETE", await cms.snippet("movies", { Name: "Casablanca" }));

  await page.getByRole("button", { name: "Restore Brazil" }).click();
  await expect(page.getByText("This is not in the trash bin any more.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Restore Brazil" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Restore Casablanca" })).toBeVisible();

  await cms.send("DELETE", await cms.snippet("movies", { Name: "Diva" }));
  await page.getByRole("button", { name: "Empty trash bin" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Empty trash bin" }).click();
  await expect(page.getByText("2 items deleted for good")).toBeVisible();
  expect(await trashed(cms)).toEqual(["Diva"]);
});

test("a page whose parent is gone gets a new place", async ({ page, cms }) => {
  const section = await cms.page({ title: "Old section" }, "2");
  const child = await cms.page({ title: "Orphan" }, String(idOf(section)));
  await cms.page({ title: "New section" }, "2");
  await cms.send("DELETE", child);
  await cms.send("DELETE", section);
  await page.goto("./trash");
  await page.getByRole("button", { name: "Restore Orphan" }).click();
  const dialog = page.getByRole("dialog", { name: "Where should “Orphan” go?" });
  await dialog.getByRole("button", { name: "Open Home" }).click();
  await dialog.getByRole("button", { name: "New section", exact: true }).click();
  await dialog.getByRole("button", { name: "Restore here" }).click();
  await expect(page.getByText("Page restored")).toBeVisible();
  await expect(dialog).toHaveCount(0);
  const { crumbs } = await cms.send("GET", child);
  expect(crumbs.map((c: { label: string }) => c.label)).toEqual(["Pages", "Home", "New section", "Orphan"]);
});

test("on a small phone a long name without a space is whole in the dialogs about pages", async ({ page, cms }) => {
  await page.setViewportSize({ width: 320, height: 700 });
  const section = await cms.page({ title: "Old_".repeat(12) }, "2");
  const child = await cms.page({ title: "Below_".repeat(12) }, String(idOf(section)));
  await cms.send("DELETE", child);
  await cms.send("DELETE", section);
  const dialog = page.locator(".modal__dialog"); // and not the menu that is closing
  const isCut = () => dialog.locator(".modal__header, .modal__body > :not(.sr-only)").evaluateAll((all) => all.filter((el) => el.scrollWidth > el.clientWidth + 1).map((el) => el.textContent));
  await page.goto("./trash");
  await page.getByRole("button", { name: /^Restore Below_/ }).click();
  await expect(dialog).toContainText("is in the trash bin as well");
  expect(await isCut()).toEqual([]);

  await page.route("**/admin/api/pages/bulk", (route) => route.fulfill({ json: { results: [{ id: 2, title: "Home_".repeat(12), ok: false, error: `“${"Home_".repeat(12)}” stays.` }] } }));
  await page.goto("./pages");
  await page.getByRole("checkbox", { name: "Select Home" }).check({ force: true });
  await page.getByRole("button", { name: "Actions: the selected pages" }).click();
  await page.getByRole("menuitem", { name: "Publish", exact: true }).click();
  await expect(dialog).toContainText("Some pages were left alone");
  expect(await isCut()).toEqual([]);
});

test("a double click on Undo brings something back once", async ({ page, cms }) => {
  await cms.snippet("authors", { Name: "Ada" });
  await page.goto("./snippets/authors");
  await page.getByRole("button", { name: "Delete: Ada" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  const answers: number[] = [];
  page.on("response", (r) => void (r.url().endsWith("/restore") && answers.push(r.status())));
  await page.getByRole("button", { name: "Undo" }).dblclick();
  await expect(page.getByRole("link", { name: "Ada", exact: true })).toBeVisible();
  await expect(page.getByText("It is back")).toBeVisible();
  expect(answers).toEqual([200]);
});

test("Undo leads to the trash bin when the place of a page is gone", async ({ page, cms }) => {
  const section = await cms.page({ title: "Old section" }, "2");
  const child = await cms.page({ title: "Orphan" }, String(idOf(section)));
  await page.goto(`.${child}`);
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete page" }).click();
  const undo = page.getByText("Undo", { exact: true });
  await expect(undo).toBeVisible();
  await cms.send("DELETE", section);
  await undo.click();
  const why = "The page above it, “Old section”, is in the trash bin as well. Restore that first, or choose a new place.";
  await expect(page.getByText(why)).toBeVisible();
  await page.getByRole("button", { name: "Open", exact: true }).click();
  await page.getByRole("button", { name: "Restore Orphan" }).click();
  await expect(page.getByRole("dialog", { name: "Where should “Orphan” go?" }).getByText(why)).toBeVisible();
});

test("Undo brings back what it can, and says what is not as before", async ({ page, cms }) => {
  const paths: string[] = [];
  for (const title of ["Harbour", "Pier", "Quay"]) paths.push(await cms.page({ title, slug: title.toLowerCase() }, "2"));
  await page.goto("./pages?section=2");
  for (const title of ["Harbour", "Pier", "Quay"]) await page.getByRole("checkbox", { name: `Select ${title}` }).check({ force: true });
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  const undo = page.getByRole("button", { name: "Undo" });
  await expect(undo).toBeVisible();
  const { rows } = await cms.send("GET", "/trash");
  await cms.send("DELETE", `/trash/${rows.find((row: { title: string }) => row.title === "Quay").id}`);
  await cms.page({ title: "Pier", slug: "pier" }, "2");
  await undo.click();
  await expect(page.getByText("2 of 3 came back")).toBeVisible();
  await expect(page.getByText("1 address had to change, because another page has the old one by now: “pier-2”. “Quay”: This is not in the trash bin any more.")).toBeVisible();
  await expect(page.getByRole("link", { name: "Harbour", exact: true })).toBeVisible();
  expect(await trashed(cms)).toEqual([]);
});

test("the trash works with the keyboard alone", async ({ page, cms }) => {
  await cms.send("DELETE", await cms.snippet("movies", { Name: "Alien" }));
  await cms.send("DELETE", await cms.snippet("movies", { Name: "Brazil" }));
  await page.goto("./trash");
  await page.getByRole("button", { name: "Restore Brazil" }).focus();
  await page.keyboard.press("Enter");
  await expect(page.getByText("Entry restored")).toBeVisible();
  await expect(page.getByRole("button", { name: "Restore Brazil" })).toHaveCount(0);
  await page.getByRole("button", { name: "Delete for good" }).focus();
  await page.keyboard.press("Enter");
  const question = page.getByRole("alertdialog", { name: "Delete “Alien” for good?" });
  await expect(question).toHaveAccessibleDescription("You can't undo this.");
  await page.keyboard.press("Escape");
  await expect(question).toHaveCount(0);
  await page.keyboard.press("Enter");
  await question.getByRole("button", { name: "Delete for good" }).focus();
  await page.keyboard.press("Enter");
  await expect(page.getByText("The trash bin is empty")).toBeVisible();
});

test("an editor who may not open the settings gets to the trash from a list", async ({ browser, cms, site }) => {
  await cms.send("POST", "/users", { email: "yann@example.com", password: "secret123", role: "editor", is_active: "1" });
  const context = await browser.newContext({ baseURL: `${site.url}/admin/`, storageState: await site.signIn("yann@example.com") });
  const page = await context.newPage();
  await page.goto("./snippets/movies");
  await page.getByRole("link", { name: "Trash bin" }).click();
  await expect(page.getByText("The trash bin is empty")).toBeVisible();
  await expect(page.getByRole("link", { name: "Settings" })).toHaveCount(0);
  await context.close();
});

test("an entry whose type has no trash bin is deleted right away, and nothing says otherwise", async ({ page, cms }) => {
  for (const [Name, Town] of [["Quay", "Oban"], ["Mole", "Oban"]]) await cms.snippet("places", { Name, Town });
  await page.goto("./snippets/places");
  await expect(page.getByRole("link", { name: "Quay", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Trash bin" })).toHaveCount(0);
  await page.getByRole("button", { name: "Delete: Quay" }).click();
  const question = (name: string) => page.getByRole("alertdialog", { name: `Delete “${name}”?` });
  await expect(question("Quay")).toHaveAccessibleDescription("You can't undo this.");
  await question("Quay").getByRole("button", { name: "Delete" }).click();
  await expect(page.getByText("Entry deleted")).toBeVisible();
  await expect(page.getByRole("button", { name: "Undo" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Quay", exact: true })).toHaveCount(0);

  await page.getByRole("link", { name: "Mole", exact: true }).click();
  await page.getByRole("button", { name: "Delete" }).click();
  await expect(question("Mole")).toHaveAccessibleDescription("You can't undo this.");
  await question("Mole").getByRole("button", { name: /^Delete/ }).click();
  await expect(page.getByText("The entry was deleted")).toBeVisible();
  await expect(page.getByRole("button", { name: "Undo" })).toHaveCount(0);

  await page.goto("./trash");
  await expect(page.getByText("The trash bin is empty")).toBeVisible();
  await expect(page.getByText("Deleted pages, images, documents, authors, and movies will show up here.")).toBeVisible();
});

test.describe("without a trash", () => {
  test.use({ siteFlags: ["-no-trash"] });

  test("things are deleted right away, and the question says so", async ({ page, cms }) => {
    await cms.snippet("movies", { Name: "Alien" });
    await page.goto("./snippets/movies");
    await expect(page.getByRole("link", { name: "Trash bin" })).toHaveCount(0);
    await page.getByRole("button", { name: "Delete" }).click();
    const question = page.getByRole("alertdialog", { name: "Delete “Alien”?" });
    await expect(question).toHaveAccessibleDescription("You can't undo this.");
    await question.getByRole("button", { name: "Delete" }).click();
    await expect(page.getByText("Entry deleted")).toBeVisible();
    await expect(page.getByRole("button", { name: "Undo" })).toHaveCount(0);
    await page.goto("./settings");
    await expect(page.getByRole("link", { name: /^Audit log/ })).toBeVisible();
    await expect(page.getByRole("link", { name: /^Trash/ })).toHaveCount(0);
    await page.goto("./trash");
    await expect(page.getByText("We could not find this page")).toBeVisible();
  });
});
