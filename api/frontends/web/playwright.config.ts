import { defineConfig, devices, type PlaywrightTestConfig } from "@playwright/test";

type WebServers = Extract<PlaywrightTestConfig["webServer"], readonly object[]>;

const LOCAL_URL = "http://127.0.0.1:4173";
const IDP_URL = "http://127.0.0.1:9999";
const external = process.env["PLAYWRIGHT_BASE_URL"];
const REPO_ROOT = "../../..";

const localServers: WebServers = [
  {
    command: "go run ./api/tooling/fakeidp",
    cwd: REPO_ROOT,
    url: `${IDP_URL}/.well-known/openid-configuration`,
    env: {
      FAKEIDP_ADDR: "127.0.0.1:9999",
      FAKEIDP_ISSUER: IDP_URL,
      FAKEIDP_REDIRECTS: `${LOCAL_URL}/auth/callback`,
    },
    timeout: 120_000,
  },
  {
    // go:embed reads dist at compile time, so the web build runs first.
    command:
      "cd api/frontends/web && ./node_modules/.bin/vp build && cd ../../.. && go run ./api/services/app",
    cwd: REPO_ROOT,
    url: `${LOCAL_URL}/up`,
    env: {
      APP_ENV: "e2e",
      PORT: "4173",
      HTTP_HOST: "127.0.0.1",
      PUBLIC_ORIGIN: LOCAL_URL,
      OIDC_ISSUER: IDP_URL,
      DATABASE_URL: process.env["E2E_DATABASE_URL"] ?? "",
    },
    timeout: 180_000,
  },
];

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: true,
  forbidOnly: process.env["CI"] !== undefined,
  // A retry hides a flaky test. Find the cause instead.
  retries: 0,
  workers: process.env["CI"] === undefined ? "50%" : 1,
  reporter: process.env["CI"] === undefined ? "list" : [["list"], ["html", { open: "never" }]],
  use: {
    baseURL: external ?? LOCAL_URL,
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: external === undefined ? localServers : [],
});
