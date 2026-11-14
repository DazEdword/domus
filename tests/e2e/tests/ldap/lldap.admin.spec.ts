import { test, expect } from "@playwright/test";
import { LLDAPPage } from "../../pages/lldap.page";
import { FC_ADMIN } from "../../fixtures/users";

test.describe("LLDAP Admin Panel", () => {
  test("admin user can log in", async ({ page }) => {
    const lldap = new LLDAPPage(page);

    await lldap.login(FC_ADMIN.username, FC_ADMIN.password);

    await expect(page).toHaveURL(/\/user\//);
    await expect(page.getByRole("heading", { name: FC_ADMIN.username })).toBeVisible();
  });

  test("invalid credentials should fail", async ({ page }) => {
    const lldap = new LLDAPPage(page);
    await lldap.goto();

    await page.locator('input[placeholder="Username"]').fill("nonexistent");
    await page.locator('input[type="password"]').first().fill("wrongpassword");
    await page.getByRole("button", { name: "Login" }).click();

    await expect(page.locator("body")).toContainText(/invalid/i, { timeout: 5000 });
  });

  test("users list page loads", async ({ page }) => {
    const lldap = new LLDAPPage(page);
    await lldap.login(FC_ADMIN.username, FC_ADMIN.password);

    await page.evaluate(() => (window.location.hash = "#/list/users"));
    await page.waitForTimeout(2000);

    await expect(page.locator("table")).toBeVisible();
  });

  test("groups list page loads", async ({ page }) => {
    const lldap = new LLDAPPage(page);
    await lldap.login(FC_ADMIN.username, FC_ADMIN.password);

    await page.evaluate(() => (window.location.hash = "#/list/groups"));
    await page.waitForTimeout(2000);

    await expect(page.locator("table")).toBeVisible();
  });
});
