// Shared UI components, built on HeroUI v3.

import { createContext, useContext, useEffect, useId, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Link, useHref, useLinkClickHandler, useNavigate } from "react-router-dom";
import { Alert, AlertDialog, Button, Card, Chip, Focusable, Heading, InputGroup, Label, Link as HeroLink, Pagination, SearchField, TextField, Tooltip, TypographyRoot } from "@heroui/react";
import type { Failure } from "./hooks";
import type { Crumb, MediaImage } from "./types";
import { logo, mark, name as brandName } from "./brand";
import { ApiError } from "./api";
import { count } from "./format";
import { ChevronLeftIcon, ChevronRightIcon, CloseIcon, EyeIcon, EyeSlashIcon, TrashIcon, WarningIcon } from "./icons";

export const muted = "text-muted";

export function ErrorBanner({ children, onDismiss }: { children: ReactNode; onDismiss?: () => void }) {
  return (
    <Alert status="danger" role="alert" className="mb-4">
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

export function FailureBanner({ failure, retry }: { failure: Failure; retry?: () => unknown }) {
  if (!failure.message) return null;
  return (
    <ErrorBanner onDismiss={failure.dismiss}>
      {failure.message}
      {retry && failure.isLoad && (
        <button type="button" onClick={() => void retry()} className="ml-2 cursor-pointer underline">
          Retry
        </button>
      )}
    </ErrorBanner>
  );
}

// BarNotice is a line above the buttons of a form, in view wherever the form is scrolled to.
export function BarNotice({ isError = false, children, action }: { isError?: boolean; children: ReactNode; action?: ReactNode }) {
  return (
    <div role={isError ? "alert" : "status"} className={`border-b border-border ${isError ? "bg-danger-soft text-danger-soft-foreground" : "bg-warning-soft text-warning-soft-foreground"}`}>
      <div className="mx-auto flex w-full max-w-[var(--admin-content-width)] items-center gap-3 px-4 py-2 text-sm sm:px-6 lg:px-8">
        <WarningIcon className="size-4 shrink-0" />
        <span className="min-w-0 flex-1">{children}</span>
        {action}
      </div>
    </div>
  );
}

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
  unsaved,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  crumbs?: Crumb[];
  unsaved?: boolean; // for a form
  children?: ReactNode;
}) {
  return (
    <>
      {crumbs && crumbs.length > 0 && <Crumbs crumbs={crumbs} />}
      <div className={`relative flex flex-wrap items-start justify-between gap-3 ${unsaved === undefined ? "mb-5" : "mb-10 sm:mb-5"}`}>
        <div className="min-w-0 grow basis-64">
          <Heading level={2} className="[overflow-wrap:anywhere]">
            {title}
          </Heading>
          {description && (
            <TypographyRoot color="muted" type="body-sm" className="mt-1 block">
              {description}
            </TypographyRoot>
          )}
        </div>
        {children && <div className="flex flex-wrap items-center gap-2 sm:shrink-0">{children}</div>}
        {/* On a phone it has a place of its own, or the first letter would move the whole form down. */}
        {unsaved && (
          <Chip color="accent" variant="soft" className="max-sm:absolute max-sm:top-full max-sm:left-0 max-sm:mt-2">
            Unsaved edits
          </Chip>
        )}
      </div>
    </>
  );
}

export function SectionTitle({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="mb-3 flex items-center justify-between gap-3">
      <Heading level={4}>{children}</Heading>
      {action}
    </div>
  );
}

// FormSection is one collapsible panel of a form. Collapsed fields stay mounted, hidden by
// CSS, because unmounting would lose the state of the rich text and StreamField editors.
export function FormSection({ title, children }: { title: string; children: ReactNode }) {
  const [open, setOpen] = useState(true);
  const bodyId = useId();
  const section = useRef<HTMLElement>(null);
  const body = useRef<HTMLDivElement>(null);

  // Tall sections take longer, so that they do not jerk the page.
  function toggle() {
    const height = body.current?.getBoundingClientRect().height ?? 0;
    section.current?.style.setProperty("--form-section-duration", `${Math.round(Math.min(360, Math.max(200, height / 10)))}ms`);
    setOpen((current) => !current);
  }

  // Fields before the first panel have no heading.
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

export type Thumb = Pick<MediaImage, "file_url" | "thumb_url" | "position">;

// Thumbnail fills its box with an image, and keeps the focal point in view.
export const Thumbnail = ({ of, className }: { of: Thumb; className: string }) => (
  <img src={of.thumb_url || of.file_url} alt="" loading="lazy" className={`object-cover ${className}`} style={{ objectPosition: of.position }} />
);

export function MutedText({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <TypographyRoot color="muted" type="body-sm" className={className}>
      {children}
    </TypographyRoot>
  );
}

export function LengthHint({ text, max = 0 }: { text: string; max?: number }) {
  const left = max - [...text].length;
  if (!max || left > max / 5) return null;
  return (
    <span className={`mt-1 block text-xs ${left < 0 ? "text-danger-soft-foreground" : "text-muted"}`}>
      {left < 0 ? `${count(-left, "character")} too many` : `${count(left, "character")} left`}
    </span>
  );
}

// A HeroUI Link that goes through the router. useHref adds the /admin prefix.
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
  const go = useLinkClickHandler(to);
  return (
    // The handler leaves Ctrl+click and the like to the browser.
    <HeroLink href={useHref(to)} className={className} onClick={(e) => go(e as React.MouseEvent<HTMLAnchorElement>)}>
      <span title={title}>{children}</span>
    </HeroLink>
  );
}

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
      <span className="bar-label hidden sm:inline">{children}</span>
    </>
  );
}

// Titled has the name of a button whose words a small bar hides. HeroUI's Button drops a title.
function Titled({ title, children }: { title: ReactNode; children: ReactNode }) {
  return typeof title === "string" ? (
    <span className="inline-flex" title={title}>
      {children}
    </span>
  ) : (
    children
  );
}

// ActionButton is a button that navigates. Use "outline" for secondary actions and "ghost"
// for quiet ones.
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
    <Titled title={icon && children}>
      <Button
        size={size}
        variant={variant}
        aria-label={icon && typeof children === "string" ? children : undefined}
        onPress={() => nav(to)}
      >
        <BarLabel icon={icon}>{children}</BarLabel>
      </Button>
    </Titled>
  );
}

// ToggleAction switches something on and off.
export function ToggleAction({ isOn, icon, children, onChange }: { isOn: boolean; icon: ReactNode; children: string; onChange: (isOn: boolean) => void }) {
  return (
    <Titled title={children}>
      <Button size="sm" variant={isOn ? "primary" : "tertiary"} aria-label={children} aria-pressed={isOn} onPress={() => onChange(!isOn)}>
        <BarLabel icon={icon}>{children}</BarLabel>
      </Button>
    </Titled>
  );
}

// Named shows what a strip of icons leaves out.
export function Named({ name, narrow, children }: { name: string; narrow: boolean; children: ComponentProps<typeof Focusable>["children"] }) {
  return (
    <Tooltip delay={0} closeDelay={0} isDisabled={!narrow}>
      <Focusable>{children}</Focusable>
      <Tooltip.Content placement="right">{name}</Tooltip.Content>
    </Tooltip>
  );
}

// IconAction is a round icon button. HeroUI's Button drops a title, so the tooltip is on
// the wrapping span.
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
  // Added to the tooltip after the label: what the action does, or why it cannot.
  hint?: string;
  icon: ReactNode;
  variant?: "primary" | "secondary" | "tertiary" | "ghost" | "outline" | "danger" | "danger-soft";
  onPress?: () => void;
  href?: string;
  isDisabled?: boolean;
  active?: boolean;
  // Runs before the click: the rich text toolbar uses it to keep the selection.
  onMouseDown?: React.MouseEventHandler<HTMLButtonElement>;
}) {
  return (
    <span className="inline-flex" title={hint ? `${label} — ${hint}` : label}>
      <Button
        size="sm"
        variant={active ? "secondary" : variant}
        className={`size-8 min-w-8 rounded-full p-0 ${active ? "bg-accent-soft" : ""}`}
        aria-label={label}
        aria-pressed={active}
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
    <Titled title={icon && children}>
      <Button
        size={size}
        variant={variant}
        aria-label={icon && typeof children === "string" ? children : undefined}
        onPress={() => window.open(href, "_blank", "noopener")}
      >
        <BarLabel icon={icon}>{children}</BarLabel>
      </Button>
    </Titled>
  );
}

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


export function PageStatus({ live, changed, review }: { live: boolean; changed?: boolean; review?: string }) {
  return (
    <span className="inline-flex flex-wrap gap-1.5">
      {live ? <Chip color="success" variant="soft">Published</Chip> : <Chip color="warning" variant="soft">Draft</Chip>}
      {live && changed && <Chip color="warning" variant="soft">Unpublished changes</Chip>}
      {review === "waiting" && <Chip color="accent" variant="soft">Waiting for review</Chip>}
      {review === "rejected" && <Chip color="danger" variant="soft">Sent back</Chip>}
    </span>
  );
}

export function Crumbs({ crumbs }: { crumbs: Crumb[] }) {
  return (
    <nav aria-label="Breadcrumbs" className="mb-3">
      <ol className="breadcrumbs min-w-0 flex-wrap gap-y-1">
        {crumbs.map((c, i) => (
          <CrumbItem key={i} crumb={c} isLast={i === crumbs.length - 1} />
        ))}
      </ol>
    </nav>
  );
}

function CrumbItem({ crumb, isLast }: { crumb: Crumb; isLast: boolean }) {
  return (
    <li className="breadcrumbs__item max-w-full min-w-0 shrink" aria-current={isLast ? "page" : undefined}>
      {crumb.url && !isLast ? (
        <Link to={crumb.url} className="breadcrumbs__link truncate">
          {crumb.label}
        </Link>
      ) : (
        <span className="breadcrumbs__link truncate" data-current="true">
          {crumb.label}
        </span>
      )}
      {!isLast && <ChevronRightIcon className="breadcrumbs__separator" />}
    </li>
  );
}

// ConfirmDialog asks before an action and shows its failure inside the dialog. HeroUI does
// not close it on Escape or a click outside.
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
  // Renders the opening button. Leave it out to control the dialog with isOpen.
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
    if (next) setError(null);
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
                <p className="mt-3 text-xs text-danger-soft-foreground" role="alert">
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
        <Titled title={icon && label}>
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
        </Titled>
      )}
      action={action}
    />  );
}

export function DeleteAction({ title, body, label = "Delete", action }: { title: string; body: ReactNode; label?: string; action: () => Promise<void> }) {
  return (
    <ConfirmDialog
      title={title}
      body={body}
      confirmLabel="Delete"
      trigger={(open) => (
        <span className="inline-flex" title={label}>
          <Button size="sm" type="button" variant="ghost" className="size-8 min-w-8 rounded-full p-0 text-muted hover:bg-danger-soft hover:text-danger-soft-foreground" aria-label={label} onPress={open}>
            <TrashIcon className="size-4" />
          </Button>
        </span>
      )}
      action={action}
    />
  );
}

// Asks before a blocked navigation throws edits away (see useUnsavedChanges).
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

export function AuthLayout({ title, subtitle, children }: { title: string; subtitle?: ReactNode; children: ReactNode }) {
  return (
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden bg-background-secondary px-4 py-10">
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -top-64 left-1/2 size-[46rem] -translate-x-1/2 rounded-full bg-accent/10 blur-3xl"
      />
      <Card className="relative w-full max-w-sm">
        <Card.Header className="items-center text-center">
          {logo && <img src={logo} alt={brandName} width={96} height={96} className="mx-auto size-24 object-contain dark:hidden" />}
          <span className={`text-2xl font-semibold tracking-tight ${logo ? "hidden dark:block" : "block"}`}>
            <img src={mark} alt="" width={72} height={72} className="mx-auto mb-1 size-18 object-contain" />
            {brandName}
          </span>
          <Card.Title className="mt-3">{title}</Card.Title>
          {subtitle && <Card.Description>{subtitle}</Card.Description>}
        </Card.Header>
        <Card.Content>{children}</Card.Content>
      </Card>
    </div>
  );
}

// The node below the content column, where FormActionBar puts the bar.
export const ActionBarSlotContext = createContext<HTMLElement | null>(null);

// SidePanelSlotContext is a place beside the content column, for what goes along with a form.
export const SidePanelSlotContext = createContext<HTMLElement | null>(null);

export function useActionBarSlot() {
  return useContext(ActionBarSlotContext);
}

// FormActionBar is the bar at the bottom of every editing screen:
//
//	[primary …] [hint]          [secondary …] [destructive]
//
// It renders into the shell's slot, which spans the content area and sticks to the bottom
// edge. Without a shell it renders in place.
export function FormActionBar({
  children,
  failure,
  notice,
  hint,
  secondary,
  destructive,
}: {
  children: ReactNode;
  failure?: Failure;
  notice?: ReactNode;
  hint?: ReactNode;
  secondary?: ReactNode;
  destructive?: ReactNode;
}) {
  const slot = useActionBarSlot();
  const notices = (
    <>
      {failure?.message && (
        <BarNotice isError action={<IconAction label="Dismiss" icon={<CloseIcon className="size-4" />} onPress={failure.dismiss} />}>
          {failure.message}
        </BarNotice>
      )}
      {notice}
    </>
  );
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
        // Below xl there is no hint to push this group to the right edge.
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
        {notices}
        <div className="flex w-full flex-wrap items-center gap-2 py-3">{row}</div>
      </div>
    );
  }
  return createPortal(
    <div className="action-bar border-t border-border">
      {notices}
      <div className="mx-auto flex w-full max-w-[var(--admin-content-width)] flex-wrap items-center gap-2 px-4 py-3 sm:px-6 lg:px-8">
        {row}
      </div>
    </div>,
    slot
  );
}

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
          <TypographyRoot color="muted" type="body-sm" className="mx-auto mt-1 block max-w-md text-center">
            {description}
          </TypographyRoot>
        )}
      </div>
      {action && <div className="[&_.bar-label]:inline">{action}</div>}
    </div>
  );
}

export function LoadFailure({ error, noun, back, retry }: { error: Error; noun: string; back: string; retry: () => unknown }) {
  const gone = error instanceof ApiError && error.status === 404;
  return (
    <EmptyState
      icon={<WarningIcon className="size-5" />}
      title={gone ? `This ${noun} does not exist` : `The ${noun} could not be loaded`}
      description={gone ? "It may have been deleted, or the address is wrong." : error instanceof ApiError ? error.message : "The server does not answer."}
      action={
        <div className="flex flex-wrap items-center justify-center gap-2">
          {!gone && (
            <Button size="sm" onPress={() => void retry()}>
              Try again
            </Button>
          )}
          <ActionButton to={back} variant={gone ? "primary" : "outline"}>
            Back
          </ActionButton>
        </div>
      }
    />
  );
}

export function FormSkeleton() {
  return (
    <Card className="late max-w-3xl" aria-hidden="true">
      <Card.Content className="animate-pulse space-y-6">
        {[0, 1, 2].map((i) => (
          <div key={i} className="space-y-2">
            <span className="block h-3.5 w-24 rounded bg-surface-secondary" />
            <span className="block h-9 rounded-lg bg-surface-secondary" />
          </div>
        ))}
      </Card.Content>
    </Card>
  );
}

export function Pager({ page, totalPages, onPage }: { page: number; totalPages: number; onPage: (p: number) => void }) {
  // Deleting the last rows can leave the list on a page that is gone.
  const last = Math.max(1, totalPages);
  useEffect(() => {
    if (page > last) onPage(last);
  }, [page, last, onPage]);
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

export function SearchInput({ value, onChange, placeholder = "Search" }: { value: string; onChange: (v: string) => void; placeholder?: string }) {
  return (
    <SearchField.Root aria-label={placeholder} value={value} onChange={onChange} fullWidth>
      <SearchField.Group>
        <SearchField.SearchIcon />
        <SearchField.Input placeholder={placeholder} />
        {value && <SearchField.ClearButton onPress={() => onChange("")} />}
      </SearchField.Group>
    </SearchField.Root>
  );
}
