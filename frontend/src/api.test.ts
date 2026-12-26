import { HttpResponse } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { answer } from "../test/server";
import { api, download, setMaxUpload, uploadDocument, uploadMedia } from "./api";

afterEach(() => void vi.unstubAllGlobals());

const badGateway = () => new Response("<h1>Bad gateway</h1>", { status: 502 });

describe("a request", () => {
  it("sends JSON and gives back the answer", async () => {
    const sent = answer("post", "/pages", { id: 5 }, 201);
    await expect(api.post("/pages", { title: "Home" })).resolves.toEqual({ id: 5 });
    expect(sent).toEqual([{ query: "", body: { title: "Home" } }]);
  });

  it("gives nothing back for an empty answer", async () => {
    answer("delete", "/pages/5", () => new Response(null, { status: 204 }));
    await expect(api.del("/pages/5")).resolves.toBeUndefined();
  });

  it("says why it was refused, and which fields are wrong", async () => {
    answer("put", "/pages/5", { error: "The slug is taken.", fields: ["slug"] }, 409);
    await expect(api.put("/pages/5", {})).rejects.toMatchObject({ status: 409, message: "The slug is taken.", fields: ["slug"] });
  });

  it("says what went wrong when the answer is not JSON", async () => {
    answer("get", "/pages", badGateway);
    await expect(api.get("/pages")).rejects.toMatchObject({ status: 502, message: "The server did not answer properly (502). Try again in a moment.", fields: [] });
    answer("get", "/pages", () => new Response("<h1>no</h1>", { status: 413 }));
    await expect(api.get("/pages")).rejects.toMatchObject({ message: "This is too large for the server." });
    answer("get", "/pages", () => HttpResponse.error());
    await expect(api.get("/pages")).rejects.toMatchObject({ status: 0, message: "The server does not answer. Check your connection and try again." });
  });
});

describe("without a session", () => {
  const reload = vi.fn();
  beforeEach(() => {
    reload.mockReset();
    vi.stubGlobal("location", Object.assign(new URL(location.href), { reload }));
  });

  it("the page loads again, which leads to the sign-in screen", async () => {
    answer("get", "/pages", { error: "not signed in" }, 401);
    await expect(api.get("/pages")).rejects.toMatchObject({ status: 401 });
    expect(reload).toHaveBeenCalledOnce();
  });

  it("a download and an upload do so too", async () => {
    vi.stubGlobal("fetch", async () => HttpResponse.json({ error: "not signed in" }, { status: 401 }));
    await expect(download("/file")).rejects.toMatchObject({ status: 401 });
    await expect(uploadMedia(new File([], "a.png"), "")).rejects.toMatchObject({ status: 401 });
    expect(reload).toHaveBeenCalledTimes(2);
  });

  it.each(["/me", "/login"])("%s says so itself", async (path) => {
    answer("get", path, { error: "not signed in" }, 401);
    await expect(api.get(path)).rejects.toMatchObject({ status: 401, message: "not signed in" });
    expect(reload).not.toHaveBeenCalled();
  });
});

describe("a download", () => {
  const saved: string[] = [];
  beforeEach(() => {
    saved.length = 0;
    URL.createObjectURL = () => "blob:file";
    URL.revokeObjectURL = () => {};
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      saved.push(`${this.href} ${this.download}`);
    });
  });
  afterEach(() => void vi.restoreAllMocks());

  it.each([
    ['attachment; filename="audit-2026.csv"', "audit-2026.csv"],
    ["attachment; filename=audit.csv; size=3", "audit.csv"],
    ["attachment", "download"],
  ])("with the header %s is saved as %s", async (header, name) => {
    answer("get", "/file", () => new Response("a,b", { headers: { "Content-Disposition": header } }));
    await download("/file");
    expect(saved).toEqual([`blob:file ${name}`]);
  });

  it.each([
    ["the reason", () => HttpResponse.json({ error: "Not allowed." }, { status: 403 }), 403, "Not allowed."],
    ["the status when there is no reason", badGateway, 502, "The server did not answer properly (502). Try again in a moment."],
  ])("that is refused says %s and saves nothing", async (_, reply, status, message) => {
    answer("get", "/file", reply);
    await expect(download("/file")).rejects.toMatchObject({ status, message });
    expect(saved).toEqual([]);
  });
});

describe("an upload", () => {
  const file = new File(["hello"], "notes.txt", { type: "text/plain" });

  function receive(reply: () => Response) {
    const got: unknown[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      const form = [...(init.body as FormData)].map(([name, v]) => [name, v instanceof File ? v.name : v]);
      got.push([init.method, url, Object.fromEntries(form), init.headers]);
      return reply();
    });
    return got;
  }

  it("sends the file, and the title and the alt text that were typed", async () => {
    const got = receive(() => HttpResponse.json({ image: { id: 3 } }, { status: 201 }));
    await expect(uploadMedia(file, "Notes", "Some notes")).resolves.toEqual({ image: { id: 3 } });
    await uploadMedia(file, "");
    await uploadDocument(file, "Notes");
    expect(got).toEqual([
      ["POST", "/admin/api/media/upload", { file: "notes.txt", title: "Notes", alt_text: "Some notes" }, undefined],
      ["POST", "/admin/api/media/upload", { file: "notes.txt" }, undefined],
      ["POST", "/admin/api/documents/upload", { file: "notes.txt", title: "Notes" }, undefined],
    ]);
  });

  it.each([
    ["the reason", () => HttpResponse.json({ error: "Too large.", fields: ["file"] }, { status: 413 }), 413, "Too large.", ["file"]],
    ["the status when there is no reason", badGateway, 502, "The server did not answer properly (502). Try again in a moment.", []],
  ])("that is refused says %s", async (_, reply, status, message, fields) => {
    receive(reply);
    await expect(uploadMedia(file, "")).rejects.toMatchObject({ status, message, fields });
  });
});

it("a file above the limit is refused before it is sent", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  setMaxUpload(3 << 20);
  const file = Object.defineProperty(new File([], "a.png"), "size", { value: (3 << 20) + 1 });
  await expect(uploadMedia(file, "")).rejects.toMatchObject({ status: 413, message: "File is too large. The limit is 3.0 MB." });
  await expect(uploadDocument(file, "")).rejects.toMatchObject({ status: 413 });
  expect(fetch).not.toHaveBeenCalled();
  setMaxUpload(0);
});
