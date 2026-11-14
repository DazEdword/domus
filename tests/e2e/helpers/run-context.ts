export const RUN_MARKER = `e2e-${Date.now().toString(36)}`;

export interface CleanupRegistry {
  assetIds: string[];
  tagIds: string[];
}

export function createCleanupRegistry(): CleanupRegistry {
  return { assetIds: [], tagIds: [] };
}
