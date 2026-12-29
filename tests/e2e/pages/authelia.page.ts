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
    // Callers may already sit on the portal, bounced there by a gated app with
    // an ?rd= back to it; navigating to the portal root would drop that rd and
    // strand the session on /authenticated instead of returning to the app.
    if (!this.page.url().startsWith(this.url)) await this.goto();
    // getByLabel("Password") is ambiguous on the Authelia form: the
    // "Toggle password visibility" button's aria-label also contains it.
    // Role+name targets the inputs only (same locators as auth.setup.ts).
    await this.page.getByRole("textbox", { name: "Username" }).fill(username);
    await this.page.getByRole("textbox", { name: "Password" }).fill(password);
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
