import { type QueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";

import { queryKeys } from "./queries.ts";

// Every event means the stored run changed. The page refetches the run instead of
// patching it, so the stream and the REST detail can never disagree.
export const RUN_EVENTS = [
  "run.snapshot",
  "step.started",
  "tool.called",
  "tool.result",
  "step.answered",
  "approval.requested",
  "run.status",
  "run.finished",
] as const;

export const runEventsUrl = (runId: string): string =>
  `/api/v1/agent-runs/${encodeURIComponent(runId)}/events`;

interface RunEventsOptions {
  readonly queryClient: QueryClient;
  readonly tenantId: string;
  readonly runId: string;
}

// Returns true while the stream is open. When it is false the page polls instead,
// for browsers or proxies that cannot hold an event stream.
export const useRunEvents = ({ queryClient, tenantId, runId }: RunEventsOptions) => {
  const [live, setLive] = useState(false);

  useEffect(() => {
    if (typeof EventSource === "undefined") {
      return undefined;
    }

    // The browser resends Last-Event-ID on its own when it reconnects.
    const source = new EventSource(runEventsUrl(runId));

    const refresh = () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.agentRun(tenantId, runId) });
    };

    const opened = () => {
      setLive(true);
    };

    const failed = () => {
      if (source.readyState === EventSource.CLOSED) {
        setLive(false);
      }
    };

    // Without close the browser would reconnect to a stream that has nothing more to say.
    const finished = () => {
      source.close();
      setLive(false);
    };

    source.addEventListener("open", opened);
    source.addEventListener("error", failed);

    for (const name of RUN_EVENTS) {
      source.addEventListener(name, refresh);
    }

    source.addEventListener("run.finished", finished);

    return () => {
      source.close();
      setLive(false);
    };
  }, [queryClient, runId, tenantId]);

  return live;
};
