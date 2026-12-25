// Buttons and links: to another screen, to the site, and round ones with only an icon.

import type { ComponentProps, ReactNode } from "react";
import { Button, Focusable, Link as HeroLink, Tooltip } from "@heroui/react";
import { useHref, useLinkClickHandler, useNavigate } from "react-router-dom";

type ButtonProps = Omit<ComponentProps<typeof Button>, "children" | "size">;

type BarButtonProps = { icon?: ReactNode; children: string; variant?: ButtonProps["variant"] };

// ButtonLink is a button that navigates. Use "outline" for secondary actions and "ghost"
// for quiet ones.
export function ButtonLink({ to, ...button }: BarButtonProps & { to: string }) {
  const nav = useNavigate();
  return <BarButton {...button} onPress={() => nav(to)} />;
}

export function ExternalButton({ href, ...button }: BarButtonProps & { href: string }) {
  return <BarButton {...button} onPress={() => window.open(href, "_blank", "noopener")} />;
}

// ToggleAction switches something on and off.
export function ToggleAction({ isOn, onChange, ...button }: BarButtonProps & { isOn: boolean; onChange: (isOn: boolean) => void }) {
  return <BarButton {...button} variant={isOn ? "primary" : "tertiary"} aria-pressed={isOn} onPress={() => onChange(!isOn)} />;
}

// BarButton has a name, and an icon that is all there is of it where there is no room. The name is then the tooltip,
// which is on a span because HeroUI's Button drops a title.
export function BarButton({ icon, children, ...button }: ButtonProps & { icon?: ReactNode; children: string }) {
  if (!icon) return <Button size="sm" {...button}>{children}</Button>;
  return (
    <span className="inline-flex" title={children}>
      <Button size="sm" aria-label={children} {...button}>
        <span className="[&_svg]:size-3.5 sm:[&_svg]:size-4">{icon}</span>
        <span className="bar-label hidden sm:inline">{children}</span>
      </Button>
    </span>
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
  variant?: ButtonProps["variant"];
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

export function IconLink({ to, ...icon }: { to: string; label: string; icon: ReactNode }) {
  const nav = useNavigate();
  return <IconAction {...icon} onPress={() => nav(to)} />;
}

// A HeroUI Link that goes through the router. useHref adds the /admin prefix.
export function TextLink({ to, children, className }: { to: string; children: ReactNode; className?: string }) {
  const go = useLinkClickHandler(to);
  return (
    // The handler leaves Ctrl+click and the like to the browser.
    <HeroLink href={useHref(to)} className={className} onClick={(e) => go(e as React.MouseEvent<HTMLAnchorElement>)}>
      {children}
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

// Named shows what a strip of icons leaves out.
export function Named({ name, narrow, children }: { name: string; narrow: boolean; children: ComponentProps<typeof Focusable>["children"] }) {
  return (
    <Tooltip delay={0} closeDelay={0} isDisabled={!narrow}>
      <Focusable>{children}</Focusable>
      <Tooltip.Content placement="right">{name}</Tooltip.Content>
    </Tooltip>
  );
}
