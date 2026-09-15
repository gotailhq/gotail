// Types mirroring the Go JSON API (admin/api_*.go).

export type Option = { value: string; label: string; selected?: boolean };

// Block description types (Go: core/streamfield/describe.go). The API sends
// allowed_blocks on every stream field so the SPA can render a proper block
// editor instead of raw JSON.

export type BlockOption = { value: string; label: string };

export type BlockField = {
  name: string;
  label: string;
  kind?: string; // primitive kind; empty means a nested block payload
  block?: BlockView;
  default?: any; // pre-filled when a new block is added (Go: StructField.Default)
};

export type BlockView = {
  type: string;
  label: string;
  icon?: string;
  description?: string;
  category?: string;
  kind: string; // text, email, url, regex, textarea, number, checkbox, date, time, datetime, rich_text, raw_html, embed, choice, multi_choice, page_chooser, document_chooser, image_chooser, image, snippet_chooser, struct, stream, raw_json
  options?: BlockOption[];
  fields?: BlockField[]; // kind == "struct"
  allowed?: BlockView[]; // kind == "stream"
  snippet_types?: string[]; // kind == "snippet_chooser": the registered snippet table(s)
  min?: number; // kind == "number": declared bounds (server-enforced on save)
  max?: number;
  step?: number; // stepper step (UI-only)
};

export type FieldView = {
  name: string;
  label: string;
  kind: string; // text, email, password, number, checkbox, datetime, textarea, stream, select, file, rich_text, image, document, snippet
  value?: string;
  checked?: boolean;
  options?: Option[];
  help_text?: string;
  required?: boolean;
  allowed_blocks?: BlockView[]; // kind == "stream"
  snippet_table?: string; // kind == "snippet": the fixed snippet type's table
  group?: string; // panel heading; consecutive fields share one
  date_mode?: "date" | "time" | "datetime"; // kind == "datetime": date | datetime (default) | time
  min?: number; // kind == "number": declared bounds/step from the gotail tag
  max?: number;
  step?: number;
};

export type Crumb = { label: string; url?: string; last?: boolean };

export type PageRow = {
  id: number;
  title: string;
  type: string;
  url?: string;
  live: boolean;
  has_unpublished_changes?: boolean;
  numchild: number;
};

export type MediaImage = {
  id: number;
  title: string;
  alt_text?: string;
  width: number;
  height: number;
  size_kb: string;
  mime: string;
  file_url: string;
};

// One document in the library (Go: admin/api_documents.go).
export type MediaDocument = {
  id: number;
  title: string;
  size_kb: string;
  mime: string;
  file_url: string;
};

export type UserRow = {
  id: number;
  email: string;
  name: string;
  // Role name (editor/moderator/viewer/admin); empty means no role assigned.
  role?: string;
  is_active: boolean;
  is_superuser: boolean;
  last_login_at?: string;
  created_at?: string;
};

// One account on the user detail screen (Go: admin/api_users.go).
export type UserDetail = UserRow & {
  // True for the signed-in account, whose destructive actions are hidden.
  is_self: boolean;
};

export type SiteRow = {
  id: number;
  hostname: string;
  site_name: string;
  port: number;
  is_default_site: boolean;
  root_page_title?: string;
};

// Revision history (Go: admin/api_revisions.go).
export type RevisionRow = {
  id: number;
  created_by: string;
  created_at: string;
  status: "published" | "draft" | "published + draft" | "unpublished";
};

export type FieldDiff = {
  field: string;
  status: "added" | "removed" | "changed" | "blocks_reordered";
  old: unknown;
  new: unknown;
};

export type RevisionListData = {
  page_id: number;
  latest_revision_id?: number;
  revisions: RevisionRow[];
};

export type DiffResult = {
  from?: number;
  to?: number;
  revision_id?: number;
  has_changes?: boolean;
  fields: FieldDiff[];
};
