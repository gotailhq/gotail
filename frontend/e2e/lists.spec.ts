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

test("several files are uploaded at once, and a refused one says why", async ({ page }) => {
  const image = (name: string, data = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==") => ({ name, mimeType: "image/png", buffer: Buffer.from(data, "base64") });
  await page.goto("./media");
  await page.getByLabel("choose files").setInputFiles([image("harbour.png"), image("notes.png", "bm90ZXM="), image("port.at.night.png")]);
  await expect(page.getByText("2 images uploaded")).toBeVisible();
  for (const title of ["harbour", "port.at.night"]) await expect(page.getByRole("grid", { name: "Images" }).getByRole("link", { name: title, exact: true })).toBeVisible();
  const refused = page.getByRole("list", { name: "Uploads" }).getByRole("listitem");
  await expect(refused).toHaveCount(1);
  await expect(refused).toContainText("notes.png");
  await expect(refused).toContainText("This is not a JPEG, PNG, GIF or WebP image.");
  await refused.getByRole("button", { name: "Dismiss notes.png" }).click();
  await expect(refused).toHaveCount(0);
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
