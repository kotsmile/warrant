import type { KeyboardEvent, ReactNode } from "react";
import { useRef, useState } from "react";

import { useAutosuggest } from "../lib/useAutosuggest";
import { XIcon } from "./icons";

/**
 * One picked object, drawn as a token.
 *
 * The TYPE is the label, so `text` is the short thing a person recognises — a
 * group's bare name — while `value` is whatever the app submits for it, a whole
 * prefixed path if that is what the system wants. Both are given; neither is
 * ever derived from the other, because a component that derived one would have
 * to know the grammar it is deliberately ignorant of.
 */
export interface ChainChip {
  /** The object's type: `Group`, `Role`, `User`, `System`, `Access`. */
  label: string;
  /** What the token shows — the name or the handle. */
  text: string;
  /** The human name, drawn in parentheses after the text. */
  name?: string;
  /** The app's own identifier for this pick. Opaque here. */
  value: string;
  /**
   * The app could not resolve this pick — a link whose group was renamed away.
   * Drawn as a broken token instead of a normal one, and still removable: a
   * value restored from a URL that no longer means anything must SAY so, not
   * disappear and not submit quietly.
   */
  unresolved?: boolean;
}

/** What the caret is filling right now: one object type and where it comes from. */
export interface ChainSlot<TItem> {
  /** The type this position takes, drawn as the ghost label at the caret. */
  label: string;
  /** Resolves a query to suggestions — see useAutosuggest for the contract. */
  fetchItems: (query: string, signal: AbortSignal) => Promise<TItem[]>;
  /** A stable identity per item, for React and for the highlight. */
  itemKey: (item: TItem) => string;
  /** How an item is drawn in the list; defaults to its key. */
  renderItem?: (item: TItem) => ReactNode;
  /**
   * The line shown in place of the list when this slot has nothing to offer.
   * An empty menu reads as a broken fetch, so say what is actually true —
   * "nothing inside /acme/admin".
   */
  emptyHint?: string;
  /** Fewer typed characters than this fetches nothing. Default 0 — a slot is
   * usually a small set worth showing whole the moment it opens. */
  minLength?: number;
  placeholder?: string;
}

export interface ChainInputProps<TItem> {
  /**
   * The picks made so far, left to right — and, on the first render, whatever
   * the app restored from a link. The field holds no picked state of its own,
   * so restoring one is passing it in; the app owns the URL and its encoding.
   */
  chips: ChainChip[];
  /** The slot being filled, or undefined when the value is complete. */
  slot?: ChainSlot<TItem>;
  /** What is typed into the open slot. Free text stays legal — the app validates. */
  query: string;
  onQueryChange: (query: string) => void;
  /** A suggestion was accepted: Enter, a click, or a `/` closing the slot. */
  onPick: (item: TItem) => void;
  /**
   * The chip at `index` was removed — Backspace on an empty query, or a
   * token's ×. What that leaves is the app's grammar, not this component's: a
   * role without its group is not an address and goes too, while an access
   * level survives its group being swapped out.
   */
  onRemoveFrom: (index: number) => void;
  /**
   * Pasted text, before it reaches the field. Return true when it was
   * materialised into chips — people paste `/acme/web/developer` out of an
   * audit row and a "not found" on our own identifier reads as a bug. Return
   * false to let it land in the query as an ordinary paste.
   */
  onPaste?: (text: string) => boolean;
  inputClassName?: string;
}

/**
 * ChainInput is a token field whose value is a SEQUENCE of picked objects, each
 * position offering only the type that is legal there — `[User: alice]`,
 * `[Group: web][Role: developer]`.
 *
 * It knows nothing about any grammar: it draws the chips it is given, opens ONE
 * suggestion list for the slot it is given, and reports picks and removals. The
 * app owns which slot comes next and what may fill it, so subject picking and
 * access picking are two state machines over one component rather than two
 * modes inside it.
 *
 * Keyboard: arrows move, Enter picks (swallowed only while the list is open, so
 * a form's own submit still works), Escape dismisses, Backspace on an empty
 * query steps back into the previous slot with its list open — the common edit
 * is "wrong role", and that must not cost the group. A `/` commits the
 * highlighted suggestion and advances, unless the query itself starts with `/`,
 * where the slash is a path separator being typed.
 *
 * Every change the component reports clears the query: a pick consumed it and a
 * removal made it meaningless.
 */
export function ChainInput<TItem>({
  chips,
  slot,
  query,
  onQueryChange,
  onPick,
  onRemoveFrom,
  onPaste,
  inputClassName = "text-row",
}: ChainInputProps<TItem>) {
  const [focused, setFocused] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  const [highlight, setHighlight] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  const minLength = slot?.minLength ?? 0;
  const { items, loading } = useAutosuggest<TItem>(
    query,
    slot ? slot.fetchItems : () => Promise.resolve([]),
    // The slot's label is what the fetcher MEANS here: moving to the next
    // link of the chain has to re-fetch even though the query is "" on both
    // sides of the pick.
    { minLength, enabled: Boolean(slot) && focused && !dismissed, key: slot?.label },
  );
  // Below minLength nothing was ever fetched, so an empty list is silence
  // rather than an answer — neither the menu nor the empty line belongs there.
  const armed = query.trim().length >= minLength;
  const open = Boolean(slot) && focused && !dismissed && armed;
  const listOpen = open && items.length > 0;
  const hintOpen = open && !loading && items.length === 0 && Boolean(slot?.emptyHint);
  const active = Math.min(highlight, items.length - 1);

  const pick = (item: TItem) => {
    onPick(item);
    onQueryChange("");
    setDismissed(false);
    setHighlight(0);
  };

  const removeFrom = (index: number) => {
    onRemoveFrom(index);
    onQueryChange("");
    setDismissed(false);
    setHighlight(0);
    inputRef.current?.focus();
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Backspace" && query === "" && chips.length > 0) {
      e.preventDefault();
      removeFrom(chips.length - 1);
      return;
    }
    // Escape closes the empty line as well as the menu — both are the field
    // talking back, and both are in the way of reading the form.
    if (e.key === "Escape" && open) {
      e.stopPropagation();
      setDismissed(true);
      return;
    }
    if (!listOpen) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setHighlight((active + 1) % items.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setHighlight((active + items.length - 1) % items.length);
    } else if (e.key === "Enter") {
      e.preventDefault();
      pick(items[active]);
    } else if (e.key === "/" && query.trim() !== "" && !query.startsWith("/")) {
      e.preventDefault();
      pick(items[active]);
    }
  };

  return (
    <div className="relative">
      <div
        // A click on the field's padding belongs to the caret, but a click on a
        // token's × is that button's — hence the target check.
        onMouseDown={(e) => {
          if (e.target !== e.currentTarget) return;
          e.preventDefault();
          inputRef.current?.focus();
        }}
        className="flex w-full flex-wrap items-center gap-1 rounded-lg border border-border bg-background px-2 py-1 focus-within:border-ring"
      >
        {chips.map((chip, i) => (
          <span
            key={`${chip.label}:${chip.value}`}
            title={chip.unresolved ? `${chip.label} ${chip.text} — not found` : undefined}
            className={`flex shrink-0 items-baseline gap-1 rounded-md px-1.5 py-0.5 text-row ${
              chip.unresolved
                ? "bg-destructive/15 text-destructive"
                : "bg-elevated text-foreground"
            }`}
          >
            <span
              className={`text-caption ${chip.unresolved ? "" : "text-muted-foreground"}`}
            >
              {chip.label}:
            </span>
            <span className="font-mono">{chip.text}</span>
            {chip.name && <span className="text-caption text-muted-foreground">({chip.name})</span>}
            {/* Colour alone is not a message: an unresolved token says the word. */}
            {chip.unresolved && <span className="text-caption">not found</span>}
            <button
              type="button"
              aria-label={`Remove ${chip.label} ${chip.text}`}
              onMouseDown={(e) => {
                e.preventDefault();
                removeFrom(i);
              }}
              className={`cursor-pointer hover:text-foreground ${
                chip.unresolved ? "text-destructive" : "text-muted-foreground"
              }`}
            >
              <XIcon size={10} />
            </button>
          </span>
        ))}
        {slot && <span className="text-caption text-muted-foreground">{slot.label}:</span>}
        <input
          ref={inputRef}
          value={query}
          onChange={(e) => {
            onQueryChange(e.target.value);
            setDismissed(false);
            setHighlight(0);
          }}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onKeyDown={onKeyDown}
          onPaste={(e) => {
            if (!onPaste) return;
            const text = e.clipboardData.getData("text");
            if (!text || !onPaste(text)) return;
            e.preventDefault();
            onQueryChange("");
            setDismissed(false);
            setHighlight(0);
          }}
          placeholder={slot?.placeholder}
          role="combobox"
          aria-expanded={listOpen}
          aria-autocomplete="list"
          className={`min-w-24 flex-1 bg-transparent text-foreground placeholder:text-muted-foreground focus:outline-none ${inputClassName}`}
        />
      </div>
      {listOpen && (
        <ul
          role="listbox"
          className="absolute left-0 right-0 top-full z-10 mt-1 max-h-56 overflow-y-auto rounded-lg border border-border bg-card py-1 shadow-lg"
        >
          {items.map((item, i) => (
            <li key={slot?.itemKey(item)} role="option" aria-selected={i === active}>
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
                {slot?.renderItem ? slot.renderItem(item) : slot?.itemKey(item)}
              </button>
            </li>
          ))}
        </ul>
      )}
      {hintOpen && (
        <div className="absolute left-0 right-0 top-full z-10 mt-1 rounded-lg border border-border bg-card px-2 py-1 text-row text-muted-foreground shadow-lg">
          {slot?.emptyHint}
        </div>
      )}
    </div>
  );
}
