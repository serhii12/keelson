import { type Browser, expect, type Page, test } from "@playwright/test";

const unique = (prefix: string): string => `${prefix} ${Date.now().toString(36)}`;

const signInAs = async (page: Page, user: "Alice" | "Bob") => {
  await page.goto("/projects");
  await expect(page).toHaveURL(/\/signin\?return_to=/u);
  await page.getByRole("link", { name: "Continue to sign in" }).click();
  await page.getByRole("button", { name: `Sign in as ${user}` }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
};

const newUserPage = async (browser: Browser, user: "Alice" | "Bob"): Promise<Page> => {
  const page = await (await browser.newContext()).newPage();

  await signInAs(page, user);

  return page;
};

const createProject = async (page: Page, name: string) => {
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Create project" }).click();
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
};

test("signs in, creates, edits, lists and deletes a project", async ({ page }) => {
  await signInAs(page, "Alice");
  await expect(page.getByText("Alice's workspace")).toBeVisible();

  const name = unique("Atlas");
  const renamed = `${name} v2`;

  await createProject(page, name);

  await page.getByLabel("Name").fill(renamed);
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByRole("heading", { level: 1, name: renamed })).toBeVisible();

  await page.getByRole("link", { name: "All projects" }).click();
  await expect(page.getByRole("link", { name: renamed })).toBeVisible();

  await page.getByRole("link", { name: renamed }).click();
  await page.getByRole("button", { name: "Delete project" }).click();
  await page.getByRole("button", { name: "Yes, delete" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Projects" })).toBeVisible();
  await expect(page.getByRole("link", { name: renamed })).toHaveCount(0);
});

test("shows the server's field error and keeps the input", async ({ page }) => {
  await signInAs(page, "Alice");

  await page.getByLabel("Description").fill("kept");
  await page.getByRole("button", { name: "Create project" }).click();

  await expect(page.getByText("must not be empty")).toBeVisible();
  await expect(page.getByLabel("Description")).toHaveValue("kept");
});

test("another tenant's project URL is not found", async ({ browser }) => {
  const alice = await newUserPage(browser, "Alice");

  await createProject(alice, unique("Secret"));

  const bob = await newUserPage(browser, "Bob");

  await bob.goto(new URL(alice.url()).pathname);
  await expect(bob.getByRole("heading", { level: 1, name: "Project not found" })).toBeVisible();
});

test("a stale edit gets a conflict instead of overwriting", async ({ browser }) => {
  const first = await newUserPage(browser, "Alice");
  const name = unique("Shared");

  await createProject(first, name);

  const second = await first.context().newPage();

  await second.goto(first.url());
  await second.getByLabel("Name").fill(`${name} by tab 2`);
  await second.getByRole("button", { name: "Save changes" }).click();
  await expect(second.getByRole("heading", { level: 1, name: `${name} by tab 2` })).toBeVisible();

  await first.getByLabel("Name").fill(`${name} by tab 1`);
  await first.getByRole("button", { name: "Save changes" }).click();
  await expect(first.getByText("Someone else changed this project")).toBeVisible();
});
