// Images that go into a rich text without a detour: files are dropped, and what was copied is pasted.
import type { Page } from "@playwright/test";
import { editor, expect, holdAnswers, PNG, saveDraft, test, WIDE, type CMS } from "./site";

type Piece = { name: string; type?: string; data?: Buffer };

// give does what the browser does with a paste, and with a drop at the words that at says.
async function give(page: Page, how: "paste" | "drop", files: Piece[], { html = "", at = "Text" } = {}) {
  const pieces = files.map(({ name, type = "image/png", data = PNG }) => ({ name, type, data: data.toString("base64") }));
  await editor(page).evaluate(
    (el, { how, pieces, html, at }) => {
      const data = new DataTransfer();
      if (html) data.setData("text/html", html);
      for (const { name, type, data: text } of pieces) data.items.add(new File([Uint8Array.from(atob(text), (c) => c.charCodeAt(0))], name, { type }));
      const init = { bubbles: true, cancelable: true };
      if (how === "paste") return void el.dispatchEvent(new ClipboardEvent("paste", { ...init, clipboardData: data }));
      const line = [...el.querySelectorAll("p, h2")].find((line) => line.textContent!.includes(at))!;
      const words = document.createRange();
      words.selectNodeContents(line);
      const { right, top, height } = words.getBoundingClientRect();
      el.dispatchEvent(new DragEvent("drop", { ...init, dataTransfer: data, clientX: right + 1, clientY: top + height / 2 }));
    },
    { how, pieces, html, at }
  );
}

const newest = async (cms: CMS) => (await cms.send("GET", "/media")).images[0] as { id: number; title: string; file_url: string };
const images = (page: Page) => editor(page).locator("img:not(.ProseMirror-separator)");

test("a dropped image is in the text at once, and one can go on writing while it is uploaded", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>One</p><p>Two</p>" });
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "harbour.png", data: WIDE }], { at: "One" });
  await expect(images(page)).toHaveAttribute("src", /^blob:/);
  await expect(page.getByText("Uploading 1 image…")).toBeVisible();
  await expect(page.getByRole("button", { name: "Edit the HTML" })).toBeDisabled();
  await editor(page).getByText("Two").click();
  await page.keyboard.press("End");
  await page.keyboard.type(" three");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>One</p><p>Two three</p>");

  release();
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await expect(page.getByText("3 words")).toBeVisible();
  await page.keyboard.type(" four");
  await saveDraft(page);
  const { id, title } = await newest(cms);
  expect(title).toBe("harbour");
  expect(await cms.field(path, "body")).toBe(`<p>One<img src="image:${id}"></p><p>Two three four</p>`);
});

test("a screenshot is pasted where the caret is, and Undo takes it out again", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>Before after</p>" });
  await page.goto(`.${path}`);
  await editor(page).getByText("Before after").click();
  await expect(async () => {
    await page.keyboard.press("Home"); // the editor puts the caret back during the first moments after a click
    expect(await page.evaluate(() => getSelection()!.anchorOffset)).toBe(0);
  }).toPass();
  for (let i = 0; i < "Before".length; i++) await page.keyboard.press("ArrowRight");
  await give(page, "paste", [{ name: "image.png" }]);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  const { id, title } = await newest(cms);
  expect(title).toBe("Pasted image");
  await page.keyboard.type(" and");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>Before<img src="image:${id}"> and after</p>`);

  await page.keyboard.press("Control+z");
  await page.keyboard.press("Control+z");
  await expect(images(page)).toHaveCount(0);
  await page.keyboard.press("Control+Shift+z");
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await page.keyboard.press("Control+z");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>Before after</p>");
});

test("several files keep their order, and one that is refused goes with a word about it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await give(page, "drop", [{ name: "one.png" }, { name: "broken.png", data: Buffer.from("no image") }, { name: "two.png", data: WIDE }, { name: "menu.pdf", type: "application/pdf" }]);
  await expect(page.getByText("Only images can be put here. Use the link button for other files.")).toBeVisible();
  await expect(page.getByText("broken.png was not uploaded")).toBeVisible();
  await expect(page.getByText("This is not a JPEG, PNG, GIF or WebP image.")).toBeVisible();
  await expect(images(page)).toHaveCount(2);
  await expect(images(page).last()).toHaveAttribute("src", /^\/media\//);
  await saveDraft(page);
  const { images: stored } = await cms.send("GET", "/media");
  const idOf = (title: string) => stored.find((image: { title: string }) => image.title === title).id;
  expect(await cms.field(path, "body")).toBe(`<p>Text<img src="image:${idOf("one")}"><img src="image:${idOf("two")}"></p>`);
});

test("an image that was copied from a website is stored here, and the picture of a table that Excel adds is not", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await editor(page).click();
  await page.keyboard.press("End");
  await give(page, "paste", [{ name: "image.png" }], { html: `<meta charset="utf-8"><img src="https://example.com/crane.png" alt="A crane">` });
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await give(page, "paste", [{ name: "image.png" }], { html: "<table><tr><td>Adult</td><td>12</td></tr></table>" });
  await expect(editor(page).locator("td")).toHaveText(["Adult", "12"]);
  await expect(images(page)).toHaveCount(1);
  expect((await cms.send("GET", "/media")).total).toBe(1);
});

test("the images of a pasted text come along if they are in it, and a message says when they are not", async ({ page, cms }) => {
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await give(page, "paste", [], { html: `<p>Look: <img alt="The quay" src="data:image/png;base64,${PNG.toString("base64")}"> here</p>` });
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await saveDraft(page);
  const { id, title } = await newest(cms);
  expect(title).toBe("The quay");
  expect(await cms.field(path, "body")).toBe(`<p>Look: <img src="image:${id}" alt="The quay"> here</p>`);
  await give(page, "paste", [], { html: `<p>Word<img src="file:///C:/Temp/image001.png"></p>` });
  await expect(page.getByText("The images of that text were left out. Copy each of them by itself, or drop their files here.")).toBeVisible();
  await expect(images(page)).toHaveCount(1);
});

test("an image that comes along with a passage of the site is the one of the library", async ({ page, cms, site }) => {
  await cms.image("quay.png", WIDE);
  const { id, file_url } = await newest(cms);
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await give(page, "paste", [], { html: `<p>See <img src="${site.url}${file_url}" alt="The quay" width="400" height="200"> there</p>` });
  await expect(images(page)).toHaveAttribute("src", `${site.url}${file_url}`);
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>See <img src="image:${id}" alt="The quay"> there</p>`);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//); // the text on the screen has it as well
  await editor(page).getByText("there").click();
  await page.keyboard.press("End");
  await page.keyboard.type("!");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>See <img src="image:${id}" alt="The quay"> there!</p>`);
  expect((await cms.send("GET", "/media")).total).toBe(1);
});

test("an image that is moved within the text is not uploaded again", async ({ page, cms }) => {
  const image = await cms.image("quay.png", WIDE);
  const path = await cms.page({ body: `<p>One</p><p><img src="image:${image.split("/").at(-1)}"></p><p>Last words</p>` });
  await page.goto(`.${path}`);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await images(page).dragTo(editor(page).getByText("Last words"));
  await expect(editor(page).locator("p").filter({ hasText: "Last words" }).locator("img:not(.ProseMirror-separator)")).toHaveCount(1);
  expect((await cms.send("GET", "/media")).total).toBe(1);
});

test("a file does not take the browser away, whatever it is and whoever drops it", async ({ browser, page, cms, site }) => {
  await cms.send("POST", "/roles", { name: "writers", display_name: "Writers", permissions: ["admin:access", "page:view", "page:edit", "media:view"] });
  await cms.send("POST", "/users", { email: "yann@example.com", password: "secret123", role: "writers", is_active: "1" });
  const path = await cms.page();
  const context = await browser.newContext({ baseURL: `${site.url}/admin/`, storageState: await site.signIn("yann@example.com") });
  const other = await context.newPage();
  await other.goto(`.${path}`);
  await give(other, "drop", [{ name: "quay.png" }]);
  await expect(other.getByText("Your group may not upload images.")).toBeVisible();
  await expect(images(other)).toHaveCount(0);
  await context.close();
  await page.goto(`.${path}`);
  await give(page, "drop", [{ name: "menu.pdf", type: "application/pdf" }]);
  await expect(page.getByText("Only images can be put here. Use the link button for other files.")).toBeVisible();
  // Nor one that misses the text.
  const isKeptOut = await page.getByRole("textbox", { name: "Title" }).evaluate((el) => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File(["x"], "a.png"));
    return ["dragover", "drop"].map((kind) => !el.dispatchEvent(new DragEvent(kind, { dataTransfer, bubbles: true, cancelable: true })));
  });
  expect(isKeptOut).toEqual([true, true]);
});
