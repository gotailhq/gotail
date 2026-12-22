import { expect, test } from "./site";

test("a list goes back when its last page is emptied", async ({ page, cms, request }) => {
  for (let { total } = await cms.send("GET", "/documents"); total < 21; total++) {
    const file = { name: `file-${total}.txt`, mimeType: "text/plain", buffer: Buffer.from(`text ${total}`) };
    await expect(await request.post("api/documents/upload", { multipart: { file } })).toBeOK();
  }
  await page.goto("./documents");
  const remove = page.getByRole("grid", { name: "Documents" }).getByRole("button", { name: "Delete" });
  await expect(remove).toHaveCount(20);
  await page.getByRole("button", { name: "2", exact: true }).click();
  await expect(remove).toHaveCount(1);
  await remove.click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(remove).toHaveCount(20);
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

test("deleting several pages asks first", async ({ page, cms }) => {
  const paths = [await cms.page(), await cms.page()];
  await page.goto("./pages");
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
