import { QueryClient } from "@tanstack/react-query";

import { isApiError } from "./api/client.ts";

const shouldRetry = (failureCount: number, error: Error): boolean =>
  failureCount < 2 && !(isApiError(error) && error.status < 500);

export const createQueryClient = (): QueryClient =>
  new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetry },
      mutations: { retry: false },
    },
  });
