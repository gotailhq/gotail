import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { openAdmin } from "../test/admin";
import { answer, superuser } from "../test/server";

const page = (id: number, more = {}, row = {}) => ({ type_label: "Story", title: `Tickets ${id}`, url: `/pages/${id}`, page: { live: true, ...row }, ...more });
const image = (id: number) => ({ type_label: "Image", title: `Picture ${id}`, url: `/media/${id}`, image: { id, title: `Picture ${id}`, alt_text: "Tickets on a table", width: 1600, height: 1000, file_url: `/media/${id}.jpg`, thumb_url: `/media/${id}.webp`, position: "50% 50%" } });
const section = (name: string, results: object[], count = results.length, more = {}) => ({ name, count, results, ...more });

beforeEach(() => {
  localStorage.clear();
  answer("get", "/dashboard", {});
});

async function openSearch(me: object = {}, path = "/") {
  const user = await openAdmin(path, superuser, me);
  await user.click(await screen.findByRole("button", { name: /^Search/ }));
  return { user, dialog: within(await screen.findByRole("dialog", { name: "Search" })) };
}

// search opens the box, searches for tickets, and returns it with the requests that it makes.
async function search(me: object, ...sections: object[]) {
  const asked = answer("get", "/search", ({ query }) => ({ q: new URLSearchParams(query).get("q"), sections }));
  const { user, dialog } = await openSearch(me);
  await user.type(dialog.getByRole("searchbox"), "tickets");
  await dialog.findByRole("listbox", { name: "Search results" });
  return { user, dialog, asked };
}

const chosen = () => screen.getByRole("option", { selected: true });

it("says nothing about sites where there is only one", async () => {
  const { dialog, asked } = await search({}, section("pages", [page(1)]));
  expect(dialog.queryByRole("button", { name: /Site/ })).not.toBeInTheDocument();
  expect(dialog.getByText("Story")).toBeInTheDocument();
  expect(asked[0].query).not.toContain("site=");
});

it("finds the pages of one site, where there are several", async () => {
  const sites = [{ id: 1, name: "The Harbour Post" }, { id: 4, name: "Summer festival" }];
  const { user, dialog, asked } = await search({ sites }, section("pages", [page(1, { site: "Summer festival" }, { location: "Home › Music › Jazz" })]));
  expect(dialog.getByText("Story · Summer festival › Music › Jazz")).toBeInTheDocument();
  expect(asked[0].query).not.toContain("site=");
  await user.click(dialog.getByRole("button", { name: /Site/ }));
  await user.click(await screen.findByRole("option", { name: "Summer festival" }));
  await waitFor(() => expect(asked.at(-1)!.query).toContain("&site=4"));
  expect(dialog.getByRole("searchbox")).toHaveValue("tickets");
  await waitFor(() => expect(dialog.getByRole("searchbox")).toHaveFocus());
});

it("says where a page is, what visitors see of it, and why it was found", async () => {
  const { dialog } = await search(
    {},
    section("pages", [
      page(1, { snippet: "Nothing new" }),
      page(2, { title: "The «Tickets» of 1926" }, { location: "Home › Music", has_unpublished_changes: true }),
      page(3, { title: "Prices", snippet: "Nobody buys non-tickets, but everybody buys tickets at the gate" }, { live: false, review: "waiting", location: "Home" }),
      page(4, { title: "Backtickets" }, { live: false }),
    ])
  );
  const rows = dialog.getAllByRole("option");
  expect(rows.map((row) => row.textContent)).toEqual([
    "Tickets 1StoryPublished",
    "The «Tickets» of 1926Story · MusicUnpublished changes",
    "PricesStoryNobody buys non-tickets, but everybody buys tickets at the gateWaiting for review",
    "BackticketsStoryDraft",
  ]);
  expect(rows.map((row) => [...row.querySelectorAll("mark")].map((mark) => mark.textContent))).toEqual([["Tickets"], ["Tickets"], ["tickets", "tickets"], []]);
});

it("shows images as pictures, and all results of a kind when somebody asks for them", async () => {
  const few = [section("images", [1, 2, 3, 4].map(image), 9), section("pages", [page(1), page(2)])];
  const { user, dialog, asked } = await search({}, ...few);
  const all = answer("get", "/search", { q: "tickets", sections: [section("images", Array.from({ length: 9 }, (_, i) => image(i)), 9, { whole: true }), few[1]] });
  expect(dialog.getAllByRole("group").map((group) => group.textContent)).toEqual([expect.stringMatching(/^Images/), expect.stringMatching(/^Pages2/)]);
  expect(dialog.getByRole("status")).toHaveTextContent("9 images, 2 pages");
  expect(within(dialog.getByRole("group", { name: "Images" })).getByRole("option", { name: "Picture 1" }).querySelector("img")).toHaveAttribute("src", "/media/1.webp");
  expect(chosen()).toHaveAccessibleName("Picture 1"); // and not the line above it

  await user.keyboard("{ArrowUp}");
  expect(chosen()).toHaveAccessibleName("Show all 9 images");
  await user.keyboard("{Enter}");
  expect(await dialog.findByRole("option", { name: "Picture 8" })).toBeInTheDocument();
  expect(all[0].query).toContain("&all=images");
  expect(chosen()).toHaveAccessibleName("Show fewer images");
  await user.click(chosen());
  await waitFor(() => expect(dialog.queryByRole("option", { name: "Picture 8" })).not.toBeInTheDocument());
  expect(asked).toHaveLength(1);
  expect(dialog.getByRole("searchbox")).toHaveFocus();
});

it("says when there are more than it shows", async () => {
  const pages = Array.from({ length: 50 }, (_, i) => page(i + 1));
  const { user, dialog } = await search({}, section("pages", pages.slice(0, 4), 51));
  expect(dialog.getByRole("status")).toHaveTextContent("More than 50 pages");
  answer("get", "/search", { q: "tickets", sections: [section("pages", pages, 51, { whole: true })] });
  await user.click(dialog.getByRole("option", { name: "Show the first 50 pages" }));
  expect(await dialog.findByText("Only the first 50. Add a word to see fewer.")).toBeInTheDocument();
  expect(dialog.getAllByRole("option")).toHaveLength(51);
});

// The list may appear below a mouse that nobody touches, and Enter would open what lies there.
it("chooses with the mouse only when it moves", async () => {
  const { dialog } = await search({}, section("pages", [page(1), page(2), page(3)]));
  const [first, , third] = dialog.getAllByRole("option");
  fireEvent.mouseOver(third);
  fireEvent.mouseEnter(third);
  expect(chosen()).toBe(first);
  fireEvent.mouseMove(third);
  expect(chosen()).toBe(third);
});

it("does not open anything with the Enter key that ends a word in Japanese", async () => {
  const { dialog } = await search({}, section("pages", [page(1)]));
  fireEvent.keyDown(dialog.getByRole("searchbox"), { key: "Enter", isComposing: true });
  expect(screen.getByRole("dialog", { name: "Search" })).toBeInTheDocument();
  expect(window.location.pathname).not.toContain("/pages/1");
});

it("says when it does not work, and opens nothing then", async () => {
  const { user, dialog } = await search({}, section("pages", [page(1)]));
  answer("get", "/search", { error: "The index is broken." }, 400);
  await user.type(dialog.getByRole("searchbox"), " x");
  expect(await dialog.findByText("The index is broken.")).toBeVisible();
  expect(dialog.queryByRole("option")).not.toBeInTheDocument();
  await user.keyboard("{Enter}");
  expect(screen.getByRole("dialog", { name: "Search" })).toBeInTheDocument();
  expect(window.location.pathname).not.toContain("/pages/1");
});

it("shows what the account has opened last, but not the screen it is on", async () => {
  localStorage.setItem("gotail.opened.1", "/pages/3 /media/7 /documents/2 /snippets/authors/4");
  localStorage.setItem("gotail.opened.2", "/pages/99");
  answer("get", "/documents/2", { document: { id: 2, title: "Menu" }, fields: [] });
  const asked = answer("get", "/search/opened", { results: [page(3), image(7)] });
  const { dialog } = await openSearch({}, "/documents/2");
  expect(await dialog.findByRole("listbox", { name: "Opened last" })).toBeInTheDocument();
  expect(dialog.getAllByRole("option").map((row) => row.textContent)).toEqual(["Tickets 3StoryPublished", "Picture 7Image · 1600×1000"]);
  expect(new URLSearchParams(asked[0].query).getAll("at")).toEqual(["/pages/3", "/media/7", "/snippets/authors/4"]);
  expect(localStorage.getItem("gotail.opened.1")).toBe("/documents/2 /pages/3 /media/7 /snippets/authors/4");
});

it("says what it is for as long as nothing was opened", async () => {
  const { dialog } = await openSearch();
  expect(await dialog.findByText("Find pages, images and more.")).toBeInTheDocument();
  expect(dialog.queryByRole("listbox")).not.toBeInTheDocument();
});

it("goes on with the last search, where one was in the list", async () => {
  const { user } = await search({}, section("pages", [page(1), page(2), page(3)]));
  answer("get", "/search/opened", { results: [] });
  await user.keyboard("{ArrowDown}{Enter}");
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Search" })).not.toBeInTheDocument());
  expect(window.location.pathname).toMatch(/\/pages\/2$/);
  await user.keyboard("{Control>}k{/Control}");
  const again = within(await screen.findByRole("dialog", { name: "Search" }));
  expect(again.getByRole("searchbox")).toHaveFocus();
  expect(again.getByRole("searchbox")).toHaveValue("");
  expect(within(again.getByRole("group", { name: "Searched last" })).getByRole("option", { name: "tickets" })).toBe(chosen());
  await user.keyboard("{Enter}");
  expect(again.getByRole("searchbox")).toHaveValue("tickets");
  expect(chosen()).toHaveAccessibleName(/^Tickets 2/);
  await user.type(again.getByRole("searchbox"), " x"); // other words, and the first result again
  await waitFor(() => expect(chosen()).toHaveAccessibleName(/^Tickets 1/));
});
