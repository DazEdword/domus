import { Page, Locator } from "@playwright/test";
import { SERVICE_URLS } from "../fixtures/services";

export class AutheliaPage {
  readonly page: Page;
  readonly url: string;

  constructor(page: Page) {
    this.page = page;
    this.url = SERVICE_URLS.authelia;
  }

  async goto() {
    await this.page.goto(this.url);
  }

  async login(username: string, password: string) {
    await this.goto();
    await this.page.getByLabel("Username").fill(username);
    await this.page.getByLabel("Password").fill(password);
    await this.page.getByRole("button", { name: /sign in/i }).click();
    await this.page.waitForURL(/^(?!.*auth\.dev\.home\/).*/);
  }

  async logout() {
    await this.page.goto(`${this.url}/logout`);
    await this.page.waitForURL(/auth\.dev\.home/);
  }

  async getSignInButton(): Promise<Locator> {
    return this.page.getByRole("button", { name: /sign in/i });
  }

  async getErrorText(): Promise<string | null> {
    const error = this.page.locator(".notification-error, [role='alert']");
    if (await error.isVisible()) {
      return error.textContent();
    }
    return null;
  }
}
