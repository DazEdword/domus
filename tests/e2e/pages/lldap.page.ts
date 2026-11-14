import { Page, Locator } from "@playwright/test";
import { SERVICE_URLS } from "../fixtures/services";

export class LLDAPPage {
  readonly page: Page;
  readonly url: string;

  constructor(page: Page) {
    this.page = page;
    this.url = SERVICE_URLS.lldap;
  }

  async goto() {
    await this.page.goto(this.url);
    await this.page.waitForLoadState("networkidle");
  }

  async login(username: string, password: string) {
    await this.goto();
    await this.page.locator('input[placeholder="Username"]').fill(username);
    await this.page.locator('input[type="password"]').first().fill(password);
    await this.page.getByRole("button", { name: "Login" }).click();
    await this.page.waitForURL(/\/user\//);
  }

  async logout() {
    await this.page.getByRole("button", { name: /logout/i }).click();
    await this.page.waitForURL(/\/login/);
  }

  async getUsersList(): Promise<Locator> {
    await this.page.goto(`${this.url}/list/users`);
    await this.page.waitForLoadState("networkidle");
    return this.page.locator("table tbody tr");
  }

  async getGroupsList(): Promise<Locator> {
    await this.page.goto(`${this.url}/list/groups`);
    await this.page.waitForLoadState("networkidle");
    return this.page.locator("table tbody tr");
  }
}
