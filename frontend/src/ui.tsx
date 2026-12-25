// The small pieces of every screen: its header, what it says instead of content, and marks in a text.

import type { ReactNode } from "react";
import { Alert, Button, Chip, Heading, TypographyRoot } from "@heroui/react";
import { Link } from "react-router-dom";
import { ApiError } from "./api";
import { ButtonLink } from "./buttons";
import { formatDateTime, relativeTime } from "./format";
import { useClock, type Failure } from "./hooks";
import { ChevronRightIcon, CloseIcon, WarningIcon } from "./icons";
import type { Crumb, MediaImage } from "./types";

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

export function SectionTitle({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="mb-3 flex items-center justify-between gap-3">
      <Heading level={4}>{children}</Heading>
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
          <ButtonLink to={back} variant={gone ? "primary" : "outline"}>
            Back
          </ButtonLink>
        </div>
      }
    />
  );
}

export function MutedText({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <TypographyRoot color="muted" type="body-sm" className={className}>
      {children}
    </TypographyRoot>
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

// When says how long ago something was, or how long it takes until something that is planned. The time is in its tooltip.
export function When({ at = "", isPlanned }: { at?: string; isPlanned?: boolean }) {
  return <span className="whitespace-nowrap" title={formatDateTime(at)}>{useClock(() => relativeTime(at, isPlanned))}</span>;
}

export type Thumb = Pick<MediaImage, "file_url" | "thumb_url" | "position">;

// Thumbnail fills its box with an image, and keeps the focal point in view.
export const Thumbnail = ({ of, className }: { of: Thumb; className: string }) => (
  <img src={of.thumb_url || of.file_url} alt="" loading="lazy" className={`object-cover ${className}`} style={{ objectPosition: of.position }} />
);
