// The screens before the admin: signing in and the first account.

import { type ReactNode, useState } from "react";
import { Button, Card, FieldError, InputGroup, Label, TextField } from "@heroui/react";
import { logo, mark, name as brandName } from "./brand";
import { EyeIcon, EyeSlashIcon } from "./icons";

export function AuthLayout({ title, subtitle, children }: { title: string; subtitle?: ReactNode; children: ReactNode }) {
  return (
    <main className="relative flex min-h-screen items-center justify-center overflow-hidden bg-background-secondary px-4 py-10">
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
          <Card.Title className="mt-3" render={(props) => <h1 {...props} />}>
            {title}
          </Card.Title>
          {subtitle && <Card.Description>{subtitle}</Card.Description>}
        </Card.Header>
        <Card.Content>{children}</Card.Content>
      </Card>
    </main>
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
      <FieldError />
    </TextField>
  );
}
