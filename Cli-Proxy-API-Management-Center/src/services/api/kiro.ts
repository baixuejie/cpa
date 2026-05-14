/**
 * Kiro provider settings API.
 */

import { apiClient } from './client';
import { normalizeKiroConfig } from './transformers';
import type { KiroConfig } from '@/types';

const serializeKiroConfig = (config: KiroConfig) => ({
  cache: {
    'true-cache-enabled': config.cache.trueCacheEnabled,
    'true-cache-ttl': config.cache.trueCacheTtl,
    'true-cache-max-response-bytes': config.cache.trueCacheMaxResponseBytes,
    'input-cache-enabled': config.cache.inputCacheEnabled,
    'input-cache-short-ttl': config.cache.inputCacheShortTtl,
    'input-cache-long-ttl': config.cache.inputCacheLongTtl,
  },
});

export const kiroApi = {
  async getKiro(): Promise<KiroConfig> {
    const data = await apiClient.get('/kiro');
    return normalizeKiroConfig(data) ?? {
      cache: {
        trueCacheEnabled: true,
        trueCacheTtl: '5m',
        trueCacheMaxResponseBytes: 10 * 1024 * 1024,
        inputCacheEnabled: true,
        inputCacheShortTtl: '5m',
        inputCacheLongTtl: '1h',
      },
    };
  },

  updateKiro: (config: KiroConfig) => apiClient.patch('/kiro', serializeKiroConfig(config)),
};
