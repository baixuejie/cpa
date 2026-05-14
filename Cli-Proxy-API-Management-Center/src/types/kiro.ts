/**
 * Kiro provider configuration.
 */

export interface KiroCacheConfig {
  trueCacheEnabled: boolean;
  trueCacheTtl: string;
  trueCacheMaxResponseBytes: number;
  inputCacheEnabled: boolean;
  inputCacheShortTtl: string;
  inputCacheLongTtl: string;
}

export interface KiroConfig {
  cache: KiroCacheConfig;
}
