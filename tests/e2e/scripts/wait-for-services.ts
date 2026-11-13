#!/usr/bin/env node
import { request } from "@playwright/test";
import { SERVICE_URLS } from "../fixtures/services";

interface ServiceCheck {
  name: string;
  url: string;
  endpoint: string;
  expectedStatus: number[];
}

const SERVICE_CHECKS: ServiceCheck[] = [
  {
    name: "Authelia",
    url: SERVICE_URLS.authelia,
    endpoint: "/",
    expectedStatus: [200, 302],
  },
  {
    name: "Immich",
    url: SERVICE_URLS.immich,
    endpoint: "/api/server/version",
    expectedStatus: [200],
  },
  {
    name: "Seafile",
    url: SERVICE_URLS.seafile,
    endpoint: "/",
    expectedStatus: [200, 302],
  },
  {
    name: "AFFiNE",
    url: SERVICE_URLS.affine,
    endpoint: "/",
    expectedStatus: [200, 302],
  },
  {
    name: "Firefly III",
    url: SERVICE_URLS.firefly,
    endpoint: "/",
    expectedStatus: [200, 302],
  },
  {
    name: "Radicale (Calendar)",
    url: SERVICE_URLS.radicale,
    endpoint: "/",
    expectedStatus: [200, 401],
  },
  {
    name: "Radicale (Contacts)",
    url: SERVICE_URLS.contacts,
    endpoint: "/",
    expectedStatus: [200, 401],
  },
];

const TIMEOUT_MS = 60_000;
const POLL_INTERVAL_MS = 2_000;

async function waitForService(check: ServiceCheck): Promise<boolean> {
  const startTime = Date.now();

  while (Date.now() - startTime < TIMEOUT_MS) {
    try {
      const context = await request.newContext({ ignoreHTTPSErrors: true });
      const response = await context.get(`${check.url}${check.endpoint}`);
      await context.dispose();

      if (check.expectedStatus.includes(response.status())) {
        console.log(`✓ ${check.name} is ready`);
        return true;
      }

      console.debug(`${check.name}: unexpected status ${response.status()}`);
    } catch (error) {
      console.debug(`${check.name}: ${error instanceof Error ? error.message : String(error)}`);
    }

    await new Promise((resolve) => setTimeout(resolve, POLL_INTERVAL_MS));
  }

  console.error(`✗ ${check.name} did not become ready within ${TIMEOUT_MS / 1000}s`);
  return false;
}

async function main() {
  console.log(`Waiting for services to be ready (timeout: ${TIMEOUT_MS / 1000}s)...\n`);

  const results = await Promise.all(SERVICE_CHECKS.map(waitForService));
  const allReady = results.every((r) => r);

  console.log("");

  if (allReady) {
    console.log("All services are ready");
    process.exit(0);
  } else {
    console.error("Some services failed to become ready");
    process.exit(1);
  }
}

main().catch((error) => {
  console.error("Readiness check failed:", error);
  process.exit(1);
});
