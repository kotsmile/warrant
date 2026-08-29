import { useState } from "react";

import { isDark, setDark } from "../lib/theme";
import { MoonIcon, SunIcon } from "./icons";

// ThemeToggle flips light/dark; the glyph reflects the mode it switches TO.
export function ThemeToggle() {
  const [dark, setLocal] = useState(isDark);
  const label = dark ? "Switch to light theme" : "Switch to dark theme";
  const flip = () => {
    const next = !dark;
    setDark(next);
    setLocal(next);
  };
  return (
    <button
      onClick={flip}
      aria-label={label}
      title={label}
      // Geometry copied from NavItem on purpose: the toggle sits in the same
      // column as the panel's rows and has to line up with them, glyph under
      // status ring.
      className="flex w-full cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1 text-left text-row text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
    >
      <span className="flex w-4 shrink-0 justify-center">
        {dark ? <SunIcon /> : <MoonIcon />}
      </span>
    </button>
  );
}
