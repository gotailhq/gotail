import { act, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { currentPath, openAdmin } from "../test/admin";
import { answer, superuser } from "../test/server";
import { formatDateTime, formatMoment } from "./format";
import { invalidateApi } from "./query";
import { momentOf, quickTimes } from "./schedule";
import { Gliding } from "./ui";

const inHours = (n: number) => new Date(Date.now() + n * 3_600_000 + 60_000).toISOString().replace(/\.\d+/, "");
const soon = () => inHours(3 * 24); // "in 3 days"
const over = "2020-01-01T08:00:00Z";
const why = "Yann set this time, and may not publish any more. Somebody else has to publish the page or choose another time.";

const news = ({ headline = "Old", version = "1", published = null as string | null, ...page }: Record<string, any> = {}) => ({
  page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0, ...page },
  crumbs: [{ label: "All pages", url: "/pages" }, { label: "News" }],
  fields: [{ name: "headline", label: "Headline", kind: "text", value: headline }],
  version,
  published,
});
const scheduled = (at: string, more = {}) => ({ schedule: { at, set_by: "Yann", set_at: new Date().toISOString(), own: false, ...more } });

const banner = () => screen.queryByRole("region", { name: "Schedule" });
// message is all that one message says, with its button.
const message = async (title: string) => (await screen.findByText(title)).closest("[data-slot=toast]")!.textContent;
const editor = { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit"] };
type User = Awaited<ReturnType<typeof openAdmin>>;

async function edit(user: User) {
  await user.type(await screen.findByLabelText("Headline"), "er");
  await user.click(screen.getByRole("button", { name: "Save draft" }));
}

async function choose(user: User, item: string) {
  await user.click(await screen.findByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: new RegExp(`^${item}`) }));
}

describe("the place of a banner", () => {
  const { animate } = Element.prototype;
  afterEach(() => {
    vi.restoreAllMocks();
    Element.prototype.animate = animate;
  });
  const draw = (children: string | false) => <Gliding>{children}</Gliding>;

  it("closes and opens slowly, so that the form below does not jump", () => {
    vi.spyOn(window, "matchMedia").mockReturnValue({ matches: false } as MediaQueryList);
    const glides: { heights: unknown[]; end: () => void }[] = [];
    Element.prototype.animate = function (frames: any) {
      const glide = { cancel() {}, onfinish: () => {} };
      glides.push({ heights: frames.map((f: Keyframe) => f.height), end: () => act(() => glide.onfinish()) });
      return glide as unknown as Animation;
    };
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(142);
    const { container, rerender } = render(draw("Goes live"));
    expect(glides).toEqual([]);

    rerender(draw(false));
    expect(container).toHaveTextContent("Goes live"); // on its way out, and out of reach
    expect(container.firstChild).toHaveAttribute("inert");
    glides[0].end();
    expect(container).toBeEmptyDOMElement();

    rerender(draw("Goes live again"));
    expect(container).toHaveTextContent("Goes live again");
    glides[1].end();
    expect(container).toHaveTextContent("Goes live again");
    expect(glides.map((g) => g.heights)).toEqual([["142px", 0], [0, "142px"]]);
  });

  it("closes at once for whoever wants less motion", () => {
    const { container, rerender } = render(draw("Goes live"));
    rerender(draw(false));
    expect(container).toBeEmptyDOMElement();
  });

  it("gives the keyboard to the title of the screen when it closes", async () => {
    let page = news(scheduled(soon()));
    answer("get", "/pages/5", () => page);
    answer("post", "/pages/5/unschedule", () => {
      page = news();
      return {};
    });
    const user = await openAdmin("/pages/5");
    (await screen.findByRole("button", { name: "Cancel schedule" })).focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(banner()).not.toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "News" })).toHaveFocus();
  });
});

it("offers tomorrow and next Monday, and each day only once", () => {
  const at = (now: Date) => quickTimes(now).map((t) => `${t.label} = ${t.at}`);
  expect(at(new Date(2026, 11, 31, 23, 59))).toEqual(["Tomorrow, 9:00 AM = 2027-01-01T09:00:00", "Next Monday, 9:00 AM = 2027-01-04T09:00:00"]);
  expect(at(new Date(2027, 0, 4, 8, 0))).toEqual(["Tomorrow, 9:00 AM = 2027-01-05T09:00:00", "Next Monday, 9:00 AM = 2027-01-11T09:00:00"]);
  expect(at(new Date(2027, 0, 3, 12, 0))).toEqual(["Tomorrow, 9:00 AM = 2027-01-04T09:00:00"]);
});

it("reads a time as one of the browser, once the year is complete", () => {
  expect(momentOf("2027-01-03T09:00:00")).toBe(new Date(2027, 0, 3, 9).toISOString());
  expect(momentOf("0202-01-03T09:00:00")).toBe("");
  expect(momentOf("")).toBe("");
});

it("publishes later, with the edits that were not saved yet", async () => {
  let page = news();
  answer("get", "/pages/5", () => page);
  answer("put", "/pages/5", ({ body }) => (page = news({ headline: body.headline, version: "2" })));
  const sent = answer("post", "/pages/5/schedule", ({ body }) => {
    page = news({ headline: "Older", version: "2", ...scheduled(body.at, { own: true }) });
    return {};
  });
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByLabelText("Headline"), "er");
  await choose(user, "Publish later");
  const dialog = within(await screen.findByRole("dialog"));
  const [tomorrow, monday] = quickTimes(new Date());
  const last = monday ?? tomorrow;
  await user.click(dialog.getByRole("button", { name: last.label }));
  expect(dialog.getByRole("button", { name: last.label })).toHaveAttribute("aria-pressed", "true");
  await user.click(dialog.getByRole("button", { name: "Publish later" }));

  await waitFor(() => expect(sent).toEqual([{ query: "?version=2", body: { at: momentOf(last.at) } }]));
  await waitFor(() => expect(banner()).toHaveTextContent(/^Goes live in \d+ (hours|days)/));
  expect(banner()).toHaveTextContent(`${formatMoment(momentOf(last.at))}. You set this just now. An edit cancels it.`);
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});

it("says in the dialog why a time was refused", async () => {
  answer("get", "/pages/5", news());
  answer("post", "/pages/5/schedule", { error: "Headline is required." }, 400);
  const user = await openAdmin("/pages/5");
  await choose(user, "Publish later");
  await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Publish later" }));
  expect(await within(screen.getByRole("dialog")).findByRole("alert")).toHaveTextContent("Headline is required.");
});

describe("the message after an edit", () => {
  // serve is a page that somebody else schedules while it is open here.
  function serve(at: string) {
    let page = news();
    const puts = answer("put", "/pages/5", ({ body }) => {
      page = news({ headline: body.headline, version: String(Number(page.version) + 1) });
      return page.version === "2" ? { ...page, unscheduled: at } : page;
    });
    answer("get", "/pages/5", () => page);
    answer("get", "/dashboard", {});
    const sent = answer("post", "/pages/5/schedule", () => {
      page = { ...page, page: { ...page.page, ...scheduled(at) } as typeof page.page };
      return {};
    });
    return { puts, sent, change: (values: object) => (page = news(values)) };
  }
  const text = (at: string) => `It no longer goes live on ${formatDateTime(at)}.`;

  it("schedules the page again, in the version that was saved", async () => {
    const at = soon();
    const { puts, sent } = serve(at);
    const user = await openAdmin("/pages/5");
    await edit(user);
    expect(await screen.findByText(text(at))).toBeInTheDocument();
    await user.type(screen.getByLabelText("Headline"), " and half a sen");
    await user.click(screen.getByRole("button", { name: "Schedule again" }));
    await waitFor(() => expect(banner()).toHaveTextContent("Goes live in 3 days"));
    expect(sent).toEqual([{ query: "?version=2", body: { at } }]);
    expect(puts).toHaveLength(1);
    expect(screen.getByLabelText("Headline")).toHaveValue("Older and half a sen");
    expect(screen.getByText("Unsaved edits")).toBeInTheDocument();
  });

  it("goes on with what was saved last", async () => {
    const at = soon();
    const { sent } = serve(at);
    const user = await openAdmin("/pages/5");
    await edit(user);
    await screen.findByText(text(at));
    await edit(user);
    await waitFor(() => expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "Schedule again" }));
    await waitFor(() => expect(sent).toEqual([{ query: "?version=3", body: { at } }]));
  });

  it("does not schedule what somebody else has saved since", async () => {
    const at = soon();
    const { sent, change } = serve(at);
    const user = await openAdmin("/pages/5");
    await edit(user);
    await screen.findByText(text(at));
    change({ headline: "Not finished", version: "3" });
    await act(() => invalidateApi("/pages/5"));
    expect(await screen.findByDisplayValue("Not finished")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Schedule again" }));
    await waitFor(() => expect(sent).toEqual([{ query: "?version=2", body: { at } }])); // which the server refuses
  });

  it("does not bring back edits that were thrown away", async () => {
    const at = soon();
    const { puts, sent } = serve(at);
    const user = await openAdmin("/pages/5");
    await edit(user);
    await screen.findByText(text(at));
    await user.type(screen.getByLabelText("Headline"), " thrown away");
    await user.click(screen.getByRole("link", { name: "Dashboard" }));
    await user.click(await screen.findByRole("button", { name: "Discard changes" }));
    await waitFor(() => expect(currentPath()).toBe("/"));
    await user.click(screen.getByRole("button", { name: "Schedule again" }));
    expect(await screen.findByText("Page scheduled")).toBeInTheDocument();
    expect(sent).toEqual([{ query: "?version=2", body: { at } }]);
    expect(puts).toHaveLength(1);
  });

  it.each([
    [412, "This has changed since you opened it. Please look at it again.", "This has changed since you opened it. Please look at it again."],
    [404, "page not found", "This page has been deleted."],
  ])("says why it could not be scheduled again: %d", async (status, error, says) => {
    const at = soon();
    serve(at);
    answer("post", "/pages/5/schedule", { error }, status);
    const user = await openAdmin("/pages/5");
    await edit(user);
    await user.click(await screen.findByRole("button", { name: "Schedule again" }));
    expect(await screen.findByText(says)).toBeInTheDocument();
  });

  it("stays in reach when others come after it, and the same words come only once", async () => {
    const at = soon();
    serve(at);
    const user = await openAdmin("/pages/5");
    await edit(user);
    await screen.findByText(text(at));
    for (let i = 0; i < 4; i++) await user.click(screen.getByRole("button", { name: "Save draft" }));
    expect(await screen.findAllByText("No changes to save")).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Schedule again" }).closest("[data-slot=toast]")).toHaveAttribute("data-expanded", "true");
  });

  it.each([
    ["a time that is over", over, superuser],
    ["anything to somebody who may not publish", soon(), editor],
  ])("does not offer %s again", async (_, at, user) => {
    serve(at);
    await edit(await openAdmin("/pages/5", user));
    expect(await screen.findByText(text(at))).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Schedule again" })).not.toBeInTheDocument();
  });

  it("is the same when an older version comes back", async () => {
    const at = soon();
    const { sent, change } = serve(at);
    const version = (id: number) => ({ id, created_by: "Ada", created_at: "2026-12-14T09:00:00Z", status: "draft" });
    answer("get", "/pages/5/revisions", { title: "News", crumbs: [], rows: [version(2), version(1)], total: 2, page: 1, per_page: 20 });
    answer("get", "/pages/5/revisions/diff", { changes: [{ label: "Title", status: "changed", old: "One", new: "Two" }] });
    answer("post", "/pages/5/revisions/1/restore", { unscheduled: at });
    const user = await openAdmin("/pages/5/revisions");
    await user.click(await screen.findByRole("button", { name: "Restore" }));
    await user.click(await screen.findByRole("button", { name: "Restore this version" }));
    expect(await screen.findByText("Version restored as the draft")).toBeInTheDocument();
    expect(screen.getByText(text(at))).toBeInTheDocument();
    await screen.findByDisplayValue("Old");
    change({ headline: "Not finished", version: "2" });
    await act(() => invalidateApi("/pages/5"));
    await screen.findByDisplayValue("Not finished");
    await user.click(screen.getByRole("button", { name: "Schedule again" }));
    await waitFor(() => expect(sent).toEqual([{ query: "?version=1", body: { at } }]));
  });
});

it("cancels the schedule", async () => {
  let page = news(scheduled(soon()));
  answer("get", "/pages/5", () => page);
  answer("post", "/pages/5/unschedule", () => {
    page = news();
    return {};
  });
  const user = await openAdmin("/pages/5");
  expect(await screen.findByRole("region", { name: "Schedule" })).toHaveTextContent("Yann set this just now. An edit cancels it.");
  await user.click(screen.getByRole("button", { name: "Cancel schedule" }));
  await waitFor(() => expect(banner()).not.toBeInTheDocument());
  expect(screen.getByText("Schedule cancelled")).toBeInTheDocument();
});

describe("a planned page", () => {
  const review = { status: "waiting", submitted_by: "Ines", submitted_at: "2026-12-01T09:00:00Z", own: false };
  const reviewBanner = () => screen.queryByRole("region", { name: "Review" });

  it("waits for no review until its time is cancelled", async () => {
    let page = { ...news(scheduled(soon())), review };
    answer("get", "/pages/5", () => page);
    answer("post", "/pages/5/unschedule", () => {
      page = { ...news(), review };
      return {};
    });
    const user = await openAdmin("/pages/5");
    await screen.findByRole("region", { name: "Schedule" });
    expect(reviewBanner()).not.toBeInTheDocument();
    expect(screen.queryByText("Waiting for review")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Cancel schedule" }));
    await waitFor(() => expect(reviewBanner()).toHaveTextContent("Ines asks for a review"));
    expect(screen.getByText("Waiting for review")).toBeInTheDocument();
  });

  it("waits for one again when it could not go live", async () => {
    answer("get", "/pages/5", { ...news(scheduled(over, { failure: why })), review });
    await openAdmin("/pages/5");
    expect(await screen.findByRole("region", { name: "Review" })).toBeInTheDocument();
    expect(banner()).toHaveTextContent("Could not go live");
  });

  it("is not submitted for a review", async () => {
    let page = news(scheduled(soon()));
    answer("get", "/pages/5", () => page);
    await openAdmin("/pages/5", editor);
    await screen.findByRole("region", { name: "Schedule" });
    expect(screen.queryByRole("button", { name: "Submit for review" })).not.toBeInTheDocument();
    page = news();
    await act(() => invalidateApi("/pages/5"));
    expect(await screen.findByRole("button", { name: "Submit for review" })).toBeInTheDocument();
  });

  it("says before its draft is discarded that it no longer goes live", async () => {
    const at = soon();
    answer("get", "/pages/5", { ...news({ live: true, has_unpublished_changes: true, ...scheduled(at) }), review });
    await choose(await openAdmin("/pages/5"), "Discard draft");
    expect((await screen.findByRole("alertdialog")).textContent).toContain(`The draft stays in the history. It no longer goes live on ${formatDateTime(at)}.`);
  });

  it.each([
    ["an edit", {}, true],
    ["an edit of a page that was live by then", { live: true, published: "2026-12-26T09:00:00Z" }, false],
    ["an edit, and another time", scheduled(soon()), false],
  ])("tells whoever looks at it when somebody else has cancelled it: %s", async (_, now, tells) => {
    const at = soon();
    let page: object = news(scheduled(at));
    answer("get", "/pages/5", () => page);
    await openAdmin("/pages/5");
    await screen.findByRole("region", { name: "Schedule" });
    page = { ...news({ version: "2", ...now }), changed: { by: "Yann", at: "", own: false } };
    await act(() => invalidateApi("/pages/5"));
    const says = "Yann changed this page. This is the new version.";
    expect(await message(says)).toBe(says + (tells ? `It no longer goes live on ${formatDateTime(at)}.` : ""));
  });

  it("says so also beside unsaved edits", async () => {
    const at = soon();
    let page: object = news(scheduled(at));
    answer("get", "/pages/5", () => page);
    const user = await openAdmin("/pages/5");
    await user.type(await screen.findByLabelText("Headline"), "er");
    page = { ...news({ version: "2" }), changed: { by: "Yann", at: new Date().toISOString(), own: false } };
    await act(() => invalidateApi("/pages/5"));
    expect(await screen.findByText(/^Yann changed this page just now/)).toHaveTextContent(`Yann changed this page just now. It no longer goes live on ${formatDateTime(at)}.`);
  });
});

it("shows why a page could not go live, and to everybody", async () => {
  answer("get", "/pages/5", news({ live: true, has_unpublished_changes: true, ...scheduled(over, { failure: why }) }));
  await openAdmin("/pages/5", editor);
  const region = await screen.findByRole("region", { name: "Schedule" });
  expect(region).toHaveTextContent(`The changes could not go live on ${formatMoment(over)}`);
  expect(region).toHaveTextContent(why);
  expect(within(region).queryByRole("button")).not.toBeInTheDocument();
});

it("says before the time that a page cannot go live, and offers that time to somebody else", async () => {
  const at = soon();
  answer("get", "/pages/5", news(scheduled(at, { failure: why })));
  const sent = answer("post", "/pages/5/schedule", {});
  const user = await openAdmin("/pages/5");
  const region = await screen.findByRole("region", { name: "Schedule" });
  expect(region).toHaveTextContent(`Cannot go live on ${formatMoment(at)}`);
  expect(within(region).getAllByRole("button").map((b) => b.textContent)).toEqual(["Publish now", "Choose another time", "Cancel schedule"]);
  await user.click(within(region).getByRole("button", { name: "Choose another time" }));
  await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Publish later" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(new Date(sent[0].body.at).getTime()).toBe(Math.floor(new Date(at).getTime() / 60_000) * 60_000);
});

it("stays above the form at its time, and says when the page has gone live", async () => {
  const at = new Date(Date.now() - 1000).toISOString();
  let page = news(scheduled(at));
  answer("get", "/pages/5", () => page);
  await openAdmin("/pages/5");
  expect(await screen.findByRole("region", { name: "Schedule" })).toHaveTextContent("Goes live any moment now");

  page = news({ live: true, url: "/news", published: new Date().toISOString() });
  await act(() => invalidateApi("/pages/5"));
  await waitFor(() => expect(banner()).toHaveTextContent("Went live just now"));
  expect(banner()).toHaveTextContent(`${formatMoment(at)}. Yann set this just now. Visitors see it now.`);
  expect(within(banner()!).getByRole("status")).toHaveTextContent("The page is live now.");
  expect(within(banner()!).getAllByRole("button").map((b) => b.textContent)).toEqual(["View page"]);

  page = news({ live: true, has_unpublished_changes: true, version: "2", published: page.published });
  await act(() => invalidateApi("/pages/5"));
  await waitFor(() => expect(banner()).not.toBeInTheDocument()); // visitors do not see the new draft
});

it("does not take a page that was published by hand for one that has gone live by itself", async () => {
  let page = news(scheduled(new Date(Date.now() - 1000).toISOString()));
  answer("get", "/pages/5", () => page);
  await openAdmin("/pages/5");
  await screen.findByRole("region", { name: "Schedule" });
  page = news(); // an edit has cancelled it in the last moment
  await act(() => invalidateApi("/pages/5"));
  await waitFor(() => expect(banner()).not.toBeInTheDocument());
  page = news({ live: true, published: new Date().toISOString() });
  await act(() => invalidateApi("/pages/5"));
  await screen.findByText("Published");
  expect(banner()).not.toBeInTheDocument();
});

it("says nothing about the time when somebody has published the page before it", async () => {
  let page = news(scheduled(soon()));
  answer("get", "/pages/5", () => page);
  answer("post", "/pages/5/publish", () => {
    page = news({ live: true, published: new Date().toISOString() });
    return {};
  });
  const user = await openAdmin("/pages/5");
  await user.click(await screen.findByRole("button", { name: "Publish now" }));
  await waitFor(() => expect(banner()).not.toBeInTheDocument());
  expect(await message("Page published")).toBe("Page published");
});

it("is in the lists, with how long it takes, and the time and who has set it for whoever asks", async () => {
  const at = soon();
  const rows = [news({ id: 5, ...scheduled(at) }).page, news({ id: 6, title: "Broken", ...scheduled(over, { failure: why }) }).page];
  answer("get", "/pages", { rows, total: 2, crumbs: [] });
  await openAdmin("/pages");
  const details = `${formatDateTime(at)}, set by Yann`;
  expect(await screen.findByTitle(details)).toHaveTextContent(`Live in 3 days, ${details}`); // the details are for screen readers
  expect(screen.getByTitle(why)).toHaveTextContent(`Could not go live, ${why}`);
});

it("takes the place of the label for changes in the lists, and so does a review", async () => {
  const at = soon();
  const changed = { live: true, has_unpublished_changes: true };
  const labels: [string, object, string[]][] = [
    ["Draft", {}, ["Draft"]],
    ["Planned draft", scheduled(at), ["Draft", "Live in 3 days"]],
    ["Changed", changed, ["Published", "Unpublished changes"]],
    ["Planned", { ...changed, ...scheduled(at) }, ["Published", "Updates in 3 days"]],
    ["Asked and planned", { review: "waiting", ...scheduled(at) }, ["Draft", "Live in 3 days"]],
    ["Broken", { ...changed, ...scheduled(over, { failure: why }) }, ["Published", "Could not go live"]],
    ["Asked", { ...changed, review: "waiting" }, ["Published", "Waiting for review"]],
    ["Sent back", { ...changed, review: "rejected" }, ["Published", "Sent back"]],
  ];
  answer("get", "/pages", { rows: labels.map(([title, more], i) => news({ id: i + 5, title, ...more }).page), total: labels.length, crumbs: [] });
  await openAdmin("/pages");
  await screen.findByText("Planned draft");
  for (const [title, , want] of labels) {
    const row = screen.getAllByRole("row").find((r) => within(r).queryByText(title, { selector: "a, a *" }))!;
    expect([...row.querySelectorAll(".chip")].map((c) => c.textContent!.split(", ")[0]), title).toEqual(want);
  }
});

it("is on the dashboard, with what could not go live", async () => {
  const at = soon();
  const row = (id: number, title: string, schedule: object) => ({ ...news({ id, title, ...schedule }).page, location: "Home" });
  const edited = [{ ...row(5, "News", scheduled(at)), edited_by: "Yann", edited_at: new Date().toISOString() }];
  answer("get", "/dashboard", { edited, scheduled: [row(6, "Broken", scheduled(over, { failure: why })), row(5, "News", scheduled(at))] });
  await openAdmin("/");
  const table = within(await screen.findByRole("table", { name: "Goes live next" }));
  const rows = table.getAllByRole("row").slice(1).map((r) => r.textContent);
  expect(rows).toEqual(["BrokenHome" + "Yann" + "Could not go live" + why, "NewsHome" + "Yann" + "in 3 days" + formatDateTime(at)]);
  expect(screen.getByRole("table", { name: "Recently edited pages" })).toHaveTextContent("Live in 3 days");
});

// What was cancelled comes from the server, and not from what this screen knew before.
it.each([
  ["tells of a schedule that somebody else has just set", {}, true],
  ["does not call off what has happened already", scheduled(soon()), false],
])("taking a page offline %s", async (_, before, tells) => {
  const at = soon();
  answer("get", "/pages/5", news({ live: true, has_unpublished_changes: true, ...before }));
  answer("post", "/pages/5/unpublish", tells ? { unscheduled: at } : {});
  await choose(await openAdmin("/pages/5"), "Unpublish");
  expect(await message("Page unpublished")).toBe("Page unpublished" + (tells ? `It no longer goes live on ${formatDateTime(at)}.` + "Schedule again" : ""));
});

it("says so when a publish was refused, whose edits are saved", async () => {
  const at = soon();
  let page = news({ live: true, has_unpublished_changes: true, ...scheduled(at) });
  answer("get", "/pages/5", () => page);
  answer("put", "/pages/5", ({ body }) => ({ ...(page = news({ live: true, headline: body.headline, version: "2" })), unscheduled: at }));
  answer("post", "/pages/5/publish", { error: "not today" }, 400);
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByLabelText("Headline"), "er");
  await choose(user, "Publish changes");
  expect(await screen.findByText(`It no longer goes live on ${formatDateTime(at)}.`)).toBeInTheDocument();
  expect(screen.getByText("Draft saved")).toBeInTheDocument();
});

it.each([
  [[{ id: 5 }], "1 page unpublished"],
  [[{ id: 5, unscheduled: over }], `1 page unpublishedIt no longer goes live on ${formatDateTime(over)}.`],
  [[{ id: 5, unscheduled: over }, { id: 6 }], "2 pages unpublishedOne of them no longer goes live by itself."],
  [[{ id: 5, unscheduled: over }, { id: 6, unscheduled: over }], "2 pages unpublishedThey no longer go live by themselves."],
  [[{ id: 5, unscheduled: over }, { id: 6, unscheduled: over }, { id: 7 }], "3 pages unpublished2 of them no longer go live by themselves."],
])("says after unpublishing several pages that they no longer go live: %j", async (results, says) => {
  answer("get", "/pages", { rows: [news({ live: true }).page], total: 1, crumbs: [] });
  answer("post", "/pages/bulk", { results: results.map((r) => ({ title: "News", ok: true, ...r })) });
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("checkbox", { name: "Select News" }));
  await user.click(screen.getByRole("button", { name: "Unpublish" }));
  expect(await message(says.match(/^\d pages? unpublished/)![0])).toBe(says);
});
