import { expect, test } from "./site";

test.use({ timezoneId: "Europe/Kyiv", locale: "en-GB" });

test("an account chooses a time zone for all times that it sees and types", async ({ page, cms }) => {
  const path = await cms.page();
  await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });
  const profile = `./users/${(await cms.send("GET", "/me")).user.id}`;
  await page.goto(profile);
  const field = page.getByRole("button", { name: /Time zone/ });
  const signedIn = page.getByText(/^Last signed in/);
  await expect(field).toHaveAccessibleName(/^Like the browser \(Europe\/Kyiv\)/);
  const inKyiv = await signedIn.innerText();
  await field.click();
  const search = page.getByRole("searchbox", { name: "Search for a time zone" });
  await expect.poll(() => page.evaluate(() => document.getAnimations().length)).toBe(0);
  const place = await search.boundingBox();
  await page.keyboard.type("york");
  await expect(page.getByRole("option")).toHaveText(["America/New York"]);
  expect(await search.boundingBox()).toEqual(place);
  await page.keyboard.press("Enter");
  await expect(field).toHaveAccessibleName(/^America\/New York/);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(signedIn).not.toHaveText(inKyiv);

  await page.goto(`.${path}`);
  const banner = page.getByRole("region", { name: "Schedule" });
  await expect(banner).toContainText("3 January 2095 at 03:00.");
  await banner.getByRole("button", { name: "Change time" }).click();
  const dialog = page.getByRole("dialog", { name: "Publish later" });
  await expect(dialog.getByRole("spinbutton", { name: /^hour/ })).toHaveText("03");
  await expect(dialog).toContainText("Eastern Time");
  await dialog.getByRole("button", { name: "Tomorrow, 9:00" }).click();
  await dialog.getByRole("button", { name: "Publish later" }).click();
  await expect(banner).toContainText(/ at 09:00\./);
  const { at } = (await cms.send("GET", path)).page.schedule;
  expect(new Date(at).toLocaleTimeString("en-GB", { timeZone: "America/New_York" })).toBe("09:00:00");

  await page.goto(profile);
  await field.click();
  await expect(page.getByRole("option", { name: "America/New York" })).toBeVisible(); // the list opens there
  await page.keyboard.type("browser");
  await page.keyboard.press("Enter");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(signedIn).toHaveText(inKyiv);
});

test.describe("on a narrow phone", () => {
  test.use({ timezoneId: "America/Argentina/Buenos_Aires", viewport: { width: 320, height: 640 } });

  test("a time zone with a long name covers no other one", async ({ page, cms }) => {
    await page.goto(`./users/${(await cms.send("GET", "/me")).user.id}`);
    await page.getByRole("button", { name: /Time zone/ }).click();
    const own = await page.getByRole("option", { name: "Like the browser (America/Argentina/Buenos Aires)" }).boundingBox();
    const next = await page.getByRole("option", { name: "Africa/Abidjan" }).boundingBox();
    expect(next!.y).toBeGreaterThanOrEqual(own!.y + own!.height);
  });
});
