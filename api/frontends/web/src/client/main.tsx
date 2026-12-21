import "./styles/global.css";
import { QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { createApi } from "./api/client.ts";
import { createQueryClient } from "./query-client.ts";
import { createAppRouter } from "./router.tsx";

// With runtimeInjection off, the dev server serves StyleX CSS from a virtual module.
if (import.meta.env.DEV) {
  const link = document.createElement("link");

  link.rel = "stylesheet";
  link.href = "/virtual:stylex.css";
  document.head.append(link);
  void import("virtual:stylex:runtime");
}

const queryClient = createQueryClient();
const router = createAppRouter({ queryClient, api: createApi() });
const container = document.querySelector("#root");

if (container === null) {
  throw new Error("index.html must contain #root");
}

createRoot(container).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
