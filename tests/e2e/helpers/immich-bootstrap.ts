import { APIRequestContext } from "@playwright/test";
import { SERVICE_URLS } from "../fixtures/services";
import { FC_ADMIN } from "../fixtures/users";

/**
 * Immich refuses every auth path - including the OAuth callback exchange -
 * until the very first admin account exists. Ephemeral CI stacks always hit
 * this; rebuilt dev stacks with persisted volumes usually already have one.
 * Any spec project that drives an OAuth login must therefore ensure an admin
 * FIRST, or the login silently parks on a session that can never be
 * established (that silent failure was the original flake: auth.setup saved a
 * storage state without Immich auth, forcing every browser test to redo the
 * full SSO round trip).
 *
 * The admin is FC_ADMIN rather than the OAuth test user: admins additionally
 * get the "new version available" dialog, whose overlay blocks clicks in the
 * browser-driven behavior specs. If an admin already exists the endpoint
 * rejects us, which we can safely ignore — and on the normal path it always
 * does: `mage demo:up` runs `domus deploy bootstrap`, whose photos-admin
 * step signs FC_ADMIN up through this same API (the manifest user in the
 * admin group, per docs/DEPLOYMENT.md §7). This helper keeps standalone
 * project runs self-sufficient on stacks that skipped that step.
 */
export async function ensureImmichAdmin(request: APIRequestContext): Promise<void> {
  const res = await request.post(`${SERVICE_URLS.immich}/api/auth/admin-sign-up`, {
    data: {
      email: FC_ADMIN.email,
      password: FC_ADMIN.password,
      name: FC_ADMIN.displayName,
    },
  });
  if (res.ok()) return;
  const body = await res.text().catch(() => "");
  const lower = body.toLowerCase();
  // Immich has worded the "an admin already exists" rejection differently
  // across versions ("already has an admin" in v2, "Admin setup is not
  // available" in v3.3+); either way there is nothing left to do.
  if (lower.includes("already has an admin") || lower.includes("admin setup is not available")) {
    return;
  }
  throw new Error(`Failed to create Immich admin user: ${res.status()} ${body}`);
}
