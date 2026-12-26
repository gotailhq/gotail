// Buttons and links: to another screen, to the site, and round ones with only an icon. What leads somewhere is a link,
// also when it looks like a button: it can be opened in a new tab, and a screen reader says that it leads away.

import type { ComponentProps, ReactNode } from "react";
import { Button, buttonVariants, Focusable, Tooltip } from "@heroui/react";
import { Link } from "react-router-dom";

type ButtonProps = Omit<ComponentProps<typeof Button>, "children" | "size">;

type BarButtonProps = { icon?: ReactNode; children: string; variant?: ButtonProps["variant"] };

const NEW_TAB = { target: "_blank", rel: "noopener noreferrer" };
const ROUND = "size-8 min-w-8 rounded-full p-0";

// The tooltip is the name of a link that has only an icon. With an aria-label as well a screen reader says it twice.
function likeButton({ icon, children, variant }: BarButtonProps) {
  const name = icon ? children : undefined;
  return { className: buttonVariants({ size: "sm", variant }), title: name, children: icon ? <IconAndName icon={icon}>{children}</IconAndName> : children };
}

// ButtonLink leads to another screen. Use "outline" for secondary ones and "ghost" for quiet ones.
export const ButtonLink = ({ to, ...look }: BarButtonProps & { to: string }) => <Link to={to} {...likeButton(look)} />;

export const ExternalButton = ({ href, ...look }: BarButtonProps & { href: string }) => <a href={href} {...NEW_TAB} {...likeButton(look)} />;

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
        <IconAndName icon={icon}>{children}</IconAndName>
      </Button>
    </span>
  );
}

const IconAndName = ({ icon, children }: { icon: ReactNode; children: string }) => (
  <>
    <span className="[&_svg]:size-3.5 sm:[&_svg]:size-4">{icon}</span>
    <span className="bar-label hidden sm:inline">{children}</span>
  </>
);

// IconAction is a round icon button. HeroUI's Button drops a title, so the tooltip is on
// the wrapping span.
export function IconAction({
  label,
  of,
  hint,
  icon,
  variant = "ghost",
  onPress,
  isDisabled,
  active,
  onMouseDown,
}: {
  label: string;
  of?: string; // what it acts on, for a screen reader
  // Added to the tooltip after the label: what the action does, or why it cannot.
  hint?: string;
  icon: ReactNode;
  variant?: ButtonProps["variant"];
  onPress: () => void;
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
        className={`${ROUND} ${active ? "bg-accent-soft" : ""}`}
        aria-label={of ? `${label}: ${of}` : label}
        aria-pressed={active}
        isDisabled={isDisabled}
        onMouseDown={onMouseDown}
        onPress={onPress}
      >
        {icon}
      </Button>
    </span>
  );
}

const likeIcon = ({ label, icon }: { label: string; icon: ReactNode }) => ({ className: `${buttonVariants({ size: "sm", variant: "ghost" })} ${ROUND}`, title: label, children: icon });

export const IconLink = ({ to, ...look }: { to: string; label: string; icon: ReactNode }) => <Link to={to} {...likeIcon(look)} />;

export const ExternalIcon = ({ href, ...look }: { href: string; label: string; icon: ReactNode }) => <a href={href} {...NEW_TAB} {...likeIcon(look)} />;

// TextLink looks like HeroUI's Link, which would load the admin again for the Enter key.
export const TextLink = ({ to, children, className = "" }: { to: string; children: ReactNode; className?: string }) => (
  <Link to={to} className={`link ${className}`}>
    {children}
  </Link>
);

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
    <a href={href} {...NEW_TAB} className={className} title={title}>
      {children}
    </a>
  );
}

// Named shows what a strip of icons leaves out. It stays for a moment, so that the pointer can go to it: under a
// magnifier it may be beside the screen.
export function Named({ name, narrow, children }: { name: string; narrow: boolean; children: ComponentProps<typeof Focusable>["children"] }) {
  return (
    <Tooltip delay={0} closeDelay={200} isDisabled={!narrow}>
      <Focusable>{children}</Focusable>
      <Tooltip.Content placement="right">{name}</Tooltip.Content>
    </Tooltip>
  );
}
