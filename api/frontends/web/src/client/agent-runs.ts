import type { AgentRun } from "./api/client.ts";

export const STATUS_LABELS: Readonly<Record<AgentRun["status"], string>> = {
  queued: "Queued",
  running: "Running",
  waiting_approval: "Needs approval",
  done: "Done",
  failed: "Failed",
  canceled: "Canceled",
};
