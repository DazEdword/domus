import { APIRequestContext, APIResponse } from "@playwright/test";
import { readFileSync } from "fs";
import { resolve } from "path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "url";
import { SERVICE_URLS } from "./services";

const __dirname = fileURLToPath(new URL(".", import.meta.url));
const API_KEY_FILE = resolve(__dirname, "../playwright/.auth/immich-api-key.json");

interface ApiKeyData {
  id: string;
  key: string;
}

export interface UploadResult {
  id: string;
  filename: string;
}

export class ImmichApiClient {
  constructor(
    private readonly request: APIRequestContext,
    private readonly apiKey: string,
    private readonly baseURL: string,
  ) {}

  static withKey(request: APIRequestContext): ImmichApiClient {
    let apiKey: string;

    if (process.env.IMMICH_API_KEY) {
      apiKey = process.env.IMMICH_API_KEY;
    } else {
      const data: ApiKeyData = JSON.parse(readFileSync(API_KEY_FILE, "utf-8"));
      apiKey = data.key;
    }

    return new ImmichApiClient(request, apiKey, SERVICE_URLS.immich);
  }

  private headers(): Record<string, string> {
    return { "x-api-key": this.apiKey };
  }

  /**
   * afterAll cleanup from parallel specs can collide inside Immich: while a
   * sibling worker's emptyTrash batch is purging the same asset-tag join rows,
   * a tag/asset delete can transiently answer 5xx. Verified locally that the
   * identical lifecycle succeeds on the first attempt when not racing, so
   * retry server errors briefly before surfacing them.
   */
  private async mutating(op: () => Promise<APIResponse>, attempts = 3): Promise<APIResponse> {
    let res = await op();
    for (let i = 1; i < attempts && res.status() >= 500; i++) {
      await res.body().catch(() => undefined);
      await sleep(1000);
      res = await op();
    }
    return res;
  }

  async uploadAsset(name: string, filePath: string, createdAt: Date): Promise<UploadResult> {
    const formData = new FormData();
    const buffer = readFileSync(filePath);
    // Immich dedupes same-user uploads by whole-file checksum against live
    // asset rows: parallel workers/repeats uploading the identical fixture
    // get the SAME asset id, and one worker's afterAll (delete + emptyTrash)
    // then purges the asset another worker is still asserting on. Append a
    // nonce so every upload is a distinct checksum; decoders stop at the PNG
    // IEND chunk, so the trailing bytes don't affect EXIF/thumbnails.
    const nonce = Buffer.from(`akalule-e2e ${name} ${createdAt.getTime()} ${Math.random()}\n`);
    const blob = new Blob([buffer, nonce]);
    formData.append("assetData", blob, name);
    formData.append("deviceAssetId", `${name}-${createdAt.getTime()}`);
    formData.append("deviceId", "playwright-e2e");
    formData.append("fileCreatedAt", createdAt.toISOString());
    formData.append("fileModifiedAt", createdAt.toISOString());
    formData.append("filename", name);

    const res = await this.request.post(`${this.baseURL}/api/assets`, {
      headers: this.headers(),
      multipart: formData,
    });

    if (!res.ok()) {
      throw new Error(`Upload failed: ${res.status()} ${await res.text()}`);
    }

    const json = await res.json();
    return { id: json.id, filename: name };
  }

  async getAsset(id: string): Promise<Record<string, unknown>> {
    const res = await this.request.get(`${this.baseURL}/api/assets/${id}`, {
      headers: this.headers(),
    });
    if (!res.ok()) throw new Error(`Get asset failed: ${res.status()}`);
    return res.json();
  }

  /**
   * Waits until the async thumbnail-generation job has produced the asset's
   * thumbnail. Verified against Immich v3.3.3: until the job completes,
   * GET /api/assets/<id>/thumbnail answers 404 "Asset media not found" and the
   * timeline grid renders no <img> whose src embeds the asset id - a queued
   * thumbnail is indistinguishable from a missing asset, which is how this
   * spec could flake. Poll the same endpoint the timeline image uses.
   */
  async waitForThumbnailReady(id: string, timeoutMs = 30_000): Promise<void> {
    const url = `${this.baseURL}/api/assets/${id}/thumbnail`;
    const deadline = Date.now() + timeoutMs;
    let lastStatus = "n/a";
    for (;;) {
      const res = await this.request.get(url, { headers: this.headers() });
      lastStatus = String(res.status());
      await res.body().catch(() => undefined);
      if (lastStatus === "200") return;
      if (Date.now() >= deadline) {
        throw new Error(
          `Thumbnail for asset ${id} not ready within ${timeoutMs}ms (last status ${lastStatus})`,
        );
      }
      await sleep(1000);
    }
  }

  async updateAsset(id: string, body: Record<string, unknown>): Promise<void> {
    const res = await this.request.put(`${this.baseURL}/api/assets/${id}`, {
      headers: this.headers(),
      data: body,
    });
    if (!res.ok()) throw new Error(`Update asset failed: ${res.status()} ${await res.text()}`);
  }

  async createTag(name: string): Promise<string> {
    const res = await this.request.post(`${this.baseURL}/api/tags`, {
      headers: this.headers(),
      data: { name, color: "#000000" },
    });
    if (!res.ok()) throw new Error(`Create tag failed: ${res.status()} ${await res.text()}`);
    const json = await res.json();
    return json.id;
  }

  async tagAsset(assetId: string, tagId: string): Promise<void> {
    // In Immich v2, PUT /api/assets/:id { tags } silently no-ops. The tag
    // endpoints accept the reverse assignment: attach asset(s) to a tag.
    const res = await this.request.put(`${this.baseURL}/api/tags/${tagId}/assets`, {
      headers: this.headers(),
      data: { ids: [assetId] },
    });
    if (!res.ok()) throw new Error(`Tag asset failed: ${res.status()} ${await res.text()}`);
  }

  async searchMetadata(query: string): Promise<Record<string, unknown>[]> {
    const res = await this.request.post(`${this.baseURL}/api/search/metadata`, {
      headers: this.headers(),
      data: { query },
    });
    if (!res.ok()) throw new Error(`Search failed: ${res.status()}`);
    const json = await res.json();
    return json.assets?.items ?? [];
  }

  async deleteAssets(ids: string[]): Promise<void> {
    if (ids.length === 0) return;
    const res = await this.mutating(() =>
      this.request.delete(`${this.baseURL}/api/assets`, {
        headers: this.headers(),
        data: { ids },
      }),
    );
    if (res.ok()) return;
    const body = await res.text().catch(() => "");
    // Cleanup is end-state driven: when a racy sibling purge erased these
    // assets before our call, the server answers 4xx for the already-missing
    // ids. Verify none survive and treat that as success; anything that still
    // exists (or an unreadable error) keeps failing loudly.
    const survivors: string[] = [];
    for (const id of ids) {
      const check = await this.request.get(`${this.baseURL}/api/assets/${id}`, {
        headers: this.headers(),
      });
      const status = check.status();
      await check.body().catch(() => undefined);
      if (status === 200) survivors.push(id);
    }
    if (survivors.length === 0) return;
    throw new Error(
      `Delete assets failed: ${res.status()} ${body} (still present: ${survivors.join(", ")})`,
    );
  }

  async emptyTrash(): Promise<void> {
    const res = await this.mutating(() =>
      this.request.post(`${this.baseURL}/api/trash/empty`, {
        headers: this.headers(),
      }),
    );
    if (!res.ok()) throw new Error(`Empty trash failed: ${res.status()}`);
  }

  async deleteTag(id: string): Promise<void> {
    const res = await this.mutating(() =>
      this.request.delete(`${this.baseURL}/api/tags/${id}`, {
        headers: this.headers(),
      }),
    );
    if (res.ok()) return;
    const body = await res.text().catch(() => "");
    // A 5xx during a racy parallel delete can still commit server-side, and a
    // later attempt (or a sibling cleanup) then answers 400 "Not found or no
    // tag.read access" (v3's not-found shape for vanished tags, verified on
    // 3.3.3). Cleanup wants idempotence, not archaeology: already-gone is
    // success; anything else keeps the original strict behavior.
    if (res.status() === 400 && body.toLowerCase().includes("not found")) return;
    throw new Error(`Delete tag failed: ${res.status()} ${body}`);
  }
}
