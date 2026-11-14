import { test as base, expect } from "@playwright/test";
import { AutheliaPage } from "../pages/authelia.page";

type AuthFixtures = {
  autheliaPage: AutheliaPage;
};

export const test = base.extend<AuthFixtures>({
  autheliaPage: async ({ page }, use) => {
    await use(new AutheliaPage(page));
  },
});

export { expect };
