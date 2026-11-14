import { test, expect } from "../../fixtures/auth";
import { ImmichPage } from "../../pages/immich.page";
import { SeafilePage } from "../../pages/seafile.page";
import { FireflyPage } from "../../pages/firefly.page";
import { AffinePage } from "../../pages/affine.page";
import { RadicalePage } from "../../pages/radicale.page";

test.describe("Service Navigation", () => {
  test.describe("Immich", () => {
    test("loads the home page", async ({ page }) => {
      const immich = new ImmichPage(page);
      await immich.goto();
      await expect(page).toHaveURL(/photos\.dev\.home/);
    });

    test("page body is visible", async ({ page }) => {
      const immich = new ImmichPage(page);
      await immich.goto();
      await expect(page.locator("body")).toBeVisible();
    });
  });

  test.describe("Seafile", () => {
    test("loads the home page", async ({ page }) => {
      const seafile = new SeafilePage(page);
      await seafile.goto();
      await expect(page).toHaveURL(/drive\.dev\.home/);
    });

    test("page body is visible", async ({ page }) => {
      const seafile = new SeafilePage(page);
      await seafile.goto();
      await expect(page.locator("body")).toBeVisible();
    });
  });

  test.describe("Firefly III", () => {
    test("loads the home page", async ({ page }) => {
      const firefly = new FireflyPage(page);
      await firefly.goto();
      await expect(page).toHaveURL(/accounting\.dev\.home/);
    });

    test("page body is visible", async ({ page }) => {
      const firefly = new FireflyPage(page);
      await firefly.goto();
      await expect(page.locator("body")).toBeVisible();
    });
  });

  test.describe("AFFiNE", () => {
    test("loads the home page", async ({ page }) => {
      const affine = new AffinePage(page);
      await affine.goto();
      await expect(page).toHaveURL(/wiki\.dev\.home/);
    });

    test("page body is visible", async ({ page }) => {
      const affine = new AffinePage(page);
      await affine.goto();
      await expect(page.locator("body")).toBeVisible();
    });
  });

  test.describe("Radicale", () => {
    test("loads the home page", async ({ page }) => {
      const radicale = new RadicalePage(page);
      await radicale.goto();
      await expect(page).toHaveURL(/calendar\.dev\.home/);
    });
  });
});
