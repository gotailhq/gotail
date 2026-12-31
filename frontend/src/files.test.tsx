import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { openAdmin, seen } from "../test/admin";
import { answer, superuser } from "../test/server";
import { setMaxUpload } from "./api";
import { formatTime, shortDay } from "./format";

beforeAll(() => {
  URL.createObjectURL = () => "blob:new"; // jsdom has none
  URL.revokeObjectURL = () => {};
});
afterEach(() => {
  vi.unstubAllGlobals();
  setMaxUpload(0);
});

const image = { id: 5, title: "Crane", alt_text: "", width: 400, height: 200, size: 2048, mime: "image/png", file_url: "/media/crane.png", thumb_url: "/media/small.webp", position: "50% 50%" };
const fields = (alt = "", point = "300,40") => [
  { name: "title", label: "Title", kind: "text", value: "Crane", required: true },
  { name: "alt_text", label: "Alt text", kind: "text", value: alt },
  { name: "focal_point", label: "Focal point", kind: "focal_point", value: point },
];
const former = (id: number, more = {}) => ({ id, url: `/admin/api/media/5/former/${id}`, name: `old ${id}.png`, width: 80, height: 40, size: 1024, mime: "image/png", by: "Ada", until: new Date().toISOString(), ...more });
const uses = (pages: number, others = 0, hidden = 0) => ({
  uses: [...Array(pages)].map((_, i) => ({ title: `Story ${i}`, type: "Story", url: `/pages/${i}`, is_page: true, live: true })).concat([...Array(others)].map((_, i) => ({ title: `Ada ${i}`, type: "Author", url: `/snippets/authors/${i}`, is_page: false, live: false }))),
  total: pages + others,
  hidden,
});
const fileOf = (name: string, type = "image/png", size?: number) => Object.defineProperties(new File(["x"], name, { type }), size ? { size: { value: size } } : {});

// uploads answers what is sent with a file, and notes the addresses.
function uploads(reply: () => Response) {
  const sent: string[] = [];
  const real = window.fetch;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (!(init?.body instanceof FormData)) return real(url, init);
    sent.push(`${url} ${(init.body.get("file") as File).name}`);
    return reply();
  });
  return sent;
}

// choose is what the dialog of the browser does. A click would be one beside our own.
async function choose(file: File) {
  fireEvent.change(await screen.findByLabelText("Another file"), { target: { files: [file] } });
  return within(await screen.findByRole("dialog"));
}

it("a new file leaves the texts that somebody is writing alone, and Undo brings the old one back", async () => {
  let now: object = { image, fields: fields(), former: [] };
  answer("get", "/media/5", () => now as never);
  answer("get", "/media/5/uses", uses(3));
  const after = { ...image, width: 90, height: 90, file_url: "/media/crane_2.png" };
  const sent = uploads(() => Response.json((now = { image: after, fields: fields("", ""), former: [former(7)] })));
  const used = answer("post", "/media/5/former/7/use", () => (now = { image, fields: fields(), former: [former(8)] }) as never);
  const user = await openAdmin("/media/5", superuser, { trash_days: 30 });
  await user.type(await screen.findByRole("textbox", { name: "Alt text" }), "A crane");
  screen.getByRole("slider", { name: "Focal point" }).focus();
  await user.keyboard("{ArrowRight}"); // which is about the old picture
  expect(screen.queryByRole("button", { name: "History" })).not.toBeInTheDocument();

  const dialog = await choose(fileOf("new crane.jpg", "image/jpeg"));
  expect(dialog.getByRole("heading")).toHaveTextContent("Replace “Crane”?");
  expect(dialog.getByText("new crane.jpg")).toBeInTheDocument();
  expect(dialog.getByText("3 pages will show the new picture right away. Title and alt text stay the same, and the old picture stays in the history. The focal point goes back to the middle.")).toBeInTheDocument();
  await user.click(dialog.getByRole("button", { name: "Replace file" }));
  expect(await screen.findByText("File replaced")).toBeInTheDocument();
  expect(sent).toEqual(["/admin/api/media/5/file new crane.jpg"]);
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(await screen.findByText(/^90×90/)).toBeInTheDocument();
  expect(screen.getByRole("textbox", { name: "Alt text" })).toHaveValue("A crane");
  expect(screen.getByText("Unsaved edits")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Use the middle" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "History" })).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Undo" }));
  expect(await screen.findByText("The earlier picture is back")).toBeInTheDocument();
  expect(used).toHaveLength(1);
  expect(await screen.findByText(/^400×200/)).toBeInTheDocument();
  expect(screen.getByRole("textbox", { name: "Alt text" })).toHaveValue("A crane");
});

// The trash bin was switched off, or the file was lost. What is still in the history is older.
it("Undo is only offered when the file from before was kept", async () => {
  answer("get", "/media/5", { image, fields: fields(), former: [former(6)] });
  answer("get", "/media/5/uses", uses(0));
  uploads(() => Response.json({ image: { ...image, width: 90 }, fields: fields("", ""), former: [former(6)] }));
  const user = await openAdmin("/media/5", superuser, { trash_days: 0 });
  await user.click((await choose(fileOf("new.png"))).getByRole("button", { name: "Replace file" }));
  expect(await screen.findByText("File replaced")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Undo" })).not.toBeInTheDocument();
});

it.each([
  [uses(0), 30, "", "stays in the history"],
  [uses(1), 1, "1 page will show the new picture right away. ", "stays in the history"],
  [uses(2, 1), -1, "2 pages and 1 other place will show the new picture right away. ", "stays in the history"],
  [uses(0, 1, 2), 0, "3 places will show the new picture right away. ", "will be deleted for good"],
  [{ ...uses(2), total: 1200 }, 30, "1200 places will show the new picture right away. ", "stays in the history"],
  [null, 30, "Every page that uses it will show the new picture right away. ", "stays in the history"],
])("the question says what gets the new file, and where the old one goes (%#)", async (used, days, reach, kept) => {
  answer("get", "/media/5", { image, fields: fields("", "") });
  if (used) answer("get", "/media/5/uses", used);
  else answer("get", "/media/5/uses", { error: "no" }, 400);
  await openAdmin("/media/5", superuser, { trash_days: days });
  if (used) await waitFor(() => expect(screen.getByText("Used on").closest(".card")?.querySelector(".late")).not.toBeInTheDocument());
  const dialog = await choose(fileOf("new.png"));
  expect(dialog.getByText(`${reach}Title and alt text stay the same, and the old picture ${kept}.`)).toBeInTheDocument();
});

it("a file that the browser can refuse is not sent, and another one can be chosen", async () => {
  answer("get", "/media/5", { image, fields: fields() });
  answer("get", "/media/5/uses", uses(0));
  setMaxUpload(1000);
  let reply = () => Response.json({ error: "This is not a JPEG, PNG, GIF, WebP or SVG image." }, { status: 400 });
  const sent = uploads(() => reply());
  const user = await openAdmin("/media/5", superuser, { max_upload_size: 1000 });
  for (const [file, why] of [
    [fileOf("logo.svg", "image/svg+xml"), "An SVG cannot take the place of a photo."],
    [fileOf("large.png", "image/png", 2000), "File is too large. The limit is 1000 B."],
  ] as const) {
    const dialog = await choose(file);
    expect(dialog.getByRole("alert")).toHaveTextContent(why);
    expect(dialog.queryByRole("button", { name: "Replace file" })).not.toBeInTheDocument();
    expect(dialog.getByRole("button", { name: "Choose another file" })).toBeEnabled();
  }
  expect(sent).toEqual([]);

  // What only the server knows is in the same place. After a failure of its own the same file can be sent again.
  const dialog = await choose(fileOf("notes.png"));
  expect(dialog.queryByRole("alert")).not.toBeInTheDocument();
  await user.click(dialog.getByRole("button", { name: "Replace file" }));
  expect(await dialog.findByRole("alert")).toHaveTextContent("This is not a JPEG, PNG, GIF, WebP or SVG image.");
  expect(dialog.getByRole("button", { name: "Choose another file" })).toBeEnabled();
  await choose(fileOf("crane.png"));
  expect(dialog.queryByRole("alert")).not.toBeInTheDocument();
  reply = () => Response.json({ error: "Something went wrong on the server. Its log has the details." }, { status: 500 });
  await user.click(dialog.getByRole("button", { name: "Replace file" }));
  expect(await dialog.findByRole("alert")).toHaveTextContent("Something went wrong on the server.");
  expect(dialog.getByRole("button", { name: "Replace file" })).toBeEnabled();
  await user.click(dialog.getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

it("an SVG takes only another SVG, and a document one of its type", async () => {
  answer("get", "/media/5", { image: { ...image, mime: "image/svg+xml", file_url: "/media/logo.svg", thumb_url: "" }, fields: fields().slice(0, 2) });
  answer("get", "/media/5/uses", uses(0));
  await openAdmin("/media/5");
  expect((await choose(fileOf("photo.jpg", "image/jpeg"))).getByRole("alert")).toHaveTextContent("Only another SVG can take the place of this one.");
});

const doc = { id: 3, title: "Menu", size: 2048, mime: "application/pdf", file_url: "/media/documents/menu.pdf" };
const docFields = [{ name: "title", label: "Title", kind: "text", value: "Menu", required: true }, { name: "download_filename", label: "File name", kind: "text", value: "menu summer.pdf" }];

it("an earlier document can be opened, and used again", async () => {
  const day = new Date();
  day.setFullYear(day.getFullYear() - 1, 11, 12);
  const old = (id: number, name: string, more = {}) => ({ ...former(id, { name, mime: "application/pdf", ...more }), url: `/admin/api/documents/3/former/${id}` });
  let now: object = { document: doc, fields: docFields, former: [old(9, "menu spring.pdf"), old(8, "menu winter.pdf", { by: "", until: day.toISOString() })] };
  answer("get", "/documents/3", () => now as never);
  answer("get", "/documents/3/uses", uses(1));
  const used = answer("post", "/documents/3/former/8/use", () => (now = { document: doc, fields: docFields, former: [] }) as never);
  const user = await openAdmin("/documents/3", superuser, { trash_days: -1 });
  expect((await choose(fileOf("menu.docx", ""))).getByRole("alert")).toHaveTextContent("Only another PDF file can take the place of this one.");
  const question = within(screen.getByRole("dialog"));
  expect(question.getByText("1 page will link to the new file right away. The title stays the same, and the old file stays in the history.")).toBeInTheDocument();
  await user.click(question.getByRole("button", { name: "Cancel" }));

  await user.click(screen.getByRole("button", { name: "History" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Earlier files" }));
  const rows = within(dialog.getByRole("list")).getAllByRole("listitem");
  expect(rows.map(seen)).toEqual(["menu summer.pdfNow · 2.0 KB", "menu spring.pdfUntil today · Ada · 1.0 KB", `menu winter.pdfUntil ${shortDay(day.toISOString())} · 1.0 KB`]);
  expect(within(rows[2]).getByRole("link", { name: "Download menu winter.pdf" })).toHaveAttribute("href", "/admin/api/documents/3/former/8");
  expect(dialog.getByText("Every link will lead to the file that you choose right away.")).toBeInTheDocument();
  expect(dialog.getByRole("button", { name: "menu spring.pdf" })).toHaveAttribute("aria-pressed", "true");
  await user.click(dialog.getByRole("button", { name: "menu winter.pdf" }));
  await user.click(dialog.getByRole("button", { name: "Use again" }));
  expect(await screen.findByText("The earlier file is back")).toBeInTheDocument();
  expect(used).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "History" })).not.toBeInTheDocument();
});

it("a double click takes an earlier picture, and so does the Enter key", async () => {
  const [noon, one] = ["12:00:00", "13:00:00"].map((time) => new Date(`2026-03-14T${time}`).toISOString());
  let now: object = { image, fields: fields(), former: [former(9), former(8, { until: one }), former(7, { until: noon })] };
  answer("get", "/media/5", () => now as never);
  answer("get", "/media/5/uses", uses(0));
  answer("post", "/media/5/former/7/use", () => {
    now = { image, fields: fields(), former: [former(9), former(8, { until: one })] }; // somebody else was faster
    return Response.json({ error: "This file no longer exists." }, { status: 404 });
  });
  answer("post", "/media/5/former/8/use", () => (now = { image, fields: fields(), former: [former(9)] }) as never);
  const user = await openAdmin("/media/5", superuser, { trash_days: 30 });
  await user.click(await screen.findByRole("button", { name: "History" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Earlier pictures" }));
  const words = dialog.getAllByRole("option").map(seen);
  const time = (iso: string) => formatTime(new Date(iso), undefined);
  expect(words[0]).toBe("Now400×200 · 2.0 KB");
  expect(words[1]).toBe("Until todayAda · 1.0 KB");
  expect(words[2]).toContain(`, ${time(one)}`); // two on one day
  expect(words[3]).toContain(`, ${time(noon)}`);
  expect(dialog.getAllByRole("option")[0]).toHaveAttribute("aria-disabled", "true");
  expect(dialog.getAllByRole("option")[1]).toHaveAttribute("aria-selected", "true");

  await user.dblClick(dialog.getByText(words[3].replace(/Ada.*/, "")));
  expect(await dialog.findByRole("alert")).toHaveTextContent("This file no longer exists.");
  await waitFor(() => expect(dialog.getAllByRole("option")).toHaveLength(3));
  expect(dialog.getByRole("button", { name: "Use again" })).toBeDisabled();
  dialog.getAllByRole("option")[2].focus();
  await user.keyboard("{Enter}");
  expect(await screen.findByText("The earlier picture is back")).toBeInTheDocument();
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

it("only who may edit and upload images can replace one", async () => {
  answer("get", "/media/5", { image, fields: fields(), former: [former(7)] });
  answer("get", "/media/5/uses", uses(0));
  await openAdmin("/media/5", { ...superuser, is_superuser: false, permissions: ["admin:access", "media:view", "media:edit"] } as never);
  expect(await screen.findByText("Stored file")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Replace file" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "History" })).not.toBeInTheDocument();
});
