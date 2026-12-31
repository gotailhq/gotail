import { expect, test } from "./site";

const idOf = (path: string) => path.split("/").at(-1)!;

test("the screen of an image leads to the pages that show it, and the question before its deletion names them", async ({ page, cms }) => {
  const image = await cms.image("quay.png");
  await cms.send("POST", `${await cms.page({ title: "Harbour", cover: idOf(image) }, "2")}/publish`);
  const pier = await cms.page({ title: "Pier" }, "2");
  await cms.send("POST", `${pier}/publish`);
  await page.goto(`.${image}`);
  const card = page.locator(".card").filter({ has: page.getByRole("heading", { name: "Used on" }) });
  await expect(card.getByRole("link")).toHaveText(["HarbourArticlePublished"]);

  // Another page gets it, in its draft first.
  await cms.send("PUT", pier, { body: `<p><img src="image:${idOf(image)}"></p>` });
  await page.reload();
  await expect(card.getByRole("link")).toHaveText(["HarbourArticlePublished", "PierArticleOnly in the draft"]);
  await page.getByRole("button", { name: "Delete" }).click();
  const question = page.getByRole("alertdialog", { name: "Delete “quay.png”?" });
  await expect(question).toHaveAccessibleDescription("It will disappear from “Harbour” and “Pier”. You can restore it from the trash bin.");
  await question.getByRole("button", { name: "Cancel" }).click();

  await card.getByRole("link", { name: "Pier" }).click();
  await expect(page.getByRole("textbox", { name: "Title" })).toHaveValue("Pier");
  await page.goBack();
  await expect(card.getByRole("link")).toHaveCount(2);
});

test("the lists ask where something is used before it is deleted", async ({ page, cms }) => {
  const ada = await cms.snippet("authors", { Name: "Ada" });
  await cms.snippet("movies", { Name: "Alien", Maker: idOf(ada) });
  const quay = await cms.page({ title: "Quay" }, "2");
  await cms.page({ title: "News", body: `<p><a href="page:${idOf(quay)}">There</a></p>` }, "2");
  const question = page.getByRole("alertdialog");

  await page.goto("./snippets/authors");
  await page.getByRole("button", { name: "Delete" }).click();
  await expect(question).toHaveAccessibleDescription("It will disappear from “Alien”. You can restore it from the trash bin.");
  await question.getByRole("button", { name: "Cancel" }).click();

  await page.goto("./pages?section=2");
  await page.getByRole("checkbox", { name: "Select Quay" }).check({ force: true });
  await page.getByRole("button", { name: "Delete" }).click();
  await expect(question).toHaveAccessibleDescription("Links to it in “News” will stop working. You can restore it from the trash bin.");
});
