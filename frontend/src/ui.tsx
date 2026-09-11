// Shared Tailwind class strings used across the admin pages.

export const card =
  "mb-5 rounded-xl border border-slate-200 bg-white p-5 shadow-sm";

export const table =
  "w-full overflow-hidden rounded-xl border border-slate-200 bg-white text-sm";

export const th = "px-3 py-2.5 text-left font-semibold text-slate-600";
export const td = "px-3 py-2.5";
export const tr = "border-b border-slate-100 last:border-0 hover:bg-slate-50";

export const btn =
  "inline-block cursor-pointer rounded-lg bg-blue-600 px-4 py-2.5 text-sm font-medium text-white hover:bg-blue-700";

export const btnGhost =
  "inline-block cursor-pointer rounded-lg border border-slate-300 bg-white px-4 py-2.5 text-sm font-medium text-slate-700 hover:bg-slate-100";

export const btnSecondary =
  "inline-block cursor-pointer rounded-lg border border-blue-600 bg-white px-4 py-2.5 text-sm font-medium text-blue-700 hover:bg-blue-50";

export const btnDanger =
  "inline-block cursor-pointer rounded-lg bg-red-600 px-4 py-2.5 text-sm font-medium text-white hover:bg-red-700";

export const badgeLive =
  "rounded-full bg-green-100 px-2.5 py-0.5 text-xs font-semibold text-green-700";

export const badgeDraft =
  "rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-semibold text-amber-700";

export const badgeUnpublished =
  "rounded-full bg-slate-200 px-2.5 py-0.5 text-xs font-semibold text-slate-600";

// Status of one revision: published | draft | published + draft | unpublished.
export function RevisionStatus({ status }: { status: string }) {
  switch (status) {
    case "published":
      return <span className={badgeLive}>Published</span>;
    case "draft":
      return <span className={badgeDraft}>Draft</span>;
    case "unpublished":
      return <span className={badgeUnpublished}>Unpublished</span>;
    default: // "published + draft"
      return (
        <span className="flex gap-1.5">
          <span className={badgeLive}>Published</span>
          <span className={badgeDraft}>Draft</span>
        </span>
      );
  }
}

export const muted = "text-slate-500";
