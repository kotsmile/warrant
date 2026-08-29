import "@/app/styles/index.css";

import { applyInitialTheme, SignIn } from "@/components";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { App } from "@/App";
import { ErrorBoundary } from "@/app/ErrorBoundary";

applyInitialTheme();

// /login is decided here rather than inside App's router, and deliberately so:
// it is the one screen that must render with no session, no query and no data
// fetched — App's first act is to ask /api/meta, which is exactly the request
// that bounced the browser here.
const signingIn = window.location.pathname === "/login";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: false,
      retry: 1,
    },
  },
});

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ErrorBoundary>{signingIn ? <SignIn title="Warrant" /> : <App />}</ErrorBoundary>
    </QueryClientProvider>
  </StrictMode>,
);
