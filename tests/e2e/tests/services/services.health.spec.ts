import { test, expect } from "../../fixtures/auth";
import { ImmichPage } from "../../pages/immich.page";
import { SeafilePage } from "../../pages/seafile.page";
import { FireflyPage } from "../../pages/firefly.page";
import { AffinePage } from "../../pages/affine.page";
import { SERVICE_URLS } from "../../fixtures/services";

test.describe("Service Health Checks", () => {
  test("Radicale should be reachable", async ({ page }) => {
    const response = await page.goto(SERVICE_URLS.radicale);
    expect(response).not.toBeNull();
    expect([200, 401]).toContain(response!.status());
  });

  test("Immich should be reachable", async ({ page }) => {
    const immich = new ImmichPage(page);
    await immich.goto();
    await expect(page.locator("body")).toBeVisible();
  });

  test("Seafile should be reachable", async ({ page }) => {
    const seafile = new SeafilePage(page);
    await seafile.goto();
    await expect(page.locator("body")).toBeVisible();
  });

  test("Firefly III should be reachable", async ({ page }) => {
    const firefly = new FireflyPage(page);
    await firefly.goto();
    await expect(page.locator("body")).toBeVisible();
  });

  test("AFFiNE should be reachable", async ({ page }) => {
    const affine = new AffinePage(page);
    await affine.goto();
    await expect(page.locator("body")).toBeVisible();
  });

  test("Vaultwarden should be reachable", async ({ page }) => {
    const response = await page.goto(SERVICE_URLS.vaultwarden);
    expect(response).not.toBeNull();
    expect(response!.status()).toBe(200);
  });
});
