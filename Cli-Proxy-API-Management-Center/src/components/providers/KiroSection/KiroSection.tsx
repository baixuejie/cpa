import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/Button';
import { Card } from '@/components/ui/Card';
import iconKiro from '@/assets/icons/kiro.svg';
import type { KiroConfig } from '@/types';
import styles from '@/pages/AiProvidersPage.module.scss';

interface KiroSectionProps {
  config: KiroConfig | null | undefined;
  loading: boolean;
  disableControls: boolean;
  isSwitching: boolean;
  onEdit: () => void;
}

export function KiroSection({
  config,
  loading,
  disableControls,
  isSwitching,
  onEdit,
}: KiroSectionProps) {
  const { t } = useTranslation();
  const showLoadingPlaceholder = loading && !config;
  const cache = config?.cache;

  return (
    <Card
      title={
        <span className={styles.cardTitle}>
          <img src={iconKiro} alt="" className={styles.cardTitleIcon} />
          {t('ai_providers.kiro_title')}
        </span>
      }
      extra={
        <Button size="sm" onClick={onEdit} disabled={disableControls || loading || isSwitching}>
          {t('common.edit')}
        </Button>
      }
    >
      {showLoadingPlaceholder ? (
        <div className="hint">{t('common.loading')}</div>
      ) : (
        <>
          <div className={styles.fieldRow}>
            <span className={styles.fieldLabel}>{t('ai_providers.kiro_true_cache_label')}:</span>
            <span className={styles.fieldValue}>
              {cache?.trueCacheEnabled ? t('common.yes') : t('common.no')}
            </span>
          </div>
          <div className={styles.fieldRow}>
            <span className={styles.fieldLabel}>{t('ai_providers.kiro_true_cache_ttl_label')}:</span>
            <span className={styles.fieldValue}>{cache?.trueCacheTtl || '5m'}</span>
          </div>
          <div className={styles.fieldRow}>
            <span className={styles.fieldLabel}>
              {t('ai_providers.kiro_true_cache_max_response_bytes_label')}:
            </span>
            <span className={styles.fieldValue}>
              {cache?.trueCacheMaxResponseBytes ?? 10 * 1024 * 1024}
            </span>
          </div>
          <div className={styles.fieldRow} style={{ marginTop: 8 }}>
            <span className={styles.fieldLabel}>{t('ai_providers.kiro_input_cache_label')}:</span>
            <span className={styles.fieldValue}>
              {cache?.inputCacheEnabled ? t('common.yes') : t('common.no')}
            </span>
          </div>
          <div className={styles.fieldRow}>
            <span className={styles.fieldLabel}>
              {t('ai_providers.kiro_input_cache_short_ttl_label')}:
            </span>
            <span className={styles.fieldValue}>{cache?.inputCacheShortTtl || '5m'}</span>
          </div>
          <div className={styles.fieldRow}>
            <span className={styles.fieldLabel}>
              {t('ai_providers.kiro_input_cache_long_ttl_label')}:
            </span>
            <span className={styles.fieldValue}>{cache?.inputCacheLongTtl || '1h'}</span>
          </div>
          <div className="hint" style={{ marginTop: 12 }}>
            {t('ai_providers.kiro_auth_hint')}
          </div>
        </>
      )}
    </Card>
  );
}
