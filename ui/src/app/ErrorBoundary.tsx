import { Component, type ErrorInfo, type ReactNode } from "react";

/*
 * The last line between one bad record and a blank page.
 *
 * A console whose whole job is to say who may do what must not go white because
 * one request in a list carries a shape this bundle predates — the two images
 * (backend and SPA) deploy as separate pipelines, so for the length of a
 * rollout the answers and the code reading them can disagree. The app renders
 * what it can, and what it cannot becomes a message with a way out.
 *
 * A class, because React has no hook for this — componentDidCatch is the only
 * way to catch a render-time throw.
 */
interface Props {
  children: ReactNode;
}

interface State {
  error?: Error;
}

export class ErrorBoundary extends Component<Props, State> {
  state: State = {};

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("warrant: render failed", error, info.componentStack);
  }

  render() {
    const { error } = this.state;
    if (!error) return this.props.children;

    return (
      <div className="flex h-full items-center justify-center p-6">
        <div className="max-w-lg rounded-card border border-destructive/40 bg-destructive/5 p-4">
          <h1 className="text-sm font-semibold text-foreground">This screen could not be drawn.</h1>
          <p className="mt-2 text-xs text-muted-foreground">
            Nothing has changed — warrant only ever changes access when somebody approves a request.
            Reload, or go back to a screen that worked; the details are in the browser console.
          </p>
          <p className="mt-3 font-mono text-meta break-words text-destructive">{error.message}</p>
          <div className="mt-4 flex gap-2">
            <button
              onClick={() => window.location.reload()}
              className="cursor-pointer rounded-lg bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:opacity-90"
            >
              Reload
            </button>
            <a
              href="/"
              className="cursor-pointer rounded-lg border border-border px-3 py-1.5 text-xs text-foreground hover:bg-muted"
            >
              Start over
            </a>
          </div>
        </div>
      </div>
    );
  }
}
