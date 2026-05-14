import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { Card } from '@/components/ui/Card';
import { Input } from '@/components/ui/Input';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import { SecondaryScreenShell } from '@/components/common/SecondaryScreenShell';
import { useEdgeSwipeBack } from '@/hooks/useEdgeSwipeBack';
import { useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard';
import { kiroApi } from '@/services/api';
import { useAuthStore, useConfigStore, useNotificationStore } from '@/stores';
import type { KiroConfig } from '@/types';
import layoutStyles from './AiProvidersEditLayout.module.scss';

type LocationState = { fromAiProviders?: boolean } | null;

const defaultKiroConfig = (): KiroConfig => ({
  cache: {
    trueCacheEnabled: true,
    trueCacheTtl: '5m',
    trueCacheMaxResponseBytes: 10 * 1024 * 1024,
    inputCacheEnabled: true,
    inputCacheShortTtl: '5m',
    inputCacheLongTtl: '1h',
  },
});

const getErrorMessage = (err: unknown) => {
  if (err instanceof Error) return err.message;
  if (typeof err === 'string') return err;
  return '';
};

const normalizeKiroForm = (config: KiroConfig): KiroConfig => ({
  cache: {
    trueCacheEnabled: Boolean(config.cache.trueCacheEnabled),
    trueCacheTtl: config.cache.trueCacheTtl.trim() || '5m',
    trueCacheMaxResponseBytes:
      Number.isFinite(config.cache.trueCacheMaxResponseBytes) &&
      config.cache.trueCacheMaxResponseBytes > 0
        ? Math.trunc(config.cache.trueCacheMaxResponseBytes)
        : 10 * 1024 * 1024,
    inputCacheEnabled: Boolean(config.cache.inputCacheEnabled),
    inputCacheShortTtl: config.cache.inputCacheShortTtl.trim() || '5m',
    inputCacheLongTtl: config.cache.inputCacheLongTtl.trim() || '1h',
  },
});

const kiroSignature = (config: KiroConfig) => JSON.stringify(normalizeKiroForm(config));

export function AiProvidersKiroEditPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const { showNotification } = useNotificationStore();
  const connectionStatus = useAuthStore((state) => state.connectionStatus);
  const disableControls = connectionStatus !== 'connected';
  const cachedConfig = useConfigStore((state) => state.config?.kiro);
  const updateConfigValue = useConfigStore((state) => state.updateConfigValue);
  const clearCache = useConfigStore((state) => state.clearCache);

  const [form, setForm] = useState<KiroConfig>(() => cachedConfig ?? defaultKiroConfig());
  const [baseline, setBaseline] = useState(() => kiroSignature(cachedConfig ?? defaultKiroConfig()));
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const initializedRef = useRef(false);
  const mountedRef = useRef(false);

  const title = useMemo(() => t('ai_providers.kiro_modal_title'), [t]);

  const handleBack = useCallback(() => {
    const state = location.state as LocationState;
    if (state?.fromAiProviders) {
      navigate(-1);
      return;
    }
    navigate('/ai-providers', { replace: true });
  }, [location.state, navigate]);

  const swipeRef = useEdgeSwipeBack({ onBack: handleBack });

  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        handleBack();
      }
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [handleBack]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (initializedRef.current) return;
    initializedRef.current = true;

    setLoading(true);
    setError('');
    void (async () => {
      try {
        const next = await kiroApi.getKiro();
        if (!mountedRef.current) return;
        setForm(next);
        setBaseline(kiroSignature(next));
        updateConfigValue('kiro', next);
        clearCache('kiro');
      } catch (err: unknown) {
        if (!mountedRef.current) return;
        setError(getErrorMessage(err) || t('notification.refresh_failed'));
      } finally {
        if (mountedRef.current) {
          setLoading(false);
        }
      }
    })();
  }, [clearCache, t, updateConfigValue]);

  const normalized = useMemo(() => normalizeKiroForm(form), [form]);
  const isDirty = kiroSignature(normalized) !== baseline;
  const canSave = !disableControls && !saving && !loading;

  const { allowNextNavigation } = useUnsavedChangesGuard({
    enabled: !loading && !saving,
    shouldBlock: ({ currentLocation, nextLocation }) =>
      isDirty && currentLocation.pathname !== nextLocation.pathname,
    dialog: {
      title: t('common.unsaved_changes_title'),
      message: t('common.unsaved_changes_message'),
      confirmText: t('common.leave'),
      cancelText: t('common.stay'),
      variant: 'danger',
    },
  });

  const saveKiro = async () => {
    setSaving(true);
    setError('');
    try {
      await kiroApi.updateKiro(normalized);
      updateConfigValue('kiro', normalized);
      clearCache('kiro');
      setBaseline(kiroSignature(normalized));
      showNotification(t('notification.kiro_updated'), 'success');
      allowNextNavigation();
      handleBack();
    } catch (err: unknown) {
      const message = getErrorMessage(err);
      setError(message);
      showNotification(`${t('notification.update_failed')}: ${message}`, 'error');
    } finally {
      setSaving(false);
    }
  };

  return (
    <SecondaryScreenShell
      ref={swipeRef}
      contentClassName={layoutStyles.content}
      title={title}
      onBack={handleBack}
      backLabel={t('common.back')}
      backAriaLabel={t('common.back')}
      hideTopBarBackButton
      hideTopBarRightAction
      floatingAction={
        <div className={layoutStyles.floatingActions}>
          <Button
            variant="secondary"
            size="sm"
            onClick={handleBack}
            className={layoutStyles.floatingBackButton}
          >
            {t('common.back')}
          </Button>
          <Button
            size="sm"
            onClick={() => void saveKiro()}
            loading={saving}
            disabled={!canSave}
            className={layoutStyles.floatingSaveButton}
          >
            {t('common.save')}
          </Button>
        </div>
      }
      isLoading={loading}
      loadingLabel={t('common.loading')}
    >
      <Card>
        {error && <div className="error-box">{error}</div>}

        <div className="form-group">
          <ToggleSwitch
            label={t('ai_providers.kiro_true_cache_label')}
            checked={form.cache.trueCacheEnabled}
            onChange={(value) =>
              setForm((prev) => ({
                ...prev,
                cache: { ...prev.cache, trueCacheEnabled: value },
              }))
            }
            disabled={loading || saving || disableControls}
          />
          <div className="hint">{t('ai_providers.kiro_true_cache_hint')}</div>
        </div>

        <Input
          label={t('ai_providers.kiro_true_cache_ttl_label')}
          value={form.cache.trueCacheTtl}
          onChange={(e) =>
            setForm((prev) => ({
              ...prev,
              cache: { ...prev.cache, trueCacheTtl: e.target.value },
            }))
          }
          placeholder="5m"
          disabled={loading || saving || disableControls}
          hint={t('ai_providers.kiro_duration_hint')}
        />

        <Input
          label={t('ai_providers.kiro_true_cache_max_response_bytes_label')}
          type="number"
          min={1}
          value={form.cache.trueCacheMaxResponseBytes}
          onChange={(e) =>
            setForm((prev) => ({
              ...prev,
              cache: {
                ...prev.cache,
                trueCacheMaxResponseBytes: Number(e.target.value),
              },
            }))
          }
          disabled={loading || saving || disableControls}
          hint={t('ai_providers.kiro_true_cache_max_response_bytes_hint')}
        />

        <div className="form-group">
          <ToggleSwitch
            label={t('ai_providers.kiro_input_cache_label')}
            checked={form.cache.inputCacheEnabled}
            onChange={(value) =>
              setForm((prev) => ({
                ...prev,
                cache: { ...prev.cache, inputCacheEnabled: value },
              }))
            }
            disabled={loading || saving || disableControls}
          />
          <div className="hint">{t('ai_providers.kiro_input_cache_hint')}</div>
        </div>

        <Input
          label={t('ai_providers.kiro_input_cache_short_ttl_label')}
          value={form.cache.inputCacheShortTtl}
          onChange={(e) =>
            setForm((prev) => ({
              ...prev,
              cache: { ...prev.cache, inputCacheShortTtl: e.target.value },
            }))
          }
          placeholder="5m"
          disabled={loading || saving || disableControls}
          hint={t('ai_providers.kiro_duration_hint')}
        />

        <Input
          label={t('ai_providers.kiro_input_cache_long_ttl_label')}
          value={form.cache.inputCacheLongTtl}
          onChange={(e) =>
            setForm((prev) => ({
              ...prev,
              cache: { ...prev.cache, inputCacheLongTtl: e.target.value },
            }))
          }
          placeholder="1h"
          disabled={loading || saving || disableControls}
          hint={t('ai_providers.kiro_duration_hint')}
        />

        <div className="hint">{t('ai_providers.kiro_auth_hint')}</div>
      </Card>
    </SecondaryScreenShell>
  );
}
