/**
 * 认证文件相关类型
 * 基于原项目 src/modules/auth-files.js
 */

import type { RecentRequestBucket } from '@/utils/recentRequests';

export interface KiroBalanceInfo {
  subscriptionTitle?: string;
  currentUsage: number;
  usageLimit: number;
  remaining: number;
  usagePercentage: number;
  nextResetAt?: number;
}

export interface AuthFileLastError {
  code?: string;
  message?: string;
  retryable?: boolean;
  http_status?: number;
}

export type AuthFileType =
  | 'qwen'
  | 'kimi'
  | 'gemini'
  | 'gemini-cli'
  | 'aistudio'
  | 'claude'
  | 'codex'
  | 'antigravity'
  | 'iflow'
  | 'vertex'
  | 'empty'
  | 'unknown';

export interface AuthFileItem {
  name: string;
  type?: AuthFileType | string;
  provider?: string;
  size?: number;
  authIndex?: string | number | null;
  runtimeOnly?: boolean | string;
  disabled?: boolean;
  unavailable?: boolean;
  status?: string;
  statusMessage?: string;
  lastRefresh?: string | number;
  expiresAt?: string | number;
  nextRefreshAfter?: string | number;
  nextRetryAfter?: string | number;
  lastError?: AuthFileLastError;
  modified?: number;
  success?: unknown;
  failed?: unknown;
  kiroBalance?: KiroBalanceInfo;
  kiroBalanceStatus?: 'idle' | 'loading' | 'success' | 'error';
  kiroBalanceError?: string;
  recent_requests?: RecentRequestBucket[];
  recentRequests?: RecentRequestBucket[];
  [key: string]: unknown;
}

export interface AuthFilesResponse {
  files: AuthFileItem[];
  total?: number;
}
