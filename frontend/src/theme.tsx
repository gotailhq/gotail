import { useState } from "react";
import { Card, ToggleButton, ToggleButtonGroup } from "@heroui/react";
import { MutedText, SectionTitle } from "./ui";

const KEY = "gotail.theme"; // read by public/assets/theme.js, and by the welcome page of a new project

const THEMES = { light: "Light", dark: "Dark", system: "Like the system" };

export function Appearance() {
  const [theme, setTheme] = useState(() => localStorage.getItem(KEY) ?? "light");
  return (
    <Card className="mt-6 max-w-3xl">
      <Card.Header>
        <SectionTitle>Appearance</SectionTitle>
      </Card.Header>
      <Card.Content className="space-y-3">
        <ToggleButtonGroup
          aria-label="Appearance"
          size="sm"
          selectionMode="single"
          disallowEmptySelection
          selectedKeys={[theme]}
          onSelectionChange={([next]) => {
            localStorage.setItem(KEY, String(next));
            window.dispatchEvent(new Event("gotail:theme"));
            setTheme(String(next));
          }}
        >
          {Object.entries(THEMES).map(([id, label]) => (
            <ToggleButton key={id} id={id}>
              {label}
            </ToggleButton>
          ))}
        </ToggleButtonGroup>
        <MutedText className="block">Changes at once, in this browser only.</MutedText>
      </Card.Content>
    </Card>
  );
}
