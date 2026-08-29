import type { ReactNode } from "react";

/**
 * The page frame: a fixed header over a scrolling body. Every screen in warrant
 * is a list or a form under a sentence saying what it answers, and the sentence
 * is the part that keeps a role console from reading as a database browser.
 */
export function Page({
  title,
  subtitle,
  actions,
  children,
}: {
  title: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className="flex items-start gap-3 border-b border-border px-4 py-3">
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-base text-foreground">{title}</h1>
          {subtitle && <p className="text-meta text-muted-foreground">{subtitle}</p>}
        </div>
        {actions}
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto p-4">{children}</div>
    </div>
  );
}

export function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="mb-6">
      <h2 className="mb-2 text-caption font-semibold tracking-wider text-muted-foreground uppercase">
        {title}
      </h2>
      {children}
    </section>
  );
}

export function Card({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <div className={`rounded-card border border-border bg-card px-3 py-2 ${className}`}>
      {children}
    </div>
  );
}

export function Note({ children }: { children: ReactNode }) {
  return <p className="text-sm text-muted-foreground">{children}</p>;
}

/**
 * A table, as a CSS grid rather than a `<table>`.
 *
 * The cells hold wrapping token rows, and a real table sizes its columns to
 * their content — one long access name would push the second column off the
 * screen. A grid lets the columns be declared (`minmax(0,1fr)`) and the content
 * wrap inside them, which is the behaviour this data wants.
 *
 * `columns` is the grid template, so each screen owns its own shape; there is
 * no column model here to keep in step with two callers.
 */
export function Table({ columns, children }: { columns: string; children: ReactNode }) {
  return (
    <div className="overflow-hidden rounded-card border border-border">
      <div className="grid" style={{ gridTemplateColumns: columns }}>
        {children}
      </div>
    </div>
  );
}

export function Th({ children }: { children?: ReactNode }) {
  return (
    <div className="border-b border-border bg-elevated px-3 py-1 text-caption tracking-wide text-muted-foreground uppercase">
      {children}
    </div>
  );
}

export function Td({ children, className = "" }: { children?: ReactNode; className?: string }) {
  return <div className={`border-t border-border px-3 py-1.5 ${className}`}>{children}</div>;
}
