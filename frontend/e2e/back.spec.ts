import { expect, test } from "./site";

test("a list keeps its search and its page when you come back to it", async ({ page, cms }) => {
  for (let i = 0; i < 23; i++) await cms.snippet("authors", { Name: `Ferry ${String(i).padStart(2, "0")}` });
  await cms.snippet("authors", { Name: "Crane" });
  await page.goto("./snippets/authors");
  const box = page.getByRole("searchbox");
  const entry = (name: string) => page.getByRole("link", { name, exact: true });
  await box.fill("ferry ");
  await expect(page.getByText("23 entries found")).toBeVisible();
  await expect(box).toHaveValue("ferry "); // what is typed stays as it is
  await page.getByRole("button", { name: "2", exact: true }).click();
  await expect(page).toHaveURL(/authors\?q=ferry&page=2$/);

  for (const back of [() => page.goBack(), () => page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link").last().click()]) {
    await entry("Ferry 22").click();
    await expect(page.getByRole("textbox", { name: "Name" })).toHaveValue("Ferry 22");
    await back();
    await expect(entry("Ferry 22")).toBeVisible();
    await expect(box).toHaveValue("ferry");
  }

  await page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Snippets" }).click();
  await page.getByRole("link", { name: "Authors" }).first().click();
  await expect(box).toHaveValue("");
  await expect(page.getByText("24 entries")).toBeVisible();
});

test("a look at the history does not lose the search of the list", async ({ page, cms }) => {
  const path = await cms.snippet("authors", { Name: "Ferry Post" });
  await page.goto("./snippets/authors?q=ferry");
  await page.getByRole("link", { name: "Ferry Post" }).first().click();
  await page.getByRole("link", { name: "History" }).click();
  await expect(page).toHaveURL(new RegExp(`${path}/revisions$`));
  await page.getByRole("link", { name: "Ferry Post" }).click();
  await page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link").last().click();
  await expect(page).toHaveURL(/authors\?q=ferry$/);
});

test("the path above the title leads to the section of the page, and so does deleting it", async ({ page, cms }) => {
  const [section, other] = [await cms.page(), await cms.page()].map((path) => path.split("/").at(-1));
  const below = async (parent?: string) => (await cms.send("POST", "/pages", { parent, content_type: "models.Article", title: `Below ${parent}`, slug: "below" })).id;
  await below(other);
  const child = await below(section);
  await page.goto(`./pages?section=${other}`);
  await page.getByRole("link", { name: "GoTail" }).click();
  await page.getByRole("link", { name: `Below ${section}` }).first().click();
  await page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link").last().click();
  await expect(page).toHaveURL(new RegExp(`section=${section}$`));

  await page.getByRole("link", { name: "Edit this page" }).click();
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete page" }).click();
  await expect(page.getByText("Page deleted")).toBeVisible();
  await expect(page).not.toHaveURL(new RegExp(`section=${section}`));
  await expect(page.getByRole("main").getByRole("alert")).toHaveCount(0);
  expect((await cms.send("GET", "/pages?flat=true&per_page=100")).rows.map((p: { id: number }) => p.id)).not.toContain(child);
});

test("the way back leads to the drafts or what else was chosen, also from a page of another section, and so does deleting it", async ({ page, cms }) => {
  const section = (await cms.page()).split("/").at(-1);
  const title = await cms.field(await cms.page({}, section), "title");
  for (const show of ["drafts", "changed"]) {
    await page.goto(`./pages?show=${show}`);
    await page.getByRole("link", { name: title, exact: true }).click();
    await page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("link").last().click();
    await expect(page).toHaveURL(new RegExp(`pages\\?show=${show}$`));
  }
  await page.getByRole("link", { name: title, exact: true }).click();
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete page" }).click();
  await expect(page.getByText("Page deleted")).toBeVisible();
  await expect(page).toHaveURL(/pages\?show=changed$/);
});

test("deleting a page whose own drafts one has looked at leads to all drafts", async ({ page, cms }) => {
  const section = (await cms.page()).split("/").at(-1);
  await cms.page({}, section);
  await page.goto(`./pages?section=${section}&show=drafts`);
  await page.getByRole("link", { name: "Edit this page" }).click();
  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete page" }).click();
  await expect(page.getByText("Page deleted")).toBeVisible();
  await expect(page).toHaveURL(/pages\?show=drafts$/);
  await expect(page.getByRole("main").getByRole("alert")).toHaveCount(0);
});

test("the sidebar leads to the whole list, also from a search in it", async ({ page, cms }) => {
  const title = await cms.field(await cms.page(), "title");
  await cms.page();
  await page.goto(`./pages?q=${encodeURIComponent(title)}`);
  await expect(page.getByText("1 page found")).toBeVisible();
  await page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Pages" }).click();
  await expect(page.getByRole("searchbox")).toHaveValue("");
  await expect(page.getByText(/found$/)).toHaveCount(0);
});

test("a screen opens at its top, and going back leads to where one was in the list", async ({ page, cms }) => {
  for (let i = 0; i < 40; i++) await cms.page({ body: "<p>Text</p>".repeat(40) });
  await page.goto("./pages");
  const height = () => page.evaluate(() => window.scrollY);
  const pager = page.getByRole("button", { name: "2", exact: true });
  await pager.scrollIntoViewIfNeeded();
  const below = await height();
  expect(below).toBeGreaterThan(100);

  await page.locator("tbody").getByRole("link").last().click();
  await expect(page.getByRole("textbox", { name: "Body" })).toBeVisible();
  expect(await height()).toBe(0);

  await page.reload(); // the list has to be asked for again
  await expect(page.getByRole("textbox", { name: "Body" })).toBeVisible();
  await page.goBack();
  await expect(pager).toBeVisible();
  await expect.poll(height).toBe(below);
  await pager.click(); // the next rows do not move the pager away
  await expect(page).toHaveURL(/page=2$/);
  expect(await height()).toBeGreaterThan(0);
});
