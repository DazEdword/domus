import { test, expect } from "../../../fixtures/auth";
import { ImmichApiClient } from "../../../fixtures/immich-api";
import { RUN_MARKER, createCleanupRegistry } from "../../../helpers/run-context";
import { openImmichTimeline } from "../../../helpers/immich-ui";
import { resolve } from "path";
import { fileURLToPath } from "url";

const __dirname = fileURLToPath(new URL(".", import.meta.url));
const FIXTURES_DIR = resolve(__dirname, "../../../fixtures/images");

test.describe("Immich Search Behavior", () => {
  // The beforeAll hook (upload + thumbnail-readiness poll + tagging) runs
  // with the first test's timeout, which test.setTimeout inside a body cannot
  // influence - give the describe itself the headroom.
  test.describe.configure({ timeout: 90_000 });

  const cleanup = createCleanupRegistry();
  let assetId: string;
  let filename: string;

  test.beforeAll(async ({ request }) => {
    const api = ImmichApiClient.withKey(request);
    const tagName = `${RUN_MARKER}-findme`;
    const tagId = await api.createTag(tagName);
    cleanup.tagIds.push(tagId);

    filename = `${RUN_MARKER}-19.png`;
    const filePath = resolve(FIXTURES_DIR, "19.png");
    const result = await api.uploadAsset(filename, filePath, new Date());
    cleanup.assetIds.push(result.id);
    assetId = result.id;

    // The search results render thumbnails by asset-id URL too, so the same
    // async thumbnail-job race as the timeline spec applies here.
    await api.waitForThumbnailReady(result.id);

    await api.tagAsset(result.id, tagId);
  });

  test.afterAll(async ({ request }) => {
    const api = ImmichApiClient.withKey(request);
    await api.deleteAssets(cleanup.assetIds);
    await api.emptyTrash();
    for (const tagId of cleanup.tagIds) {
      await api.deleteTag(tagId);
    }
  });

  test("tagged asset appears in search", async ({ page }) => {
    await openImmichTimeline(page);

    const searchInput = page.getByRole("combobox", { name: /search your photos/i });
    await searchInput.click();

    const panel = page.locator(
      `[role="listbox"][id="${await searchInput.getAttribute("aria-controls")}"]`,
    );

    const fileNameButton = panel.getByRole("button", { name: "File name", exact: true });
    await expect(fileNameButton).toBeVisible();
    await fileNameButton.click();
    await searchInput.fill(filename);
    await panel.getByRole("button", { name: "Search", exact: true }).click();

    const thumbnail = page.locator(`img[src*="${assetId}"]`);
    await expect(thumbnail).toBeVisible({ timeout: 15000 });
  });
});
