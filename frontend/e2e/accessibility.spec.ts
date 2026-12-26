// Every screen for people who see little or nothing, as far as a program can tell: names, headings, colours, sizes.
import { barriers, expect, parts, test } from "./site";

for (const [device, width, theme] of [["a computer", 1280, "light"], ["a phone", 390, "dark"]] as const) {
  test(`every screen is open to all, on ${device} in the ${theme} theme`, async ({ page, cms }) => {
    test.slow();
    const image = await cms.image();
    const story = await cms.page({ title: "Fog", parts: parts({ type: "char", value: "Quay" }) }, "2");
    await cms.send("POST", `${story}/publish`, {});
    await cms.send("DELETE", await cms.page({ title: "Gone" }));
    const author = await cms.snippet("authors", { Name: "Ada" });
    const redirect = await cms.send("POST", "/redirects", { site: "1", old_path: "/old", url: "https://example.com" });
    const screens = ["", "/pages", "/pages/new", story, `${story}/revisions`, "/snippets", "/snippets/authors", "/snippets/authors/new", author, `${author}/revisions`];
    screens.push("/media", image, "/documents", "/users", "/users/new", "/users/1", "/settings", "/settings/options", "/settings/sites", "/settings/sites/new", "/settings/sites/1");
    screens.push("/settings/groups", "/settings/groups/new", "/settings/groups/editor", "/settings/redirects", "/settings/redirects/new", `/settings/redirects/${redirect.id}`);
    screens.push("/trash", "/audit", "/nowhere", "/pages/999");

    await page.addInitScript((theme) => localStorage.setItem("gotail.theme", theme), theme);
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width, height: 4000 }); // so that nothing is behind the bar at the bottom
    for (const path of screens) {
      await page.goto(`.${path}`);
      await expect(page.getByRole("heading").first()).toBeVisible();
      await expect(page.locator(".animate-pulse")).toHaveCount(0);
      expect.soft(await barriers(page), path).toEqual([]);
    }
  });
}
