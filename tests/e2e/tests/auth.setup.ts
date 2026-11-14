import { expect, test } from "@playwright/test";
import { fileURLToPath } from "url";
import path from "path";

import { DEFAULT_TEST_USER } from "../fixtures/users";
import { SERVICE_URLS } from "../fixtures/services";
import { ensureImmichAdmin } from "../helpers/immich-bootstrap";

test.describe.configure({ mode: "serial" });

const authFile = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../playwright/.auth/playwright-bot.json",
);

test("authenticate as playwright-bot", async ({ page }) => {
  // The OIDC round trip plus session polling needs more headroom than the
  // global 30s on shared CI runners.
  test.setTimeout(60_000);

  const user = DEFAULT_TEST_USER;

  // On a fresh stack (every CI run) Immich has no admin yet and refuses the
  // OAuth callback exchange until one exists - a login attempted before this
  // point silently parks on a session that can never be established, which is
  // exactly how the saved storage state ended up without Immich auth and the
  // behavior specs inherited the in-test SSO race. See immich-bootstrap.ts.
  await ensureImmichAdmin(page.request);

  await page.goto(SERVICE_URLS.immich);

  await page.waitForURL(/auth\.dev\.home/, { timeout: 15000 });

  await page.getByRole("textbox", { name: "Username" }).fill(user.username);

  await page.getByRole("textbox", { name: "Password" }).fill(user.password);

  await page.getByRole("button", { name: /sign in/i }).click();

  await page.waitForURL(/photos\.dev\.home/, { timeout: 15000 });

  // waitForURL above is satisfied by the OIDC callback itself, while the SPA
  // is still exchanging the code at /auth/login?code=.... Saving the state at
  // that instant stores a session WITHOUT Immich auth, forcing every browser
  // spec to redo the full SSO round trip (which races with oauth.autoLaunch).
  // Poll until the Immich session exists before persisting it - same idea as
  // the page.request loop in immich-api.setup.ts.
  await expect
    .poll(
      async () => {
        const res = await page.request.get(`${SERVICE_URLS.immich}/api/users/me`);
        const status = res.status();
        await res.body().catch(() => undefined);
        return status;
      },
      { message: "Immich OAuth login did not establish a session", timeout: 30_000 },
    )
    .toBe(200);

  await page.waitForLoadState("networkidle");

  await page.context().storageState({
    path: authFile,
  });
});
