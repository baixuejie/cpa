package management

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestGetKiroConfigReturnsDefaults(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	cfg := &config.Config{}
	cfg.SetKiroDefaults()
	h := &Handler{cfg: cfg}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v0/management/kiro", nil)

	h.GetKiroConfig(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var body struct {
		Kiro config.KiroConfig `json:"kiro"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, rec.Body.String())
	}
	if body.Kiro.Cache.TrueCacheEnabled == nil || !*body.Kiro.Cache.TrueCacheEnabled {
		t.Fatalf("true-cache-enabled = %v, want true", body.Kiro.Cache.TrueCacheEnabled)
	}
	if body.Kiro.Cache.InputCacheEnabled == nil || !*body.Kiro.Cache.InputCacheEnabled {
		t.Fatalf("input-cache-enabled = %v, want true", body.Kiro.Cache.InputCacheEnabled)
	}
	if body.Kiro.Cache.TrueCacheTTL != "5m" {
		t.Fatalf("true-cache-ttl = %q, want 5m", body.Kiro.Cache.TrueCacheTTL)
	}
}

func TestPatchKiroConfigUpdatesCacheSettings(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg := &config.Config{}
	cfg.SetKiroDefaults()
	h := &Handler{cfg: cfg, configFilePath: configPath}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPatch, "/v0/management/kiro", strings.NewReader(`{
		"cache": {
			"true-cache-enabled": false,
			"true-cache-ttl": "15m",
			"true-cache-max-response-bytes": 2048,
			"input-cache-enabled": false,
			"input-cache-short-ttl": "30s",
			"input-cache-long-ttl": "2h"
		}
	}`))
	c.Request.Header.Set("Content-Type", "application/json")

	h.PatchKiroConfig(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if cfg.Kiro.Cache.TrueCacheEnabled == nil || *cfg.Kiro.Cache.TrueCacheEnabled {
		t.Fatalf("true-cache-enabled = %v, want false", cfg.Kiro.Cache.TrueCacheEnabled)
	}
	if cfg.Kiro.Cache.InputCacheEnabled == nil || *cfg.Kiro.Cache.InputCacheEnabled {
		t.Fatalf("input-cache-enabled = %v, want false", cfg.Kiro.Cache.InputCacheEnabled)
	}
	if cfg.Kiro.Cache.TrueCacheTTL != "15m" {
		t.Fatalf("true-cache-ttl = %q, want 15m", cfg.Kiro.Cache.TrueCacheTTL)
	}
	if cfg.Kiro.Cache.TrueCacheMaxResponseBytes != 2048 {
		t.Fatalf("true-cache-max-response-bytes = %d, want 2048", cfg.Kiro.Cache.TrueCacheMaxResponseBytes)
	}
	if cfg.Kiro.Cache.InputCacheShortTTL != "30s" {
		t.Fatalf("input-cache-short-ttl = %q, want 30s", cfg.Kiro.Cache.InputCacheShortTTL)
	}
	if cfg.Kiro.Cache.InputCacheLongTTL != "2h" {
		t.Fatalf("input-cache-long-ttl = %q, want 2h", cfg.Kiro.Cache.InputCacheLongTTL)
	}
}
