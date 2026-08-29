import { useEffect, useState } from "react";

// useDebouncedValue returns value delayed by ms — used to avoid firing a search
// request on every keystroke.
export function useDebouncedValue<TValue>(value: TValue, ms: number): TValue {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setDebounced(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return debounced;
}
