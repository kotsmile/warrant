// Light/dark theme via a `.dark` class on <html>. Preference persists in
// localStorage, defaulting to the OS setting.
const KEY = "devtools-theme";
export function isDark(): boolean {
  return document.documentElement.classList.contains("dark");
}
export function applyInitialTheme(): void {
  const stored = localStorage.getItem(KEY);
  const dark = stored ? stored === "dark" : window.matchMedia("(prefers-color-scheme: dark)").matches;
  document.documentElement.classList.toggle("dark", dark);
}
export function setDark(dark: boolean): void {
  document.documentElement.classList.toggle("dark", dark);
  localStorage.setItem(KEY, dark ? "dark" : "light");
}
