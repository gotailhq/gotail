// The small pieces of every screen: its header, what it says instead of content, and marks in a text.

import { useCallback, useLayoutEffect, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { Alert, Button, Chip, TypographyRoot } from "@heroui/react";
import { useLandmark } from "react-aria";
import { Link } from "react-router-dom";
import { ApiError, SIGNED_OUT } from "./api";
import { ButtonLink } from "./buttons";
import { formatDateTime, relativeTime } from "./format";
import { useClock, type Failure } from "./hooks";
import { ChevronRightIcon, CloseIcon, WarningIcon } from "./icons";
import { STOPS } from "./keyboard";
import type { Crumb, MediaImage, Schedule } from "./types";

// Title is a heading of a screen: 1 is its name, 2 a section, 3 a part of one. A screen reader jumps from one to the next.
// HeroUI's Heading would tie the size to the level.
export function Title({ level, className = "", ...rest }: { level: 1 | 2 | 3 } & ComponentProps<"h1">) {
  const Tag = `h${level}` as const;
  return <Tag className={`typography typography--${level === 1 ? "h2" : "h4"} ${className}`} {...rest} />;
}

// Part is a part of the screen that the F6 key leads to, and back from. React Aria does so for the messages by itself.
export function Part({ label, ...rest }: { label: string } & ComponentProps<"div">) {
  const ref = useRef<HTMLDivElement>(null);
  const focus = useCallback(() => ref.current!.querySelector<HTMLElement>(STOPS)?.focus(), []);
  const { landmarkProps } = useLandmark({ role: "region", "aria-label": label, focus }, ref);
  return <div ref={ref} {...rest} {...landmarkProps} />;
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
  const isForm = unsaved !== undefined;
  // It has its place before it is seen, or the first letter would move the whole form down where there is little room. On a small
  // phone it is beside "Published" and "Unpublished changes".
  const edits = isForm && (
    <Chip color="accent" variant="soft" style={{ visibility: unsaved ? undefined : "hidden" }} className={children ? "sm:order-first" : "max-sm:absolute max-sm:top-full max-sm:left-0 max-sm:mt-2"}>
      <span className="max-[23.5rem]:hidden">Unsaved edits</span>
      <span className="hidden max-[23.5rem]:inline">Unsaved</span>
    </Chip>
  );
  return (
    <>
      {crumbs && crumbs.length > 0 && <Crumbs crumbs={crumbs} />}
      <div className={`relative flex flex-wrap items-start justify-between gap-3 ${isForm && !children ? "mb-10 sm:mb-5" : "mb-5"} ${isForm ? "max-sm:gap-y-2" : ""}`}>
        <div className="min-w-0 grow basis-64">
          <Title level={1} tabIndex={-1} className="[overflow-wrap:anywhere] outline-none">
            {title}
          </Title>
          {description && (
            <TypographyRoot color="muted" type="body-sm" className="mt-1 block wrap-anywhere">
              {description}
            </TypographyRoot>
          )}
        </div>
        {children ? (
          // On a phone the state of a page is above its title.
          <div className={`flex flex-wrap items-center gap-2 sm:shrink-0 ${isForm ? "max-sm:order-first max-sm:basis-full max-sm:gap-1.5" : ""}`}>
            {children}
            {edits}
          </div>
        ) : (
          edits
        )}
      </div>
    </>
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

export function SectionTitle({ children, action, level = 2 }: { children: ReactNode; action?: ReactNode; level?: 2 | 3 }) {
  return (
    <div className="mb-3 flex items-center justify-between gap-3">
      <Title level={level}>{children}</Title>
      {action}
    </div>
  );
}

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

const showIt = (el: HTMLElement | null) => el?.scrollIntoView({ block: "nearest" });

// DialogError says in a dialog why the server has refused. With a large zoom it would be below the edge. That somebody has been signed out
// is for SignInAgain to say: here it would still be there after that.
export const DialogError = ({ children, className = "text-sm" }: { children: string; className?: string }) =>
  children !== SIGNED_OUT && (
    <p role="alert" ref={showIt} className={`text-danger-soft-foreground ${className}`}>
      {children}
    </p>
  );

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
    <div role="alert">
      <EmptyState
        icon={<WarningIcon className="size-5" />}
        title={gone ? `This ${noun} does not exist` : `The ${noun} could not be loaded`}
        description={gone ? "It may have been deleted, or the address is wrong." : error.message}
        action={
          <div className="flex flex-wrap items-center justify-center gap-2">
            {!gone && (
              <Button size="sm" onPress={() => void retry()}>
                Try again
              </Button>
            )}
            <ButtonLink to={back} variant={gone ? "primary" : "outline"}>
              Back
            </ButtonLink>
          </div>
        }
      />
    </div>
  );
}

export function MutedText({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <TypographyRoot color="muted" type="body-sm" className={className}>
      {children}
    </TypographyRoot>
  );
}

type State = { live: boolean; changed?: boolean; review?: string; schedule?: Schedule };
type Label = { text: string; color: "success" | "warning" | "accent" | "danger" };

// nextOf says what comes next for a page. Whoever has set a time has decided, so nobody has to review the page, and a review
// is about changes anyway.
function nextOf({ live, changed, review, schedule }: State): Label | undefined {
  if (schedule?.failure) return { text: notLive(schedule.at), color: "danger" };
  if (schedule) return { text: `${live ? "Updates" : "Live"} ${relativeTime(schedule.at, true)}`, color: "accent" };
  if (review === "waiting") return { text: "Waiting for review", color: "accent" };
  if (review === "rejected") return { text: "Sent back", color: "danger" };
  if (live && changed) return { text: "Unpublished changes", color: "warning" };
}

const nowOf = ({ live }: State): Label => (live ? { text: "Published", color: "success" } : { text: "Draft", color: "warning" });

// stateOf is what matters most about a page, where there is room for one label only.
export const stateOf = (page: State) => nextOf(page) ?? nowOf(page);

// PageStatus says what visitors see and what comes next. More than two labels are too much for a list.
export function PageStatus(page: State) {
  useClock(() => nextOf(page)?.text ?? ""); // "in 2 hours" does not stay true
  const now = nowOf(page), next = nextOf(page), { at, set_by, failure } = page.schedule ?? {};
  const details = failure || (at && `${formatDateTime(at)}${set_by && `, set by ${set_by}`}`);
  return (
    <span className="inline-flex flex-wrap gap-1.5 whitespace-nowrap @min-[56rem]:flex-nowrap">
      <Chip color={now.color} variant="soft">{now.text}</Chip>
      {next && (
        <span className="inline-flex" title={details}>
          <Chip color={next.color} variant="soft">
            {next.text}
            {details && <span className="sr-only">, {details}</span>}
          </Chip>
        </span>
      )}
    </span>
  );
}

// notLive words a failure. That a page will not go live is often known before its time.
export const notLive = (at: string) => (new Date(at) > new Date() ? "Cannot go live" : "Could not go live");

// StateBanner is above the form of a page that waits for something or somebody.
export function StateBanner({ label, icon, isBad = false, actions, children }: { label: string; icon: ReactNode; isBad?: boolean; actions?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={label} className="mb-5 flex max-w-3xl gap-3.5 rounded-3xl border border-border bg-surface p-4 text-sm shadow-sm">
      <span className={`grid size-9 shrink-0 place-items-center rounded-full ${isBad ? "bg-danger-soft text-danger-soft-foreground" : "bg-accent-soft text-accent-soft-foreground"}`}>{icon}</span>
      <div className="min-w-0 flex-1">
        {children}
        {actions && <div className="mt-3 flex flex-wrap gap-2">{actions}</div>}
      </div>
    </section>
  );
}

// Gliding opens and closes the place of a banner slowly, so that the form below it does not jump while somebody types.
export function Gliding({ children }: { children: ReactNode }) {
  const isOpen = !!children;
  const [isThere, setThere] = useState(isOpen);
  const place = useRef<HTMLDivElement>(null);
  const last = useRef(children); // for its way out
  if (isOpen) last.current = children;
  useLayoutEffect(() => {
    const arrive = () => setThere(isOpen);
    if (isOpen === isThere) return;
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return arrive();
    const shut = { height: 0, opacity: 0 };
    const open = { height: `${place.current!.offsetHeight}px`, opacity: 1 };
    // It stays shut until React has taken it away, or it would be back for a moment.
    const glide = place.current!.animate(isOpen ? [shut, open] : [open, shut], { duration: 200, easing: "ease-out", fill: "forwards" });
    glide.onfinish = arrive;
    return () => glide.cancel();
  }, [isOpen, isThere]);
  if (!isOpen && !isThere) return null;
  return (
    <div ref={place} className="ring-room flow-root" inert={!isOpen}>
      {last.current}
    </div>
  );
}

// When says how long ago something was, or how long it takes until something that is planned. The time is in its tooltip,
// which a screen reader does not say, and so is who has done it. Beside what is planned it stands anyway.
export function When({ at = "", by, isPlanned }: { at?: string; by?: string; isPlanned?: boolean }) {
  const time = formatDateTime(at) + (by ? `, by ${by}` : "");
  return (
    <span className="whitespace-nowrap" title={time}>
      <Ago at={at} isPlanned={isPlanned} />
      {!isPlanned && <span className="sr-only">, {time}</span>}
    </span>
  );
}

// Ago is only the words, for a place where the time is already.
export const Ago = ({ at, isPlanned }: { at: string; isPlanned?: boolean }) => useClock(() => relativeTime(at, isPlanned));

export type Thumb = Pick<MediaImage, "file_url" | "thumb_url" | "position">;

// Thumbnail fills its box with an image, and keeps the focal point in view. An SVG, which has no small copy, is shown whole.
export const Thumbnail = ({ of, className }: { of: Thumb; className: string }) => (
  <img src={of.thumb_url || of.file_url} alt="" loading="lazy" className={`${of.thumb_url ? "object-cover" : "drawing object-contain"} ${className}`} style={{ objectPosition: of.position }} />
);
