import { test, expect } from "../../../fixtures/auth";
import { ImmichApiClient } from "../../../fixtures/immich-api";
import { RUN_MARKER, createCleanupRegistry } from "../../../helpers/run-context";
import { openImmichTimeline } from "../../../helpers/immich-ui";
import { resolve } from "path";
import { fileURLToPath } from "url";

const __dirname = fileURLToPath(new URL(".", import.meta.url));
const FIXTURES_DIR = resolve(__dirname, "../../../fixtures/images");

test.describe("Immich Upload Behavior", () => {
  const cleanup = createCleanupRegistry();

  test.afterAll(async ({ request }) => {
    const api = ImmichApiClient.withKey(request);
    await api.deleteAssets(cleanup.assetIds);
    await api.emptyTrash();
  });

  test("upload appears in timeline", async ({ page }) => {
    test.setTimeout(120_000);

    const api = ImmichApiClient.withKey(page.request);
    const filename = `${RUN_MARKER}-18.png`;
    const filePath = resolve(FIXTURES_DIR, "18.png");
    const createdAt = new Date();

    const result = await api.uploadAsset(filename, filePath, createdAt);
    cleanup.assetIds.push(result.id);

    const asset = await api.getAsset(result.id);
    expect(asset.id).toBe(result.id);

    // Thumbnail generation runs through Immich's async job queue after the
    // upload, and while the job is queued the timeline grid cell renders NO
    // <img> whose src embeds the asset id (verified on v3.3.3: the thumbnail
    // route answers 404 "Asset media not found" until the job completes). A
    // queued thumbnail is then indistinguishable from a missing asset, which
    // is how this spec flaked. Wait for server-side readiness before
    // asserting against the UI.
    await api.waitForThumbnailReady(result.id);

    await openImmichTimeline(page);

    // Target the exact uploaded asset instead of the day-group heading in the
    // thumbnail alt text: the alt format and the timezone used to bucket assets
    // into days changed across Immich v2/v3, while the thumbnail URL always
    // embeds the asset id (same proven pattern as immich.search.spec.ts).
    const thumbnail = page.locator(`img[src*="${result.id}"]`).first();
    await expect(thumbnail).toBeVisible({ timeout: 60000 });
  });
});
