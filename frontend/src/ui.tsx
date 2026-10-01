// Shared UI primitives built on HeroUI v3 components (heroui.com/docs/react/components).
// These replace the old hand-rolled Tailwind class strings so every page uses
// the same accessible, theme-aware controls.

import { createContext, useContext, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Link, useHref, useNavigate } from "react-router-dom";
import { Alert, AlertDialog, Button, Card, Chip, Heading, InputGroup, Label, Link as HeroLink, Pagination, SearchField, TextField, TypographyRoot } from "@heroui/react";
import type { Crumb } from "./types";
import { logo } from "./brand";
import { ChevronLeftIcon, ChevronRightIcon, CloseIcon, EyeIcon, EyeSlashIcon } from "./icons";

// Muted secondary text (HeroUI theme token).
export const muted = "text-muted";

// Inline error banner — replaces the repeated red-box markup across pages.
export function ErrorBanner({ children, onDismiss }: { children: ReactNode; onDismiss?: () => void }) {
  return (
    <Alert status="danger" className="mb-4">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Description>{children}</Alert.Description>
      </Alert.Content>
      {onDismiss && (
        <Button size="sm" variant="ghost" aria-label="Dismiss error" onPress={onDismiss} className="-mr-1 shrink-0">
          <CloseIcon className="size-4" />
        </Button>
      )}
    </Alert>
  );
}

// Success notice (e.g. "revision restored").
export function SuccessBanner({ children }: { children: ReactNode }) {
  return (
    <Alert status="success" className="mb-4">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Description>{children}</Alert.Description>
      </Alert.Content>
    </Alert>
  );
}

export function PageHeader({
  title,
  description,
  crumbs,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  crumbs?: Crumb[];
  children?: ReactNode;
}) {
  return (
    <>
      {crumbs && crumbs.length > 0 && <Crumbs crumbs={crumbs} />}
      <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <Heading level={2} className="truncate">
            {title}
          </Heading>
          {description && (
            <TypographyRoot color="muted" type="body-sm" className="mt-1 block">
              {description}
            </TypographyRoot>
          )}
        </div>
        {children && <div className="flex flex-wrap items-center gap-2">{children}</div>}
      </div>
    </>
  );
}

// Section heading inside a card (HeroUI Typography h4).
export function SectionTitle({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="mb-3 flex items-center justify-between gap-3">
      <Heading level={4}>{children}</Heading>
      {action}
    </div>
  );
}

// FormSection is one panel of a form: a heading that collapses the fields under
// it. Both forms that declare panels — a page type's EditFields and a snippet's —
// lay their fields out with it, so a section looks and behaves the same wherever
// it appears.
//
// The fields stay mounted while collapsed, hidden with CSS rather than dropped:
// the StreamField and rich-text editors hold a caret, a drag and a focus that
// unmounting would throw away, and reopening a section to an empty editor would
// be worse than not collapsing at all.
//
// One gap between sections, 16px, whatever state they are in: a section of a form
// is a run of fields under a heading, and the space above the next heading is what
// says so. It was 32px while every section was open, and an earlier version of
// this closed the gap under a section that was shut — which moved the section
// *below* it for a reason nobody had touched, so the gap is the same size always
// now. The heading sits 20px above its own fields (see .form-section__body in
// index.css), so fields stay closer to the heading they belong to than to the
// section after them.
//
// Collapsing is animated: the panel's grid track is what moves, so a section of
// any height opens and closes smoothly without measuring anything first. What is
// measured is how far it has to travel, because a section holding a long
// StreamField is thousands of pixels tall and shutting that as fast as a short one
// throws the rest of the page up the screen. The chevron turns with it, and turns
// a shade darker on hover, so the heading reads as a control rather than as a
// caption.
export function FormSection({ title, children }: { title: string; children: ReactNode }) {
  const [open, setOpen] = useState(true);
  const bodyId = useId();
  const section = useRef<HTMLElement>(null);
  const body = useRef<HTMLDivElement>(null);

  // A fifth of a second for a section of a screen or less, a third of one for the
  // ones that take several screens to scroll past: the same motion, at a speed the
  // eye can follow whatever it is moving.
  function toggle() {
    const height = body.current?.getBoundingClientRect().height ?? 0;
    section.current?.style.setProperty("--form-section-duration", `${Math.round(Math.min(360, Math.max(200, height / 10)))}ms`);
    setOpen((current) => !current);
  }

  // An empty heading is a section too — the one fields before any panel sit in —
  // so it takes the same gap, and the last thing in a form takes none.
  if (title === "") {
    return <div className="form-section mb-4 space-y-5 last:mb-0">{children}</div>;
  }
  return (
    <section ref={section} className="form-section mb-4 last:mb-0" data-collapsed={!open}>
      <Heading level={4}>
        <button
          type="button"
          aria-expanded={open}
          aria-controls={bodyId}
          onClick={toggle}
          className="group flex w-full items-center gap-1.5 rounded-sm text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <ChevronRightIcon
            className={`size-4 shrink-0 text-muted transition-transform transition-colors duration-200 ease-out group-hover:text-foreground motion-reduce:transition-none ${open ? "rotate-90" : ""}`}
          />
          {title}
        </button>
      </Heading>
      <div id={bodyId} ref={body} className="form-section__body">
        <div className="space-y-5">{children}</div>
      </div>
    </section>
  );
}

// Muted helper line under a heading or inside a card.
export function MutedText({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <TypographyRoot color="muted" type="body-sm" className={className}>
      {children}
    </TypographyRoot>
  );
}

// A HeroUI Link (a real <a>) that navigates through the SPA router instead of
// triggering a full page reload. The href comes from useHref, not from the path
// alone: these links are real anchors, and an anchor written with a router path
// ("/pages/3") sends the browser to /pages/3 rather than /admin/pages/3.
export function LinkButton({
  to,
  children,
  title,
  className,
}: {
  to: string;
  children: ReactNode;
  title?: string;
  className?: string;
}) {
  const nav = useNavigate();
  const href = useHref(to);
  return (
    <HeroLink
      href={href}
      className={className}
      onClick={(e) => {
        e.preventDefault();
        nav(to);
      }}
    >
      <span title={title}>{children}</span>
    </HeroLink>
  );
}

// External link (public site, uploaded files): a real anchor opening a new tab.
export function ExternalLink({
  href,
  children,
  title,
  className,
}: {
  href: string;
  children: ReactNode;
  title?: string;
  className?: string;
}) {
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className={className} title={title}>
      {children}
    </a>
  );
}

// BarLabel is what a button in an action bar shows: on a narrow screen the icon stays
// and the label goes, so a bar of them still fits, and the icon loses a little size to
// keep the row breathable. A button with no icon keeps its label — there would be
// nothing left of it — and a label that is not plain text is left alone too, since it
// may carry more than words.
function BarLabel({ icon, children }: { icon?: ReactNode; children: ReactNode }) {
  if (!icon || typeof children !== "string") {
    return (
      <>
        {icon}
        {children}
      </>
    );
  }
  return (
    <>
      <span className="[&_svg]:size-3.5 sm:[&_svg]:size-4">{icon}</span>
      <span className="hidden sm:inline">{children}</span>
    </>
  );
}

// A HeroUI Button that navigates through the SPA router (for primary actions
// in page headers and action bars). Defaults to the accent-filled variant so
// the main action on a page is the one colored thing on it; use "outline" for
// secondary actions and "ghost" for quiet ones (HeroUI's "secondary" and
// "tertiary" variants are both flat gray fills).
export function ActionButton({
  to,
  children,
  variant = "primary",
  size = "sm",
  icon,
}: {
  to: string;
  children: ReactNode;
  variant?: "primary" | "secondary" | "tertiary" | "ghost" | "outline" | "danger" | "danger-soft";
  size?: "sm" | "md" | "lg";
  icon?: ReactNode;
}) {
  const nav = useNavigate();
  return (
    <Button
      size={size}
      variant={variant}
      aria-label={icon && typeof children === "string" ? children : undefined}
      onPress={() => nav(to)}
    >
      <BarLabel icon={icon}>{children}</BarLabel>
    </Button>
  );
}

// Icon-only button for compact row actions (always carries an aria-label; the
// native tooltip comes from the wrapping span, since HeroUI's Button has no
// title prop). Forced square + fully round: HeroUI's small size is a rounded
// rectangle, which looks off around a single glyph. `active` marks a toggle in
// its on state (e.g. the rich text source view); `isDisabled` greys it out
// without changing shape.
export function IconAction({
  label,
  hint,
  icon,
  variant = "ghost",
  onPress,
  href,
  isDisabled,
  active,
  onMouseDown,
}: {
  label: string;
  // hint is the sentence the tooltip adds to the label — what the action does, or why
  // it cannot. It lives here because this span sets the title itself: a title on a
  // wrapper around it would be shadowed.
  hint?: string;
  icon: ReactNode;
  variant?: "primary" | "secondary" | "tertiary" | "ghost" | "outline" | "danger" | "danger-soft";
  onPress?: () => void;
  href?: string;
  isDisabled?: boolean;
  active?: boolean;
  // Pass-through for handlers that must run before the click (the rich text
  // toolbar uses it to keep the editor's selection when a button is pressed).
  onMouseDown?: React.MouseEventHandler<HTMLButtonElement>;
}) {
  return (
    <span className="inline-flex" title={hint ? `${label} — ${hint}` : label}>
      <Button
        size="sm"
        variant={active ? "secondary" : variant}
        className="size-8 min-w-8 rounded-full p-0"
        aria-label={label}
        aria-pressed={active || undefined}
        isDisabled={isDisabled}
        onMouseDown={onMouseDown}
        onPress={() => {
          if (href) window.open(href, "_blank", "noopener");
          else onPress?.();
        }}
      >
        {icon}
      </Button>
    </span>
  );
}

// Button that opens a URL outside the SPA (the public site, an uploaded file).
export function ExternalButton({
  href,
  children,
  icon,
  variant = "outline",
  size = "sm",
}: {
  href: string;
  children: ReactNode;
  icon?: ReactNode;
  variant?: "primary" | "secondary" | "tertiary" | "ghost" | "outline" | "danger" | "danger-soft";
  size?: "sm" | "md" | "lg";
}) {
  return (
    <Button
      size={size}
      variant={variant}
      aria-label={icon && typeof children === "string" ? children : undefined}
      onPress={() => window.open(href, "_blank", "noopener")}
    >
      <BarLabel icon={icon}>{children}</BarLabel>
    </Button>
  );
}

// Icon-only button that navigates through the SPA router.
export function IconLink({
  to,
  label,
  icon,
  variant = "ghost",
}: {
  to: string;
  label: string;
  icon: ReactNode;
  variant?: "primary" | "secondary" | "tertiary" | "ghost" | "outline" | "danger" | "danger-soft";
}) {
  const nav = useNavigate();
  return (
    <span className="inline-flex" title={label}>
      <Button size="sm" variant={variant} className="size-8 min-w-8 rounded-full p-0" aria-label={label} onPress={() => nav(to)}>
        {icon}
      </Button>
    </span>
  );
}

// White hairline container for a HeroUI table rendered with variant="secondary"
// (see .table-card in index.css). The default "primary" table root carries its
// own gray surface, which looks like a mismatched second panel on a white page.
export function TableSurface({ children }: { children: ReactNode }) {
  return <div className="table-card">{children}</div>;
}

// Status of one revision: published | draft | published + draft | unpublished.
export function RevisionStatus({ status }: { status: string }) {
  switch (status) {
    case "published":
      return <Chip color="success" variant="soft">Published</Chip>;
    case "draft":
      return <Chip color="warning" variant="soft">Draft</Chip>;
    case "unpublished":
      return <Chip color="default" variant="soft">Unpublished</Chip>;
    default: // "published + draft"
      return (
        <span className="flex gap-1.5">
          <Chip color="success" variant="soft">Published</Chip>
          <Chip color="warning" variant="soft">Draft</Chip>
        </span>
      );
  }
}

// Breadcrumb trail: an ordered list of crumbs, each a link except the last,
// which is the page you are on. The crumb before it is the one you came from.
//
// It is plain markup with HeroUI's breadcrumb classes rather than the HeroUI
// Breadcrumbs parts: those render their item's link as a <span role="link"> with
// no href (an item's own href never reached an anchor here), and the separator
// was missing wherever the trail was not rendered through PageHeader. The click
// is taken over so the router navigates without a page load, and the anchor
// stays a real link, so the address is visible, copyable and openable in a new
// tab.
export function Crumbs({ crumbs }: { crumbs: Crumb[] }) {
  return (
    <nav aria-label="Breadcrumbs" className="breadcrumbs mb-3">
      <ol className="breadcrumbs">
        {crumbs.map((c, i) => (
          <CrumbItem key={i} crumb={c} isLast={i === crumbs.length - 1} />
        ))}
      </ol>
    </nav>
  );
}

// CrumbItem is one crumb: a link, or plain text when it is the page you are on.
// useHref is what puts the router's basename in front of the path — a crumb
// carries a router path ("/pages"), and an anchor written by hand would send the
// browser to /pages rather than /admin/pages.
function CrumbItem({ crumb, isLast }: { crumb: Crumb; isLast: boolean }) {
  const nav = useNavigate();
  const href = useHref(crumb.url ?? "/");
  return (
    <li className="breadcrumbs__item" aria-current={isLast ? "page" : undefined}>
      {crumb.url && !isLast ? (
        <a
          href={href}
          className="breadcrumbs__link"
          onClick={(e) => {
            e.preventDefault();
            nav(crumb.url!);
          }}
        >
          {crumb.label}
        </a>
      ) : (
        <span className="breadcrumbs__link" data-current="true">
          {crumb.label}
        </span>
      )}
      {!isLast && <ChevronRightIcon className="breadcrumbs__separator" />}
    </li>
  );
}

// Confirmation dialog for destructive actions. It requires an explicit choice:
// HeroUI alert dialogs are not dismissable by backdrop click or Escape, so a
// destructive action can never be triggered accidentally. Failures are shown
// inside the dialog so the editor sees them next to the action.
export function ConfirmDialog({
  title,
  body,
  confirmLabel,
  cancelLabel = "Cancel",
  danger = true,
  trigger,
  isOpen,
  onOpenChange,
  action,
}: {
  title: string;
  body: ReactNode;
  confirmLabel: string;
  cancelLabel?: string;
  danger?: boolean;
  // Render prop: call the given callback from the trigger's own press handler.
  // Omit it to open the dialog from outside — a menu item does — and drive it with
  // isOpen instead.
  trigger?: (open: () => void) => ReactNode;
  isOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  action: () => Promise<void> | void;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isShown = isOpen ?? open;
  // Every close goes through here, so a controlled dialog tells its owner as well.
  const setShown = (next: boolean) => {
    setOpen(next);
    onOpenChange?.(next);
  };

  return (
    <>
      {trigger?.(() => setShown(true))}
      <AlertDialog.Backdrop isOpen={isShown} onOpenChange={setShown}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[440px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status={danger ? "danger" : "warning"} />
              <AlertDialog.Heading>{title}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <div className="text-sm">{body}</div>
              {error && (
                <p className="mt-3 text-xs text-danger" role="alert">
                  {error}
                </p>
              )}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" type="button" variant="ghost">
                {cancelLabel}
              </Button>
              <Button
                isPending={busy}
                type="button"
                variant={danger ? "danger" : "primary"}
                onPress={() => {
                  void (async () => {
                    setError(null);
                    setBusy(true);
                    try {
                      await action();
                      setShown(false);
                    } catch (e) {
                      setError(e instanceof Error ? e.message : "Action failed");
                    } finally {
                      setBusy(false);
                    }
                  })();
                }}
              >
                {confirmLabel}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}

// Convenience wrapper: own button + confirmation dialog.
export function ConfirmAction({
  title,
  body,
  label,
  confirmLabel,
  danger = true,
  icon,
  action,
}: {
  title: string;
  body: ReactNode;
  label: string;
  confirmLabel?: string;
  danger?: boolean;
  icon?: ReactNode;
  action: () => Promise<void>;
}) {
  return (
    <ConfirmDialog
      title={title}
      body={body}
      confirmLabel={confirmLabel ?? label}
      danger={danger}
      trigger={(open) => (
        <Button
          size="sm"
          type="button"
          variant={danger ? "danger-soft" : "secondary"}
          className="shrink-0"
          aria-label={icon ? label : undefined}
          onPress={open}
        >
          <BarLabel icon={icon}>{label}</BarLabel>
        </Button>
      )}
      action={action}
    />  );
}

// Icon-only trigger for a destructive row action: the same round button look as
// the pages list's Actions column, opening the same confirmation dialog.
export function IconConfirmAction({
  title,
  body,
  label,
  confirmLabel,
  danger = true,
  icon,
  action,
}: {
  title: string;
  body: ReactNode;
  label: string;
  confirmLabel?: string;
  danger?: boolean;
  icon: ReactNode;
  action: () => Promise<void>;
}) {
  return (
    <ConfirmDialog
      title={title}
      body={body}
      confirmLabel={confirmLabel ?? label}
      danger={danger}
      trigger={(open) => (
        <span className="inline-flex" title={label}>
          <Button size="sm" type="button" variant={danger ? "danger-soft" : "tertiary"} className="size-8 min-w-8 rounded-full p-0" aria-label={label} onPress={open}>
            <span className="[&_svg]:size-3.5 sm:[&_svg]:size-4">{icon}</span>
          </Button>
        </span>
      )}
      action={action}
    />
  );
}

// Prompt shown when in-progress edits are about to be lost (a blocked router
// navigation). "Keep editing" cancels the navigation; "Discard" lets it run.
export function UnsavedChangesDialog({
  guard,
  title = "Unsaved changes",
  body = "This page has edits that have not been saved. Leaving now discards them.",
}: {
  guard: { blocked: boolean; proceed: () => void; reset: () => void };
  title?: string;
  body?: string;
}) {
  if (!guard.blocked) return null;
  return (
    <AlertDialog.Backdrop isOpen onOpenChange={() => guard.reset()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="warning" />
            <AlertDialog.Heading>{title}</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <p className="text-sm">{body}</p>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button type="button" variant="primary" onPress={guard.reset}>
              Keep editing
            </Button>
            <Button type="button" variant="danger" onPress={guard.proceed}>
              Discard changes
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}

// Password field with a show/hide toggle. Both screens that ask for one use it —
// the sign-in form and the first-run setup form — because a password nobody can
// read back is the one field on those screens people get wrong.
//
// The toggle is a real button inside the field's suffix, so type="button" keeps
// it from submitting the form it sits in, and the suffix keeps its own symmetric
// padding: the divider is its left border, so trimming one side only jams the
// icon against the edge (HeroUI's own example does exactly that with pe-0).
export function PasswordField({
  name,
  label,
  value,
  onChange,
  autoComplete = "current-password",
  placeholder,
  autoFocus,
}: {
  name: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  autoComplete?: string;
  placeholder?: string;
  autoFocus?: boolean;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <TextField name={name} value={value} onChange={onChange} isRequired fullWidth autoFocus={autoFocus}>
      <Label>{label}</Label>
      <InputGroup>
        <InputGroup.Input type={visible ? "text" : "password"} autoComplete={autoComplete} placeholder={placeholder} />
        <InputGroup.Suffix className="px-2">
          <Button
            type="button"
            isIconOnly
            size="sm"
            variant="ghost"
            aria-label={visible ? "Hide password" : "Show password"}
            onPress={() => setVisible((current) => !current)}
          >
            {visible ? <EyeSlashIcon /> : <EyeIcon />}
          </Button>
        </InputGroup.Suffix>
      </InputGroup>
    </TextField>
  );
}

// Chrome-free layout for the sign-in and first-run screens. The logo is part of
// the card rather than floating above it.
export function AuthLayout({ title, subtitle, children }: { title: string; subtitle?: ReactNode; children: ReactNode }) {
  return (
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden bg-background-secondary px-4 py-10">
      {/* A soft accent wash behind the card, so the page is not a flat grey
          rectangle with a box on it. Purely decorative. */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -top-64 left-1/2 size-[46rem] -translate-x-1/2 rounded-full bg-accent/10 blur-3xl"
      />
      <Card className="relative w-full max-w-sm">
        <Card.Header className="items-center text-center">
          <img src={logo} alt="GoTail" width={96} height={96} className="mx-auto size-24 object-contain" />
          <Card.Title className="mt-3">{title}</Card.Title>
          {subtitle && <Card.Description>{subtitle}</Card.Description>}
        </Card.Header>
        <Card.Content>{children}</Card.Content>
      </Card>
    </div>
  );
}

// ActionBarSlotContext carries the node the shell renders below its content
// column, so FormActionBar can mount the bottom bar there: full width of the
// content area, and on the bottom edge of the screen whatever the page length.
export const ActionBarSlotContext = createContext<HTMLElement | null>(null);

export function useActionBarSlot() {
  return useContext(ActionBarSlotContext);
}

// The bar at the bottom of every editing screen (see .action-bar in index.css).
// One component for pages, snippets, settings, sites, groups and accounts, so
// the order of actions is the same everywhere:
//
//	[primary …] [hint]          [secondary …] [destructive]
//
// The bar mounts into the shell's action-bar slot, which the shell renders below
// the content column. That is what makes it span the whole content area (the
// column's own max width would box it in) and what keeps it on the bottom edge
// of a short screen, or pinned there while a long one scrolls. Only the buttons
// come from the screen, so every editing form reads the same. The inner row
// re-applies the gutter and the same --admin-content-width, lining the actions
// up with the form above.
//
// One row, always: the two button groups never shrink, and the hint between them
// absorbs whatever space is left, truncating instead of pushing a button onto a
// line of its own (its full text stays in the tooltip). It is dropped entirely
// below xl, where the row belongs to the buttons. Narrower than that and the
// groups wrap as whole units, which still reads as a bar and not as an orphan.
//
// Outside a shell (a test render) it falls back to rendering where it stands.
export function FormActionBar({
  children,
  hint,
  secondary,
  destructive,
}: {
  children: ReactNode;
  hint?: ReactNode;
  secondary?: ReactNode;
  destructive?: ReactNode;
}) {
  const slot = useActionBarSlot();
  const row = (
    <>
      <span className="flex shrink-0 flex-wrap items-center gap-2">{children}</span>
      {hint ? (
        <span
          className="hidden min-w-0 flex-1 truncate text-xs text-muted xl:block"
          title={typeof hint === "string" ? hint : undefined}
        >
          {hint}
        </span>
      ) : (
        <span className="flex-1" />
      )}
      {(secondary || destructive) && (
        // ms-auto so the group sits at the right edge on narrow screens too, where the
        // hint above is dropped and there is no flexible spacer left to push it there.
        // Above xl the hint does that job, so the auto margin stands aside.
        <span className="ms-auto flex shrink-0 flex-wrap items-center gap-2 xl:ms-0">
          {secondary}
          {destructive}
        </span>
      )}
    </>
  );

  if (!slot) {
    return (
      <div className="action-bar mt-6 border-t border-border">
        <div className="flex w-full flex-wrap items-center gap-2 py-3">{row}</div>
      </div>
    );
  }
  return createPortal(
    <div className="action-bar border-t border-border">
      <div className="mx-auto flex w-full max-w-[var(--admin-content-width)] flex-wrap items-center gap-2 px-4 py-3 sm:px-6 lg:px-8">
        {row}
      </div>
    </div>,
    slot
  );
}

// Friendly empty state for lists and tables: icon, message, optional action.
export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon?: ReactNode;
  title: string;
  description?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border px-6 py-12 text-center">
      {icon && <span className="grid size-10 place-items-center rounded-full bg-surface-secondary text-muted">{icon}</span>}
      <div>
        <p className="font-medium">{title}</p>
        {description && (
          <TypographyRoot color="muted" type="body-sm" className="mx-auto mt-1 block max-w-md">
            {description}
          </TypographyRoot>
        )}
      </div>
      {action}
    </div>
  );
}

// Numbered pagination over HeroUI's Pagination primitives: prev/next plus a
// windowed set of page numbers with ellipses. Hidden when there is one page.
export function Pager({ page, totalPages, onPage }: { page: number; totalPages: number; onPage: (p: number) => void }) {
  if (!Number.isFinite(totalPages) || totalPages <= 1) return null;
  const pages = pagerWindow(page, totalPages);
  return (
    <Pagination.Root className="mt-3 justify-end">
      <Pagination.Content>
        <Pagination.Item>
          <Pagination.Previous isDisabled={page <= 1} onPress={() => onPage(page - 1)}>
            <Pagination.PreviousIcon>
              <ChevronLeftIcon className="size-4" />
            </Pagination.PreviousIcon>
          </Pagination.Previous>
        </Pagination.Item>
        {pages.map((p, i) =>
          p === null ? (
            <Pagination.Item key={`gap-${i}`}>
              <Pagination.Ellipsis />
            </Pagination.Item>
          ) : (
            <Pagination.Item key={p}>
              <Pagination.Link isActive={p === page} onPress={() => onPage(p)}>
                {p}
              </Pagination.Link>
            </Pagination.Item>
          )
        )}
        <Pagination.Item>
          <Pagination.Next isDisabled={page >= totalPages} onPress={() => onPage(page + 1)}>
            <Pagination.NextIcon>
              <ChevronRightIcon className="size-4" />
            </Pagination.NextIcon>
          </Pagination.Next>
        </Pagination.Item>
      </Pagination.Content>
    </Pagination.Root>
  );
}

// Windowed page numbers: always the ends, a ±2 span around the current page.
function pagerWindow(page: number, total: number): (number | null)[] {
  const out: (number | null)[] = [];
  const push = (p: number) => {
    if (out[out.length - 1] !== p) out.push(p);
  };
  if (total <= 7) {
    for (let i = 1; i <= total; i++) push(i);
    return out;
  }
  push(1);
  const lo = Math.max(2, page - 2);
  const hi = Math.min(total - 1, page + 2);
  if (lo > 2) out.push(null);
  for (let i = lo; i <= hi; i++) push(i);
  if (hi < total - 1) out.push(null);
  push(total);
  return out;
}

// HeroUI SearchField: magnifier, input and a clear button.
export function SearchInput({ value, onChange, placeholder }: { value: string; onChange: (v: string) => void; placeholder?: string }) {
  return (
    <SearchField.Root value={value} onChange={onChange} fullWidth>
      <SearchField.Group>
        <SearchField.SearchIcon />
        <SearchField.Input placeholder={placeholder ?? "Search"} />
        {value && <SearchField.ClearButton onPress={() => onChange("")} />}
      </SearchField.Group>
    </SearchField.Root>
  );
}

// A dashboard metric that links to the section it counts.
export function StatCard({ label, value, to, icon }: { label: string; value: number | string; to?: string; icon?: ReactNode }) {
  const body = (
    <Card className={to ? "h-full transition-colors hover:bg-surface-hover" : "h-full"}>
      <Card.Content className="flex flex-row items-center gap-3">
        {icon && <span className="grid size-10 shrink-0 place-items-center text-muted">{icon}</span>}
        <div className="min-w-0">
          <div className="text-2xl font-semibold leading-tight">{value}</div>
          <TypographyRoot color="muted" type="body-sm" className="block truncate">
            {label}
          </TypographyRoot>
        </div>
      </Card.Content>
    </Card>
  );
  if (!to) return body;
  return (
    <Link to={to} className="block rounded-xl focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
      {body}
    </Link>
  );
}
