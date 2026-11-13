import { Page } from "@playwright/test";
import { SERVICE_URLS } from "../fixtures/services";

export class RadicalePage {
  readonly page: Page;
  readonly url: string;

  constructor(page: Page) {
    this.page = page;
    this.url = SERVICE_URLS.radicale;
  }

  async goto() {
    await this.page.goto(this.url);
  }

  async isReachable(): Promise<boolean> {
    try {
      await this.goto();
      await this.page.waitForLoadState("domcontentloaded");
      await this.page.locator("body").waitFor({ state: "visible", timeout: 5000 });
      return true;
    } catch {
      return false;
    }
  }

  async getTitle(): Promise<string | null> {
    await this.goto();
    return this.page.title();
  }
}
