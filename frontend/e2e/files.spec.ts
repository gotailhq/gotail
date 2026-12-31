import type { Page } from "@playwright/test";
import { barriers, expect, PNG, test, WIDE } from "./site";

const replaceButton = (page: Page) => page.getByRole("main").getByRole("button", { name: "Replace file" });
const historyButton = (page: Page) => page.getByRole("button", { name: "History", exact: true });

// choose presses a button and picks a file in the dialog of the browser.
async function choose(page: Page, name: string, buffer: Buffer, mimeType = "image/png", button = replaceButton(page)) {
  const [chooser] = await Promise.all([page.waitForEvent("filechooser"), button.click()]);
  await chooser.setFiles({ name, mimeType, buffer });
}

test("another file takes the place of a picture, and Undo brings the old one back", async ({ page, cms, site }) => {
  const path = await cms.image("crane.png", WIDE);
  await cms.page({ cover: path.split("/")[2] });
  await cms.send("PUT", path, { focal_point: "300,40" });
  const old = (await cms.send("GET", path)).image.file_url;
  await page.goto(`.${path}`);
  await expect(page.getByText("400×200", { exact: false })).toBeVisible();
  await expect(historyButton(page)).toHaveCount(0);
  await page.getByRole("textbox", { name: "Alt text" }).fill("A crane");

  await choose(page, "dot.png", PNG);
  const dialog = page.getByRole("dialog", { name: "Replace “crane.png”?" });
  await expect(dialog.getByText("1×1", { exact: false })).toBeVisible();
  await expect(dialog).toHaveAccessibleDescription(/^1.page will show the new picture right away\. Title and alt text stay the same, and the old picture stays in the history\. The focal point goes back to the middle\.$/);
  await dialog.getByRole("button", { name: "Replace file" }).click();
  await expect(page.getByText("File replaced")).toBeVisible();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("1×1", { exact: false })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Alt text" })).toHaveValue("A crane");
  await expect(page.getByRole("button", { name: "Use the middle" })).toHaveCount(0);
  const now = (await cms.send("GET", path)).image.file_url;
  expect(now).not.toBe(old);
  const [atOld, atNow] = await Promise.all([old, now].map(async (url) => (await page.request.get(site.url + url)).body()));
  expect(atOld.equals(PNG) && atNow.equals(PNG)).toBe(true);

  await page.keyboard.press("Control+z"); // the keyboard is on the button, and not in a text
  await expect(page.getByText("The earlier picture is back")).toBeVisible();
  await expect(page.getByText("400×200", { exact: false })).toBeVisible();
  expect((await cms.send("GET", path)).image.file_url).toBe(old);
  expect(await cms.field(path, "focal_point")).toBe("300,40");
  await expect(historyButton(page)).toBeVisible();
});

test("a refused file says why in the dialog, and another one can be chosen there", async ({ page, cms }) => {
  await page.goto(`.${await cms.image("crane.png", WIDE)}`);
  await choose(page, "logo.svg", Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2 1"><path/></svg>'), "image/svg+xml");
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("alert")).toHaveText("An SVG cannot take the place of a photo.");
  await choose(page, "notes.png", Buffer.from("no picture"), "image/png", dialog.getByRole("button", { name: "Choose another file" }));
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  await dialog.getByRole("button", { name: "Replace file" }).click();
  await expect(dialog.getByRole("alert")).toHaveText("This is not a JPEG, PNG, GIF, WebP or SVG image.");
  await choose(page, "dot.png", PNG, "image/png", dialog.getByRole("button", { name: "Choose another file" }));
  await dialog.getByRole("button", { name: "Replace file" }).click();
  await expect(page.getByText("File replaced")).toBeVisible();
  await expect(replaceButton(page)).toBeFocused();
});

test("the history of a picture shows the earlier ones, and one of them can be used again", async ({ page, cms }) => {
  const path = await cms.image("crane.png", WIDE);
  await page.goto(`.${path}`);
  await choose(page, "dot.png", PNG);
  await page.getByRole("dialog").getByRole("button", { name: "Replace file" }).click();
  await historyButton(page).click();
  const dialog = page.getByRole("dialog", { name: "Earlier pictures" });
  const pictures = dialog.getByRole("option");
  await expect(pictures).toHaveCount(2);
  await expect(pictures.first()).toContainText("Now");
  await expect(pictures.last()).toContainText("Until today");
  // Nobody finds it on the site, but it is there for the editor.
  await expect.poll(() => pictures.last().locator("img").evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(400);
  await expect(dialog.getByText("The picture that you choose will be shown everywhere right away.")).toBeVisible();
  await pictures.last().dblclick();
  await expect(page.getByText("The earlier picture is back")).toBeVisible();
  await expect(page.getByText("400×200", { exact: false })).toBeVisible();

  await historyButton(page).click();
  await page.keyboard.press("Tab"); // into the pictures
  await page.keyboard.press("Enter");
  await expect(page.getByText("1×1", { exact: false })).toBeVisible();
  await historyButton(page).click();
  await expect(pictures).toHaveCount(2);
});

test("a document is replaced by one of its type, and an earlier one can be opened and used again", async ({ page, cms, request, site }) => {
  const res = await request.post("api/documents/upload", { multipart: { file: { name: "menu spring.txt", mimeType: "text/plain", buffer: Buffer.from("Fish") }, title: "Menu" } });
  const path = `/documents/${(await res.json()).document.id}`;
  await page.goto(`.${path}`);
  await expect(page.getByText("Stored file")).toBeVisible();
  const dialog = page.getByRole("dialog");
  await choose(page, "menu.pdf", Buffer.from("%PDF"), "application/pdf");
  await expect(dialog.getByRole("alert")).toHaveText("Only another TXT file can take the place of this one.");
  await choose(page, "menu summer.txt", Buffer.from("Salad"), "text/plain", dialog.getByRole("button", { name: "Choose another file" }));
  await dialog.getByRole("button", { name: "Replace file" }).click();
  await expect(page.getByText("File replaced")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "File name" })).toHaveValue("menu summer.txt");

  await historyButton(page).click();
  const rows = dialog.getByRole("listitem");
  await expect(rows).toHaveText([/^menu summer\.txt.*Now · 5 B$/, /^menu spring\.txt.*Until today · Ada Admin · 4 B$/]);
  const earlier = await rows.last().getByRole("link", { name: "Download menu spring.txt" }).getAttribute("href");
  expect(await (await page.request.get(site.url + earlier)).text()).toBe("Fish");
  await dialog.getByRole("button", { name: "Use again" }).click();
  await expect(page.getByText("The earlier file is back")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "File name" })).toHaveValue("menu spring.txt");
  expect(await cms.field(path, "download_filename")).toBe("menu spring.txt");
});

for (const theme of ["light", "dark"]) {
  test(`the dialogs are open to all in the ${theme} theme`, async ({ page, cms, request }) => {
    await page.addInitScript((theme) => localStorage.setItem("gotail.theme", theme), theme);
    await page.emulateMedia({ reducedMotion: "reduce" });
    const { document } = await (await request.post("api/documents/upload", { multipart: { file: { name: "menu.txt", mimeType: "text/plain", buffer: Buffer.from("Fish") } } })).json();
    for (const [path, name, buffer] of [[await cms.image("crane.png", WIDE), "dot.png", PNG], [`/documents/${document.id}`, "menu.txt", Buffer.from("Salad")]] as const) {
      await page.goto(`.${path}`);
      await choose(page, name, buffer);
      const dialog = page.getByRole("dialog");
      await expect(dialog).toBeVisible();
      expect(await barriers(page), `replacing ${path}`).toEqual([]);
      await dialog.getByRole("button", { name: "Replace file" }).click();
      await historyButton(page).click();
      await expect(dialog).toBeVisible();
      expect(await barriers(page), `the history of ${path}`).toEqual([]);
    }
  });
}

for (const width of [390, 360, 320]) {
  test(`both buttons and the dialogs fit into a phone of ${width} pixels`, async ({ page, cms }) => {
    await page.setViewportSize({ width, height: 700 });
    await page.goto(`.${await cms.image("crane.png", WIDE)}`);
    await choose(page, "a very long name of a file that nobody has shortened.png", PNG);
    const dialog = page.getByRole("dialog");
    const isNarrow = () => page.evaluate(() => [document.scrollingElement!, ...document.querySelectorAll("[role=dialog], [role=dialog] *")].every((e) => e.scrollWidth <= e.clientWidth + 1 || getComputedStyle(e).overflowX !== "auto"));
    await expect(dialog.getByText("1×1")).toBeVisible();
    expect(await isNarrow()).toBe(true);
    await dialog.getByRole("button", { name: "Replace file" }).click();
    await expect(historyButton(page)).toBeVisible();
    const [one, two] = await Promise.all([replaceButton(page), historyButton(page)].map((b) => b.boundingBox()));
    expect(two!.y).toBe(one!.y);
    expect(two!.x + two!.width).toBeLessThanOrEqual(width);
    await historyButton(page).click();
    await expect(dialog.getByRole("option")).toHaveCount(2);
    expect(await isNarrow()).toBe(true);
  });
}
