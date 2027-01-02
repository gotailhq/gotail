// Types mirroring the Go JSON API (internal/admin/api_*.go).

export type Option = { value: string; label: string; selected?: boolean };

// Block descriptions (Go: core/streamfield/describe.go).

export type BlockField = {
  name: string;
  label: string;
  kind?: string; // primitive kind; empty means a nested block payload
  block?: BlockView;
  help?: string;
  required?: boolean;
  optional?: boolean; // a block that may be missing, and is as long as it is what it starts with
  default?: any; // what a new block starts with
};

export type Features = { only?: string[]; without?: string[] };

export type BlockView = {
  type: string;
  label: string;
  icon?: string;
  description?: string;
  category?: string;
  kind: string; // which editor to show; the Go BlockView lists them
  options?: Option[];
  fields?: BlockField[]; // kind == "struct"
  allowed?: BlockView[]; // kind == "stream"
  of?: string; // kind == "list": the kind of the chooser for each of its values, such as "image_chooser"
  tag_by?: string; // kind == "list", of snippets: the field of theirs in which one types them
  snippet_types?: string[]; // kind == "snippet_chooser": the registered snippet table(s)
  // What a chooser accepts (Go: page.Ref[Story], or the tag formats=). Absent means anything.
  page_types?: string[]; // kind == "page_chooser": allowed content types
  document_types?: string[]; // kind == "document_chooser": allowed file types
  image_types?: string[]; // kind == "image_chooser": allowed image formats
  min?: number; // kind == "number": declared bounds (server-enforced on save); a list: how many
  max?: number;
  step?: number; // stepper step (UI-only)
  max_length?: number; // kind == "text"
  features?: Features; // kind == "rich_text"
};

export type FieldView = {
  name: string;
  label: string;
  kind: string; // which control to show
  value?: string;
  checked?: boolean;
  options?: Option[];
  help_text?: string;
  required?: boolean;
  allowed_blocks?: BlockView[]; // kind == "stream"
  of?: string; // kind == "list": "image", "document", "page" or "snippet"
  tag_by?: string; // kind == "list", of snippets: the field of theirs in which one types them
  snippet_table?: string; // kind == "snippet": the fixed snippet type's table
  formats?: string[]; // kind == "image" or "document": only these, such as "jpeg"
  page_types?: string[]; // kind == "page": only these content types
  live_only?: boolean; // kind == "page": only those that are online
  is_parent?: boolean; // kind == "page": says where a page goes, which may be the top level
  max_length?: number; // kind == "text" or "textarea"
  features?: Features; // kind == "rich_text"
  tab?: string; // editor tab; only a page's form sets it (Content or Promote)
  group?: string; // panel heading; consecutive fields share one
  date_mode?: "date" | "time" | "datetime"; // kind == "datetime"; the default is datetime
  min?: number; // kind == "number": declared bounds/step from the gotail tag; a list: how many
  max?: number;
  step?: number;
};

export type Crumb = { label: string; url?: string };

export type PageRow = {
  id: number;
  title: string;
  type: string;
  type_label: string;
  url?: string;
  link?: string;
  live: boolean;
  has_unpublished_changes?: boolean;
  numchild: number;
  takes_pages: boolean;
  // The titles of the pages above ("Home › Stories"), sent only by the flat listing.
  location?: string;
  review?: "waiting" | "rejected";
  schedule?: Schedule;
  changed?: { at: string; by: string; own: boolean }; // by is empty when it was not an account
};

// A page that goes live at a set time, or could not.
export type Schedule = {
  at: string;
  set_by: string;
  set_at: string;
  own: boolean; // set by the signed-in account
  failure?: string;
};

export type Review = {
  status: "waiting" | "approved" | "rejected" | "withdrawn";
  submitted_by: string;
  submitted_at: string;
  note?: string;
  decided_by?: string;
  decided_at?: string;
  comment?: string;
  own: boolean; // submitted by the signed-in account
};

export type MediaImage = {
  id: number;
  title: string;
  alt_text?: string;
  width: number;
  height: number;
  size: number; // in bytes
  mime: string;
  file_url: string;
  thumb_url: string; // empty for an SVG
  position: string; // of the focal point, for object-position
};

export type MediaDocument = {
  id: number;
  title: string;
  size: number; // in bytes
  mime: string;
  file_url: string;
};

// FormerFile is one that an image or a document had before.
export type FormerFile = {
  id: number;
  url: string; // of the thumbnail of a picture, or of the document
  name: string;
  width: number;
  height: number;
  size: number; // in bytes
  mime: string;
  by: string; // who has replaced it
  until: string;
};

export type DocumentDetailData = {
  document: MediaDocument;
  fields: FieldView[];
  former?: FormerFile[];
};

export type MediaDetailData = {
  image: MediaImage;
  fields: FieldView[];
  former?: FormerFile[];
};

export type UserRow = {
  id: number;
  email: string;
  name: string;
  // Group name; empty means no group.
  role?: string;
  role_label?: string;
  is_active: boolean;
  is_superuser: boolean;
  last_login_at?: string;
  created_at?: string;
};

export type UserDetail = UserRow & {
  // True for the signed-in account.
  is_self: boolean;
  can_edit: boolean;
};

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

export type PermissionView = {
  key: string;
  label: string;
  unavailable?: boolean;
};

// One section of the permission matrix (Go: rbac.RegisterGroupsSection).
export type PermissionGroupView = {
  // slug is the section's stable identifier ("pages"); name is its label.
  slug?: string;
  name: string;
  description: string;
  permissions: PermissionView[];
};

export type RolePermissions = {
  groups: PermissionGroupView[];
  selected: string[];
};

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

// One snippet or setting type. A direct one has a sidebar entry of its own.
export type TypeEntry = {
  table: string;
  display_name: string;
  description?: string;
  // A URL; null means the default glyph and "" none.
  icon: string | null;
  direct: boolean;
  pickable?: boolean; // for a snippet type: other content has a field or a block for its entries
  has_trash?: boolean; // for a snippet type: its entries go to the trash bin, and are not gone right away
  count?: number;
};

// One row of the audit log. user is empty when nobody was signed in.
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

export type Version = {
  id: number;
  created_by: string;
  created_at: string;
  status: "published" | "draft" | "published + draft" | "unpublished";
  comment?: string;
};

// One difference between two versions. The texts are ready to be read.
export type Change = {
  label: string;
  status: "added" | "removed" | "changed" | "reordered";
  old?: string;
  new?: string;
};
