// Shared UI primitives built on HeroUI v3 components (heroui.com/docs/react/components).
// These replace the old hand-rolled Tailwind class strings so every page uses
// the same accessible, theme-aware controls.

import { useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Alert, AlertDialog, Breadcrumbs, Button, Chip, Heading, Link as HeroLink, Spinner, TypographyRoot } from "@heroui/react";
import type { Crumb } from "./types";
import { useToast } from "./toast";

// Muted secondary text (HeroUI theme token).
export const muted = "text-muted";

// Inline error banner — replaces the repeated red-box markup across pages.
export function ErrorBanner({ children }: { children: ReactNode }) {
  return (
    <Alert status="danger" className="mb-3">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Description>{children}</Alert.Description>
      </Alert.Content>
    </Alert>
  );
}

// Centered loading indicator for page loads.
export function Loading() {
  return (
    <div className="flex justify-center py-10">
      <Spinner />
    </div>
  );
}

export function PageHeader({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="mb-5 flex items-center justify-between gap-3">
      <Heading level={3}>{title}</Heading>
      {children}
    </div>
  );
}

// Section heading inside a card (HeroUI Typography h4).
export function SectionTitle({ children }: { children: ReactNode }) {
  return (
    <div className="mb-3 flex items-center justify-between gap-3">
      <Heading level={4}>{children}</Heading>
    </div>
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
// triggering a full page reload (which would lose the /admin basename).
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
  return (
    <HeroLink
      href={to}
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
}: {
  to: string;
  children: ReactNode;
  variant?: "primary" | "secondary" | "tertiary" | "ghost" | "outline" | "danger" | "danger-soft";
  size?: "sm" | "md" | "lg";
}) {
  const nav = useNavigate();
  return (
    <Button size={size} variant={variant} onPress={() => nav(to)}>
      {children}
    </Button>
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

// Breadcrumb trail rendered with HeroUI Breadcrumbs; items that carry a URL
// use the SPA router (the API sends router paths, not absolute URLs).
export function Crumbs({ crumbs }: { crumbs: Crumb[] }) {
  return (
    <Breadcrumbs className="mb-3">
      {crumbs.map((c, i) =>
        c.url ? (
          <Breadcrumbs.Item
            key={i}
            render={(props) => (
              <li {...(props as Record<string, unknown>)}>
                <Link to={c.url!} className="breadcrumbs__link">
                  {c.label}
                </Link>
              </li>
            )}
          >
            {c.label}
          </Breadcrumbs.Item>
        ) : (
          <Breadcrumbs.Item key={i}>{c.label}</Breadcrumbs.Item>
        )
      )}
    </Breadcrumbs>
  );
}

// Destructive-action confirmation dialog (replaces window.confirm). The
// dialog requires an explicit choice: HeroUI alert dialogs are not dismissable
// by backdrop click or Escape, so a destructive action can never be triggered
// accidentally.
export function ConfirmAction({
  title,
  body,
  label,
  danger = true,
  action,
}: {
  title: string;
  body: string;
  label: string;
  danger?: boolean;
  action: () => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const toast = useToast();

  return (
    <>
      <Button size="sm" type="button" variant={danger ? "danger-soft" : "secondary"} onPress={() => setOpen(true)}>
        {label}
      </Button>
      <AlertDialog.Backdrop isOpen={open} onOpenChange={setOpen}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status={danger ? "danger" : "warning"} />
              <AlertDialog.Heading>{title}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p>{body}</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" type="button" variant="ghost">
                Cancel
              </Button>
              <Button
                isPending={busy}
                type="button"
                variant={danger ? "danger" : "primary"}
                onPress={() => {
                  void (async () => {
                    setBusy(true);
                    try {
                      await action();
                      setOpen(false);
                    } catch (e) {
                      toast("err", e instanceof Error ? e.message : "Action failed");
                    } finally {
                      setBusy(false);
                    }
                  })();
                }}
              >
                {label}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}
