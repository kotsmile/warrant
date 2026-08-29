import type { InputHTMLAttributes, ReactNode } from "react";
import { ChevronDownIcon } from "@/components";

/**
 * The form controls this app draws over and over — a labelled field, a select,
 * a text input, a button.
 *
 * App-local on purpose: `@devtools/components` owns the CHROME (the shell, the
 * panel, the rows, the autosuggest), and no other devtool has a form-heavy page
 * yet. The day a second one does, this is the file to lift into the library —
 * until then a shared form kit would be a design decided by exactly one caller.
 */
/**
 * A labelled field.
 *
 * A `<div>` and not a `<label>`, which it was until 2026-08-14. A label
 * forwards a click on any descendant to the control it labels, and the controls
 * here are comboboxes that open a popup INSIDE the field — so clicking a
 * suggestion re-focused the input instead of picking, and the roles page's
 * "Held by" was the last picker still wrapped in one. Nothing here is a plain
 * `<input>` any more, so there is no implicit association left to want.
 */
export function Field({
  label,
  hint,
  className = "",
  children,
}: {
  label: string;
  hint?: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div className={`flex flex-col gap-1 ${className}`}>
      <span className="text-caption tracking-wide text-muted-foreground uppercase">{label}</span>
      {children}
      {hint && <span className="text-meta text-muted-foreground">{hint}</span>}
    </div>
  );
}

const CONTROL =
  "rounded-lg border border-border bg-background px-2 py-1 text-sm text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none";

export function TextInput({ className = "", ...props }: InputHTMLAttributes<HTMLInputElement>) {
  return <input {...props} className={`${CONTROL} ${className}`} />;
}

export interface Option<TValue extends string> {
  value: TValue;
  label: string;
}

/**
 * A select over a closed vocabulary. `placeholder` is what an OPTIONAL choice
 * shows while unmade — the search screen's selector and access, where "not chosen"
 * is a real state that widens the pattern rather than a missing answer.
 */
export function Select<TValue extends string>({
  value,
  onChange,
  options,
  placeholder,
  className = "",
}: {
  value: TValue | "";
  onChange: (value: TValue | "") => void;
  options: Option<TValue>[];
  placeholder?: string;
  className?: string;
}) {
  // The chevron is drawn by US, not by the browser. A native one sits hard
  // against the border whatever padding the control carries — padding moves the
  // TEXT and leaves the arrow where the platform puts it — so the only way to
  // give it room is to turn the native one off and place our own.
  return (
    <div className={`relative ${className}`}>
      <select
        value={value}
        onChange={(e) => onChange(e.target.value as TValue | "")}
        className={`${CONTROL} w-full appearance-none pr-7`}
      >
        {placeholder !== undefined && <option value="">{placeholder}</option>}
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
      <span
        aria-hidden
        className="pointer-events-none absolute inset-y-0 right-2.5 flex items-center text-muted-foreground"
      >
        <ChevronDownIcon size={11} />
      </span>
    </div>
  );
}

const TONE = {
  primary:
    "bg-primary text-primary-foreground font-medium hover:opacity-90 disabled:opacity-50",
  quiet: "text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-50",
  danger:
    "border border-destructive/40 text-destructive hover:bg-destructive/10 disabled:opacity-50",
} as const;

export type ButtonTone = keyof typeof TONE;

/**
 * The same tones without the chrome, for a button whose whole face is a glyph.
 *
 * A bordered box around a single `×` reads as a control to be weighed; the glyph
 * on its own reads as the affordance it is. What it must NOT lose is the colour
 * — red is half of what says this one removes something — or the label, which
 * is why Button takes one separately.
 */
const ICON_TONE = {
  primary: "text-primary hover:opacity-80 disabled:opacity-30",
  quiet: "text-muted-foreground hover:text-foreground disabled:opacity-30",
  danger: "text-destructive hover:opacity-70 disabled:opacity-30",
} as const;

export function Button({
  tone = "primary",
  icon = false,
  disabled,
  title,
  label,
  onClick,
  children,
}: {
  tone?: ButtonTone;
  /** Drop the box and keep the glyph — see ICON_TONE. */
  icon?: boolean;
  disabled?: boolean;
  title?: string;
  /**
   * What the button MEANS, for a screen reader and for a tooltip, when the face
   * of it is a glyph. `×` reads as nothing at all out loud, and the destructive
   * actions here are exactly the ones nobody should press by accident.
   */
  label?: string;
  onClick?: () => void;
  children: ReactNode;
}) {
  return (
    <button
      onClick={onClick}
      disabled={disabled}
      title={title ?? label}
      aria-label={label}
      className={
        icon
          ? `cursor-pointer rounded px-1 text-sm leading-none transition-opacity disabled:cursor-not-allowed ${ICON_TONE[tone]}`
          : `cursor-pointer rounded-lg px-3 py-1.5 text-xs transition-opacity disabled:cursor-not-allowed ${TONE[tone]}`
      }
    >
      {children}
    </button>
  );
}
