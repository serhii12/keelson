import { createRouter } from "@tanstack/react-router";

import type { RouterContext } from "./routes/__root.tsx";
import { routeTree } from "./routeTree.gen.ts";

// TanStack Query owns the cache, so the router keeps no copy (preload stale time 0).
export const createAppRouter = (context: RouterContext) =>
  createRouter({
    routeTree,
    context,
    defaultPreload: "intent",
    defaultPreloadDelay: 50,
    defaultPreloadStaleTime: 0,
    scrollRestoration: true,
  });

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
