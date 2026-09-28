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
  // The restriction a registered chooser was declared with
  // (Go: blocks.RegisterPageChooser and friends). Absent/empty means it
  // accepts anything, which is what the plain choosers do.
  page_types?: string[]; // kind == "page_chooser": allowed content types
  document_types?: string[]; // kind == "document_chooser": allowed file types
  image_types?: string[]; // kind == "image_chooser": allowed image formats
  live_only?: boolean; // kind == "page_chooser": published pages only
  min?: number; // kind == "number": declared bounds (server-enforced on save)
  max?: number;
  step?: number; // stepper step (UI-only)
};

export type FieldView = {
  name: string;
  label: string;
  kind: string; // text, email, password, number, checkbox, datetime, textarea, stream, select, file, rich_text, image, document, snippet, page
  value?: string;
  checked?: boolean;
  options?: Option[];
  help_text?: string;
  required?: boolean;
  allowed_blocks?: BlockView[]; // kind == "stream"
  snippet_table?: string; // kind == "snippet": the fixed snippet type's table
  allow_root?: boolean; // kind == "page": the top of the tree is a value it accepts
  tab?: string; // editor tab; only a page's form sets it (Content or Promote)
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
  // The materialized tree path ("root.home.kid"), sent only by a single-page
  // lookup (?id=): the move dialog leaves a page's own subtree out with it.
  path?: string;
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
  thumb_url: string;
};

export function thumbURL(img: { file_url: string; thumb_url?: string }): string {
  return img.thumb_url || img.file_url;
}

// One document in the library (Go: admin/api_documents.go).
export type MediaDocument = {
  id: number;
  title: string;
  size_kb: string;
  mime: string;
  file_url: string;
};

// One document on the document detail screen (Go: admin/api_documents.go).
export type DocumentDetailData = {
  document: MediaDocument;
  fields: FieldView[];
};

// One image on the image detail screen (Go: admin/api_media.go). The fields are
// described by the API, so a project's own image model adds its fields here
// without a line of frontend code.
export type MediaDetailData = {
  image: MediaImage;
  fields: FieldView[];
};

export type UserRow = {
  id: number;
  email: string;
  name: string;
  // Group name (the stored role); empty means no group assigned.
  role?: string;
  // The group's label, as defined under Settings → Groups.
  role_label?: string;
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

// One group in the groups directory (Go: admin/api_roles.go).
export type RoleRow = {
  name: string;
  display_name: string;
  // label is display_name, falling back to name.
  label: string;
  description: string;
  is_built_in: boolean;
  user_count: number;
  permission_count: number;
  section_count: number;
  sections: string[];
};

// One permission in the group form's matrix.
export type PermissionView = {
  key: string;
  label: string;
  checked: boolean;
  unavailable?: boolean;
};

// One section of the permission matrix, as returned inline by /roles/:name and
// by /permissions. A project registers its own sections with
// rbac.RegisterGroupsSection in Go, so this list is not fixed.
export type PermissionGroupView = {
  // slug is the section's stable identifier ("pages"); name is its label.
  slug?: string;
  name: string;
  description: string;
  permissions: PermissionView[];
};

// The permission matrix of a group, as returned by /roles/:name.
export type RolePermissions = {
  field: FieldView;
  groups: PermissionGroupView[];
  selected: string[];
};

// The group create/edit form (Go: admin/api_roles.go).
export type RoleForm = {
  name: string;
  display_name: string;
  // label is display_name, falling back to name.
  label: string;
  description: string;
  is_built_in: boolean;
  user_count: number;
  fields: FieldView[];
  permissions: RolePermissions;
};

// One sub-section of the Settings screen (Go: admin/api_sites.go).
export type SettingsSection = {
  key: string;
  label: string;
  description?: string;
  url: string;
  // Three-state: null → default glyph, "" → no icon, URL → custom static icon.
  icon: string | null;
};

// One row of the audit log (Go: admin/api_audit.go). "user" is empty for an
// action nobody was signed in for, such as a failed sign-in.
export type AuditRow = {
  id: number;
  action: string; // "page.publish", "login.failed", …
  user_id?: number;
  user?: string;
  object_type?: string;
  object_id?: number;
  summary?: string;
  details?: string;
  ip_address?: string;
  status: number;
  failed: boolean;
  created_at: string;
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

// Revisions belong to a page or a snippet, so the id field that comes back
// depends on which history was asked for.
export type RevisionListData = {
  page_id?: number;
  snippet_id?: number;
  snippet_table?: string;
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
