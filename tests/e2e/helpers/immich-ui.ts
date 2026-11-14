import { expect, type Locator, type Page } from "@playwright/test";
import { SERVICE_URLS } from "../fixtures/services";
import { DEFAULT_TEST_USER } from "../fixtures/users";

async function hasImmichSession(page: Page): Promise<boolean> {
  const res = await page.request.get(`${SERVICE_URLS.immich}/api/users/me`);
  const ok = res.status() === 200;
  await res.body().catch(() => undefined);
  return ok;
}

function autheliaUsernameBox(page: Page): Locator {
  return page.getByRole("textbox", { name: "Username" });
}

async function driveAutheliaForm(page: Page): Promise<void> {
  await autheliaUsernameBox(page).fill(DEFAULT_TEST_USER.username);
  await page.getByRole("textbox", { name: "Password" }).fill(DEFAULT_TEST_USER.password);
  await page.getByRole("button", { name: /sign in/i }).click();
  // Either the Caddy portal redirect (rd=...) or the OIDC round trip lands
  // back on the Immich origin; the SPA may still be finishing the exchange.
  await page.waitForURL(/photos\.dev\.home/, { timeout: 15000 });
}

/**
 * Opens the Immich app shell as DEFAULT_TEST_USER regardless of which point of
 * the SSO chain the browser context starts at:
 *
 *  1. Live Immich AND Authelia sessions in the storageState -> straight into
 *     the app shell, no redirect happens.
 *  2. Immich session dead, Authelia session alive -> oauth.autoLaunch bounces
 *     through auth.dev.home, which auto-approves WITHOUT rendering a form,
 *     and the SPA finishes the OIDC exchange at /auth/login?code=...
 *  3. Authelia session dead (e.g. rotated away by the setup projects) while
 *     the Immich cookie still answers /api/* - Caddy exempts API paths from
 *     forward auth, so the session probe says "logged in" even though the
 *     browser navigation itself got intercepted and sits on the Authelia
 *     login form. The page location must be checked, not only the API.
 *  4. Both dead -> form, then possibly the OIDC round trip.
 *
 * Filling the form unconditionally (the old inline pattern) raced the silent
 * auto-approval in case 2, and waitForURL(/photos\.dev\.home/) is satisfied by
 * the /auth/login?code=... callback URL itself - long before the SPA has
 * exchanged the code. So: drive the form only when it actually appears (or the
 * page is provably stuck on Authelia), then poll the session endpoint through
 * page.request - it shares the browser context's cookie jar but is immune to
 * the SPA's ongoing navigations (same proven pattern as immich-api.setup.ts) -
 * and only then wait for the logged-in app shell.
 */
export async function openImmichTimeline(page: Page): Promise<void> {
  await page.goto(SERVICE_URLS.immich);

  if (page.url().includes("auth.dev.home")) {
    await driveAutheliaForm(page);
  } else if (!(await hasImmichSession(page))) {
    // The SPA is about to autoLaunch its own SSO round trip: the form only
    // renders when Authelia rejects its saved session (case 4); in case 2 it
    // silently bounces back.
    if (
      await autheliaUsernameBox(page)
        .waitFor({ state: "visible", timeout: 8000 })
        .then(() => true)
        .catch(() => false)
    ) {
      await driveAutheliaForm(page);
    }

    // Resolves once the OIDC code exchange completed and the Immich session
    // cookie exists - whether that needed the form above or not.
    await expect
      .poll(() => hasImmichSession(page), {
        message: "Immich OAuth login did not establish a session",
        timeout: 30_000,
      })
      .toBe(true);
  }

  // The search combobox is part of the logged-in app shell and absent from
  // /auth/login and /auth/onboarding, so it proves the SPA really landed
  // inside the app (same locator as immich.search.spec.ts).
  await expect(page.getByRole("combobox", { name: /search your photos/i })).toBeVisible({
    timeout: 20_000,
  });

  // Let the timeline's initial asset queries settle before callers assert.
  await page.waitForLoadState("networkidle");
}
