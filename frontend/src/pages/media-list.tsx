import { useCallback, useEffect, useState } from "react";
import { api, ApiError, uploadMedia } from "../api";
import type { MediaImage } from "../types";
import { btn, muted, table, td, th, tr } from "../ui";
import { useToast } from "../toast";

type ListData = { images: MediaImage[] };

export function MediaListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [altText, setAltText] = useState("");
  const [busy, setBusy] = useState(false);
  const toast = useToast();

  const load = useCallback(() => {
    api.get<ListData>("/media").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load images"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  async function upload(e: React.FormEvent) {
    e.preventDefault();
    if (!file) return;
    setBusy(true);
    try {
      await uploadMedia(file, title, altText);
      toast("ok", "Image uploaded");
      setFile(null);
      setTitle("");
      setAltText("");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Upload failed");
    } finally {
      setBusy(false);
    }
  }

  async function saveAlt(id: number, alt: string) {
    try {
      await api.put(`/media/${id}`, { alt_text: alt });
      toast("ok", "Alt text saved");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save alt text");
    }
  }

  async function del(id: number) {
    if (!window.confirm("Delete this image?")) return;
    try {
      await api.del(`/media/${id}`);
      toast("ok", "Image deleted");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to delete image");
    }
  }

  return (
    <>
      <h1 className="mb-4 text-xl font-bold text-slate-800">Images</h1>

      <div className="mb-5 rounded-xl border border-slate-200 bg-white p-4 shadow-sm">
        <form onSubmit={upload} className="flex flex-wrap items-end gap-3">
          <label className="block text-sm font-medium text-slate-700">
            Image file
            <input
              type="file"
              accept="image/*"
              required
              onChange={(e) => setFile(e.target.files?.[0] ?? null)}
              className="mt-1 block w-full cursor-pointer text-sm text-slate-600 file:mr-2 file:cursor-pointer file:rounded-lg file:border file:border-slate-300 file:bg-white file:px-3 file:py-1.5 file:text-sm"
            />
          </label>
          <label className="block text-sm font-medium text-slate-700">
            Title (optional)
            <input
              type="text"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="My image"
              className="mt-1 block w-56 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-blue-500 focus:outline-none focus:ring-2 focus:ring-blue-100"
            />
          </label>
          <label className="block text-sm font-medium text-slate-700">
            Alt text (optional)
            <input
              type="text"
              value={altText}
              onChange={(e) => setAltText(e.target.value)}
              placeholder="A description of the image"
              className="mt-1 block w-64 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-blue-500 focus:outline-none focus:ring-2 focus:ring-blue-100"
            />
          </label>
          <button disabled={busy || !file} className={`${btn} ${busy ? "cursor-wait opacity-60" : ""}`}>
            {busy ? "Uploading…" : "Upload"}
          </button>
        </form>
      </div>

      {error && <div className="mb-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
      {!data && !error && <p className={muted}>Loading…</p>}

      {data && (
        <table className={table}>
          <thead>
            <tr className="border-b border-slate-200 bg-slate-50">
              <th className={th}></th>
              <th className={th}>Title</th>
              <th className={th}>Alt text</th>
              <th className={th}>Dimensions</th>
              <th className={th}>Size</th>
              <th className={th}>Type</th>
              <th className={th}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {data.images.length === 0 && (
              <tr>
                <td colSpan={7} className={`${td} ${muted}`}>No images yet.</td>
              </tr>
            )}
            {data.images.map((img) => (
              <tr key={img.id} className={tr}>
                <td className={td}>
                  <img src={img.file_url} alt="" className="h-10 w-10 rounded border border-slate-200 object-cover" />
                </td>
                <td className={`${td} font-medium text-slate-800`}>
                  <a href={img.file_url} target="_blank" rel="noopener" className="hover:underline">{img.title}</a>
                </td>
                <td className={td}>
                  <input
                    key={`alt-${img.id}`}
                    type="text"
                    defaultValue={img.alt_text ?? ""}
                    placeholder="(none)"
                    aria-label={`Alt text for ${img.title}`}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") void saveAlt(img.id, e.currentTarget.value);
                    }}
                    onBlur={(e) => {
                      if (e.currentTarget.value !== (img.alt_text ?? "")) void saveAlt(img.id, e.currentTarget.value);
                    }}
                    className="w-52 rounded border border-slate-300 bg-white px-2 py-1 text-sm focus:border-blue-500 focus:outline-none focus:ring-2 focus:ring-blue-100"
                  />
                </td>
                <td className={`${td} ${muted}`}>{img.width} × {img.height}</td>
                <td className={`${td} ${muted}`}>{img.size_kb}</td>
                <td className={`${td} ${muted}`}>{img.mime}</td>
                <td className={td}>
                  <button onClick={() => void del(img.id)} className="cursor-pointer text-sm text-red-600 hover:underline">Delete</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  );
}
