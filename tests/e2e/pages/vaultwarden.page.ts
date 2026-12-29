import { Page, expect } from "@playwright/test";
import { SERVICE_URLS } from "../fixtures/services";

/**
 * Vaultwarden at https://passwords.dev.home. Login is SSO-only and the
 * /admin mount is the tokenless server panel — plain Authelia-gated HTML,
 * which is what these helpers drive. Organization/invite UX is deliberately
 * not automated: joining needs client-generated keys, and upstream default-org
 * support (dani-garcia/vaultwarden#7422) will reshape that flow first.
 */
export class VaultwardenPage {
  readonly page: Page;
  readonly url = SERVICE_URLS.vaultwarden;

  constructor(page: Page) {
    this.page = page;
  }

  async gotoAdmin() {
    return this.page.goto(`${this.url}/admin`);
  }

  async expectPanel() {
    await expect(this.page).toHaveTitle(/Vaultwarden Admin Panel/);
  }

  /**
   * The panel's IP-header diagnostic: Caddy must send X-Real-IP so login rate
   * limits key on the real client. The badge only appears when the configured
   * header matched what the request carried.
   */
  async expectIpHeaderValid() {
    await this.page.goto(`${this.url}/admin/diagnostics`);
    await expect(this.page.getByTitle("IP_HEADER config seems to be valid.")).toBeVisible({
      timeout: 15_000,
    });
  }
}
