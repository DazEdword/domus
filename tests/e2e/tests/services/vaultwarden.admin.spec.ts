import { test, expect } from "@playwright/test";
import { FC_ADMIN } from "../../fixtures/users";
import { AutheliaPage } from "../../pages/authelia.page";
import { VaultwardenPage } from "../../pages/vaultwarden.page";

/**
 * The vault runs with DISABLE_ADMIN_TOKEN=true, so the /admin mount hands the
 * full server-admin surface (config writes, user deletion, DB backup) to
 * whoever reaches it. Authelia's deny-by-default plus one admin-only rule is
 * the entire gate — these three cases are why that rule exists and must stay
 * provable: nobody gets in who isn't in group:admin.
 */
test.describe("Vaultwarden admin gate", () => {
  test("unauthenticated visitors are redirected to Authelia, never the panel", async ({
    browser,
  }) => {
    // browser.newContext() inherits the project's use.storageState (the bot's
    // Authelia session, cookie-scoped to all of .dev.home), so an unpassed
    // empty state here silently authenticates the "anon" visit — and the gate
    // answers 403 instead of the portal redirect. Reset it explicitly.
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [] },
    });
    const page = await context.newPage();

    await new VaultwardenPage(page).gotoAdmin();

    await expect(page).toHaveURL(/auth\.dev\.home/);
    await expect(page.locator("body")).not.toContainText("Vaultwarden Admin Panel");
    await context.close();
  });

  test("family users are denied at the gate", async ({ page }) => {
    // The services project's storage state is playwright-bot: an authenticated
    // Authelia session, but not in group:admin. Deny-by-default must answer.
    const response = await new VaultwardenPage(page).gotoAdmin();

    expect(response?.status()).toBe(403);
    await expect(page.locator("body")).not.toContainText("Vaultwarden Admin Panel");
  });

  test("admins reach the tokenless panel and its IP header matches", async ({ browser }) => {
    // Same inheritance as above: without the empty state the context starts
    // already signed in as playwright-bot and the login form never renders.
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [] },
    });
    const page = await context.newPage();
    const vault = new VaultwardenPage(page);

    // Hit the gate first so the portal carries an ?rd= back to /admin and the
    // post-login redirect proves the whole SSO round trip. Dev's
    // authelia.app_policy is one_factor, and the /admin gate follows the same
    // per-env convention as every other app, so a password session suffices
    // here; prod renders the rule as two_factor.
    await vault.gotoAdmin();
    await new AutheliaPage(page).login(FC_ADMIN.username, FC_ADMIN.password);
    await vault.expectPanel();
    await vault.expectIpHeaderValid();

    await context.close();
  });
});
