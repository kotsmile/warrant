import { useEffect, useRef, useState } from "react";

import { useDebouncedValue } from "./useDebouncedValue";

export interface AutosuggestOptions {
  /** Fewer typed characters than this fetches nothing. Default 1. */
  minLength?: number;
  /** How long the keyboard has to go quiet before a request fires. Default 200. */
  debounceMs?: number;
  /** False pauses the whole thing — no request, no items. Default true. */
  enabled?: boolean;
  /**
   * What the fetcher MEANS, when that can change under a query that does not.
   *
   * The fetcher is held in a ref so an inline closure does not re-fire the
   * effect on every render — right for a field whose fetcher always answers the
   * same question, wrong for a CHAINED one, where accepting a suggestion clears
   * the query to "" and swaps in the next slot's fetcher. Both queries are "",
   * so nothing re-ran and the list went on offering the previous slot's items:
   * pick a system, and the list still showed systems while the caret had moved
   * on to what that system reaches.
   */
  key?: string;
}

export interface AutosuggestState<TItem> {
  items: TItem[];
  loading: boolean;
}

/**
 * useAutosuggest turns a typed query into a list of suggestions: debounced, so
 * a request fires per pause rather than per keystroke, and aborted on every
 * newer query, so a slow answer can never overwrite a fresh one.
 *
 * It deliberately knows nothing about HTTP or about what an item is — the
 * fetcher owns both, which is what makes one hook serve wiki's directory
 * today and any other picker tomorrow. A failed fetch answers no items rather
 * than an error state: a picker degrades to a plain field, and the service
 * behind it is where a real failure gets logged.
 */
export function useAutosuggest<TItem>(
  query: string,
  fetchItems: (query: string, signal: AbortSignal) => Promise<TItem[]>,
  { minLength = 1, debounceMs = 200, enabled = true, key = "" }: AutosuggestOptions = {},
): AutosuggestState<TItem> {
  const debounced = useDebouncedValue(query.trim(), debounceMs);
  const [state, setState] = useState<AutosuggestState<TItem>>({ items: [], loading: false });
  // The latest fetcher, held in a ref so an inline closure — the natural way to
  // pass one — does not re-fire the effect on every render.
  const fetchRef = useRef(fetchItems);
  fetchRef.current = fetchItems;

  useEffect(() => {
    if (!enabled || debounced.length < minLength) {
      setState({ items: [], loading: false });
      return;
    }
    const ctrl = new AbortController();
    setState((s) => ({ ...s, loading: true }));
    fetchRef
      .current(debounced, ctrl.signal)
      .then((items) => {
        if (!ctrl.signal.aborted) setState({ items, loading: false });
      })
      .catch(() => {
        if (!ctrl.signal.aborted) setState({ items: [], loading: false });
      });
    return () => ctrl.abort();
  }, [debounced, minLength, enabled, key]);

  return state;
}
