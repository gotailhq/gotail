import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { currentPath, openAdmin } from "../test/admin";
import { answer, superuser } from "../test/server";
import { invalidateApi } from "./query";
import { router } from "./router";
import { lossOf } from "./uses";

afterEach(() => void vi.useRealTimers());

const image = { id: 5, title: "Crane", width: 400, height: 200, size: 9, mime: "image/png", file_url: "/crane.png", thumb_url: "", position: "50% 50%" };
const story = (n: number, more = {}) => ({ title: `Story ${n}`, type: "Story", url: `/pages/${n}`, is_page: true, live: true, ...more });
const stories = (count: number) => Array.from({ length: count }, (_, i) => story(i + 1));
const uses = (rows: object[] = [], more = {}) => ({ uses: rows, total: rows.length, hidden: 0, ...more });
const withTrash = { trash_days: 30 };

describe("the list on the screen of an image", () => {
  const open = async (found: object) => {
    answer("get", "/media/5", { image, fields: [] });
    answer("get", "/media/5/uses", found);
    const user = await openAdmin("/media/5", superuser, withTrash);
    return { user, card: (await screen.findByRole("heading", { name: "Used on" })).closest(".card") as HTMLElement };
  };

  it("leads to everything that shows it", async () => {
    answer("get", "/pages/2", { error: "not here" }, 404);
    const { user, card } = await open(uses([story(1), story(2, { is_draft: true }), story(3, { live: false }), { title: "", type: "Authors", url: "/snippets/authors/4" }]));
    expect((await within(card).findAllByRole("link")).map((link) => link.textContent)).toEqual(["Story 1StoryPublished", "Story 2StoryOnly in the draft", "Story 3StoryDraft", "(untitled)Authors"]);
    await user.click(within(card).getByRole("link", { name: /Story 2/ }));
    await waitFor(() => expect(currentPath()).toBe("/pages/2"));
  });

  it("has pages of five", async () => {
    const { user, card } = await open(uses(stories(7), { total: 9, hidden: 2 }));
    const shown = () => within(card).getAllByRole("link").map((link) => link.textContent!.replace("StoryPublished", ""));
    await within(card).findAllByRole("link");
    expect(shown()).toEqual(["Story 1", "Story 2", "Story 3", "Story 4", "Story 5"]);
    expect(card).toHaveTextContent("Used on11 places");
    expect(card).toHaveTextContent("Only the first 7 are listed. And 2 places that your group cannot see.");
    await user.click(within(card).getByRole("button", { name: "2" }));
    expect(shown()).toEqual(["Story 6", "Story 7"]);

    // The way back leads to the same place, and another image begins at its first page.
    answer("get", "/pages/6", { error: "not here" }, 404);
    await user.click(within(card).getByRole("link", { name: /Story 6/ }));
    await waitFor(() => expect(currentPath()).toBe("/pages/6"));
    await act(() => router.navigate("/media/5"));
    expect(await screen.findByRole("link", { name: /Story 6/ })).toBeInTheDocument();
    answer("get", "/media/8", { image: { ...image, id: 8 }, fields: [] });
    answer("get", "/media/8/uses", uses(stories(7)));
    await act(() => router.navigate("/media/8"));
    expect(await screen.findByRole("link", { name: /Story 1/ })).toBeInTheDocument();
  });

  it.each([
    [uses(), "It is not used anywhere."],
    [uses([], { hidden: 1 }), "1 place that your group cannot see."],
    [uses(stories(5)), "Story 5"],
  ])("says how it is: %#", async (found, text) => {
    const { card } = await open(found);
    await waitFor(() => expect(card).toHaveTextContent(text));
    expect(within(card).queryByRole("button")).not.toBeInTheDocument();
  });

  it("can be asked for again", async () => {
    let works = false;
    answer("get", "/media/5", { image, fields: [] });
    answer("get", "/media/5/uses", () => (works ? uses([story(1)]) : new Response("{}", { status: 400 })));
    const user = await openAdmin("/media/5");
    works = await screen.findByText(/This could not be loaded/).then(() => true);
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("link", { name: /Story 1/ })).toBeInTheDocument();
  });

  it("is not an old one after a change", async () => {
    let found = uses();
    answer("get", "/media", { images: [], total: 0 });
    await open(found);
    const asked = answer("get", "/media/5/uses", () => found);
    await act(() => router.navigate("/media"));
    found = uses([story(1)]);
    await act(() => invalidateApi("/pages"));
    await act(() => router.navigate("/media/5"));
    expect(await screen.findByRole("link", { name: /Story 1/ })).toBeInTheDocument();
    expect(asked).toHaveLength(1);
  });
});

describe("the question before a deletion", () => {
  const goes = " goes to the trash bin.";
  const back = "It can be restored for 30 days.";

  it.each([
    [uses(), "It is not used anywhere."],
    [uses([story(1)]), "It disappears from “Story 1”."],
    [uses(stories(3)), "It disappears from “Story 1”, “Story 2”, and “Story 3”."],
    [uses(stories(4), { hidden: 2 }), "It disappears from “Story 1”, “Story 2”, “Story 3”, and 3 more."],
    [uses([], { hidden: 2 }), "It disappears from 2 places that your group cannot see."],
  ])("tells what loses an image: %#", async (found, text) => {
    answer("get", "/media", { images: [image], total: 1 });
    const asked = answer("get", "/media/5/uses", found);
    const user = await openAdmin("/media", superuser, withTrash);
    const button = await screen.findByRole("button", { name: /^Delete/ });
    expect(asked).toHaveLength(0);
    await user.click(button);
    expect(await screen.findByRole("alertdialog")).toHaveTextContent(`Crane${goes} ${text} ${back}`);
  });

  it("tells where links to a document are", async () => {
    answer("get", "/documents/7", { document: { id: 7, title: "Menu", size: 5, mime: "text/plain", file_url: "/media/menu.txt" }, fields: [] });
    answer("get", "/documents/7/uses", uses([story(1), story(2)]));
    const user = await openAdmin("/documents/7", superuser, withTrash);
    await user.click(await screen.findByRole("button", { name: /^Delete/ }));
    expect(await screen.findByRole("alertdialog")).toHaveTextContent(`Menu${goes} Links to it in “Story 1” and “Story 2” stop working. ${back}`);
  });

  it("tells it for several pages at once", async () => {
    const row = (id: number, title: string) => ({ id, title, type: "models.Story", type_label: "Story", live: false, numchild: 0 });
    answer("get", "/pages", { rows: [row(5, "Boats"), row(6, "Quay")], total: 2, crumbs: [{ label: "Pages" }] });
    const asked = answer("get", "/pages/uses", ({ query }) => (query.includes(",") ? uses([story(1)]) : uses()));
    const user = await openAdmin("/pages", superuser, withTrash);
    await user.click(await screen.findByRole("checkbox", { name: "Select Boats" }));
    await user.click(screen.getByRole("button", { name: /^Delete/ }));
    const question = await screen.findByRole("alertdialog");
    expect(question).toHaveTextContent(`Boats${goes.slice(0, -1)}, with everything below it. ${back}`);
    await user.click(within(question).getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("checkbox", { name: "Select Quay" }));
    await user.click(screen.getByRole("button", { name: /^Delete/ }));
    expect(await screen.findByRole("alertdialog", { name: "Delete 2 pages?" })).toHaveTextContent("Boats and Quay go to the trash bin, with everything below them. Links to them in “Story 1” stop working. They can be restored for 30 days.");
    expect(asked.map((r) => r.query)).toEqual(["?ids=5", "?ids=5,6"]);
  });

  it("does not wait for ever", async () => {
    answer("get", "/media/5/uses", () => new Promise<Response>(() => {}));
    vi.useFakeTimers();
    const words = lossOf("image", "/media/5/uses");
    await vi.advanceTimersByTimeAsync(3000);
    expect(await words).toBe("Pages that show it lose it.");
  });
});

describe("an entry", () => {
  const open = async (pickable: boolean, found: object) => {
    answer("get", "/snippet-types", { types: [{ table: "authors", display_name: "Authors", icon: null, direct: false, pickable }] });
    answer("get", "/snippets/authors/4", { title: "Ada", type_name: "Authors", fields: [] });
    answer("get", "/snippets/authors/4/uses", found);
    const user = await openAdmin("/snippets/authors/4", superuser, withTrash);
    await user.click(await screen.findByRole("button", { name: /^Delete/ }));
    return screen.findByRole("alertdialog");
  };

  it("says when nothing has picked it", async () => {
    expect(await open(true, uses())).toHaveTextContent("Ada goes to the trash bin. It is not picked anywhere. It can be restored for 30 days.");
    expect(screen.getByRole("heading", { name: "Used on", hidden: true })).toBeInTheDocument();
  });

  it("says nothing when only the code of the project shows it", async () => {
    expect(await open(false, uses())).toHaveTextContent("Ada goes to the trash bin. It can be restored for 30 days.");
    expect(screen.queryByRole("heading", { name: "Used on", hidden: true })).not.toBeInTheDocument();
  });

  it("is used where a block of the project shows it", async () => {
    expect(await open(false, uses([story(1)]))).toHaveTextContent("It disappears from “Story 1”.");
    expect(screen.getByRole("heading", { name: "Used on", hidden: true })).toBeInTheDocument();
  });
});
