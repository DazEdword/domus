import { test } from "@playwright/test";
import { fileURLToPath } from "url";
import path from "path";
import { writeFileSync, existsSync, readFileSync } from "fs";
import { SERVICE_URLS } from "../fixtures/services";
import { DEFAULT_TEST_USER } from "../fixtures/users";
import { ensureImmichAdmin } from "../helpers/immich-bootstrap";

test.describe.configure({ mode: "serial" });

const __dirname = fileURLToPath(new URL(".", import.meta.url));
const apiKeyFile = path.resolve(__dirname, "../playwright/.auth/immich-api-key.json");

// Caddy exempts /api/* from forward auth, so the API is reachable directly on
// the Immich origin.
const immichApi = (pathname: string) => `${SERVICE_URLS.immich}${pathname}`;

test("create Immich API key", async ({ page }) => {
  // The OAuth round trip plus session polling needs more headroom than the
  // global 30s on shared CI runners.
  test.setTimeout(60_000);

  if (process.env.IMMICH_API_KEY) {
    test.skip(true, "API key provided via environment variable");
    return;
  }

  if (existsSync(apiKeyFile)) {
    const existing = JSON.parse(readFileSync(apiKeyFile, "utf-8"));
    if (existing.id && existing.key && existing.key !== "PLACEHOLDER_RUN_BOOTSTRAP_SCRIPT") {
      // The file surviving a stack rebuild says nothing about the key still
      // existing server-side, so validate it against the live API before
      // skipping; a stale key otherwise breaks every behavior spec. An API
      // key carries its owner's context, and v3 dropped server-stats, so
      // users/me is the cheapest route that answers 200 for a live key and
      // 401 "Invalid API key" for a stale one.
      const probe = await page.request.get(immichApi("/api/users/me"), {
        headers: { "x-api-key": existing.key },
      });
      const probeStatus = probe.status();
      await probe.body().catch(() => undefined);
      if (probeStatus === 200) {
        test.skip(true, "API key already exists");
        return;
      }
    }
  }

  const user = DEFAULT_TEST_USER;

  // Ensure the first admin exists before driving the OAuth login below:
  // without it Immich refuses the callback exchange on fresh stacks (see
  // immich-bootstrap.ts for why the admin is FC_ADMIN rather than the OAuth
  // test user). auth.setup already did this too - this call keeps the project
  // self-sufficient when iterated on standalone.
  await ensureImmichAdmin(page.request);

  // Navigate to Immich and complete OAuth login
  await page.goto(SERVICE_URLS.immich, { waitUntil: "domcontentloaded" });

  // The setup project already holds an Authelia session, so the redirect can
  // bounce back before we ever get to type. Only drive the form if it shows up.
  const landedOnAuthelia = await page
    .waitForURL(/auth\.dev\.home/, { timeout: 10000 })
    .then(() => true)
    .catch(() => false);

  if (landedOnAuthelia) {
    await page.getByRole("textbox", { name: "Username" }).fill(user.username);
    await page.getByRole("textbox", { name: "Password" }).fill(user.password);
    await page.getByRole("button", { name: /sign in/i }).click();
    await page.waitForURL(/photos\.dev\.home/, { timeout: 20000 });
  }

  // From here on, talk to Immich through page.request: it shares the browser
  // context's cookie jar but is immune to the SPA's ongoing navigations
  // (autoLaunch/OAuth/onboarding all redirect mid-flight, which destroys the
  // execution context under page.evaluate). Waiting on DOM elements is also
  // useless: the first login of any account is parked on /auth/onboarding,
  // which renders no app shell.
  let sessionStatus = 0;
  let sessionBody = "";
  for (let attempt = 0; attempt < 8; attempt++) {
    const res = await page.request.get(immichApi("/api/users/me"));
    sessionStatus = res.status();
    sessionBody = await res.text().catch(() => "");
    if (sessionStatus === 200) break;
    await page.waitForTimeout(1500);
  }

  if (sessionStatus !== 200) {
    throw new Error(
      `Immich OAuth login did not establish a session (users/me: ${sessionStatus} ${sessionBody}) at ${page.url()}`,
    );
  }

  // Dismiss the first-run onboarding wizard so this spec and the later browser
  // specs land in the app shell instead of being parked on /auth/onboarding.
  await page.request.put(immichApi("/api/users/me/onboarding"), {
    data: { isOnboarded: true },
  });

  let result: { apiKey: { id: string }; secret: string } | undefined;
  let lastError = "";
  for (let attempt = 0; attempt < 5; attempt++) {
    const res = await page.request.post(immichApi("/api/api-keys"), {
      data: { name: "playwright-bot-e2e", permissions: ["all"] },
    });

    if (res.ok()) {
      result = await res.json();
      break;
    }

    lastError = `${res.status()} ${await res.text().catch(() => "")}`;
    await page.waitForTimeout(2000);
  }

  if (!result) {
    throw new Error(`Failed to create API key: ${lastError}`);
  }

  const keyData = { id: result.apiKey.id, key: result.secret };
  writeFileSync(apiKeyFile, JSON.stringify(keyData, null, 2));
});
