import { SearchIcon, XIcon } from "./icons";

// SearchBar renders just the filter field — the surrounding header is composed
// by the host app. `placeholder` lets each devtool describe what it searches.
export function SearchBar({
  value,
  onChange,
  placeholder = "Search…",
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
}) {
  return (
    <div className="relative w-full">
      <span className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted-foreground">
        <SearchIcon size={13} />
      </span>
      <input
        type="search"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        // `type="search"` stays — it is what makes Escape clear the field and
        // what tells assistive tech this is a filter. What it also does is draw
        // WebKit's OWN clear button, so a field with text in it showed two
        // crosses side by side, only one of which is the one below. The
        // decoration goes; the semantics stay.
        className="w-full rounded-lg border border-border bg-card py-1.5 pl-7.5 pr-7.5 text-row text-foreground placeholder:text-muted-foreground focus:border-ring focus:outline-none [&::-webkit-search-cancel-button]:appearance-none [&::-webkit-search-decoration]:appearance-none"
      />
      {value ? (
        <button
          onClick={() => onChange("")}
          aria-label="Clear search"
          className="absolute right-1.5 top-1/2 -translate-y-1/2 cursor-pointer rounded px-1 text-muted-foreground hover:text-foreground"
        >
          <XIcon size={11} />
        </button>
      ) : null}
    </div>
  );
}
