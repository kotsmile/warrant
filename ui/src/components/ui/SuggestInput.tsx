import type { ReactNode } from "react";
import { useState } from "react";

import { useAutosuggest } from "../lib/useAutosuggest";

export interface SuggestInputProps<TItem> {
  value: string;
  onChange: (value: string) => void;
  /** Resolves a query to suggestions — see useAutosuggest for the contract. */
  fetchItems: (query: string, signal: AbortSignal) => Promise<TItem[]>;
  /** A stable identity per item, for React and for the highlight. */
  itemKey: (item: TItem) => string;
  /** What picking an item puts into the field. */
  itemValue: (item: TItem) => string;
  /** How an item is drawn in the list; defaults to itemValue's string. */
  renderItem?: (item: TItem) => ReactNode;
  placeholder?: string;
  minLength?: number;
  /**
   * Classes appended to the input's base ones. The default carries the type
   * size, so a host whose sibling fields use another scale passes its own
   * (e.g. "text-sm") instead of fighting the base class.
   */
  inputClassName?: string;
}

/**
 * SuggestInput is a free-text field with suggestions, not a select: everything
 * the dropdown offers can also just be typed, and a value the directory does
 * not know stays legal. That contract is what fits a subject field — the
 * suggestions make the typo unlikely, the free text keeps the field honest
 * about what the server accepts.
 *
 * Keyboard: arrows move, Enter picks (and is swallowed only while the list is
 * open, so a form's own submit still works), Escape dismisses. Picking and
 * dismissing both hold the list shut until the value is edited again.
 */
export function SuggestInput<TItem>({
  value,
  onChange,
  fetchItems,
  itemKey,
  itemValue,
  renderItem = (item) => itemValue(item),
  placeholder,
  minLength,
  inputClassName = "text-row",
}: SuggestInputProps<TItem>) {
  const [focused, setFocused] = useState(false);
  // A pick and an Escape both dismiss; editing the value re-arms. While
  // dismissed the hook is disabled outright, so accepting a suggestion does
  // not fire one last search for the value it just wrote.
  const [dismissed, setDismissed] = useState(false);
  const [highlight, setHighlight] = useState(0);
  const { items } = useAutosuggest(value, fetchItems, {
    minLength,
    enabled: focused && !dismissed,
  });
  const open = focused && !dismissed && items.length > 0;
  const active = Math.min(highlight, items.length - 1);

  const pick = (item: TItem) => {
    onChange(itemValue(item));
    setDismissed(true);
  };

  return (
    <div className="relative">
      <input
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
          setDismissed(false);
          setHighlight(0);
        }}
        onFocus={() => setFocused(true)}
        onBlur={() => setFocused(false)}
        onKeyDown={(e) => {
          if (!open) return;
          if (e.key === "ArrowDown") {
            e.preventDefault();
            setHighlight((active + 1) % items.length);
          } else if (e.key === "ArrowUp") {
            e.preventDefault();
            setHighlight((active + items.length - 1) % items.length);
          } else if (e.key === "Enter") {
            e.preventDefault();
            pick(items[active]);
          } else if (e.key === "Escape") {
            e.stopPropagation();
            setDismissed(true);
          }
        }}
        placeholder={placeholder}
        role="combobox"
        aria-expanded={open}
        aria-autocomplete="list"
        className={`w-full rounded-lg border border-border bg-background px-2 py-1 text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none ${inputClassName}`}
      />
      {open && (
        <ul
          role="listbox"
          className="absolute left-0 right-0 top-full z-10 mt-1 max-h-56 overflow-y-auto rounded-lg border border-border bg-card py-1 shadow-lg"
        >
          {items.map((item, i) => (
            <li key={itemKey(item)} role="option" aria-selected={i === active}>
              <button
                type="button"
                // Mouse picks on mousedown, which runs BEFORE the input's blur
                // — on click the list would already be gone.
                onMouseDown={(e) => {
                  e.preventDefault();
                  pick(item);
                }}
                onMouseEnter={() => setHighlight(i)}
                className={`block w-full cursor-pointer px-2 py-1 text-left text-row ${
                  i === active ? "bg-muted text-foreground" : "text-foreground"
                }`}
              >
                {renderItem(item)}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
