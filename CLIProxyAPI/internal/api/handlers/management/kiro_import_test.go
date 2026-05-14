package management

import (
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	sdkAuth "github.com/router-for-me/CLIProxyAPI/v7/sdk/auth"
)

func TestImportKiroCredentialCreatesAuthRecord(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	authDir := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	h := &Handler{
		cfg:            &config.Config{AuthDir: authDir},
		configFilePath: configPath,
		tokenStore:     sdkAuth.GetTokenStore(),
	}

	body := &strings.Builder{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("refresh_token", strings.Repeat("r", 120))
	_ = writer.WriteField("label", "Kiro Refresh User")
	_ = writer.WriteField("region", "us-east-1")
	_ = writer.WriteField("kiro_version", "0.11.107")
	_ = writer.WriteField("endpoint", "ide")
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v0/management/kiro/import", strings.NewReader(body.String()))
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())

	h.ImportKiroCredential(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	entries, err := os.ReadDir(authDir)
	if err != nil {
		t.Fatalf("read auth dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("auth file count = %d, want 1", len(entries))
	}
	data, err := os.ReadFile(filepath.Join(authDir, entries[0].Name()))
	if err != nil {
		t.Fatalf("read auth file: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, `"refresh_token"`) {
		t.Fatalf("auth file missing refresh_token: %s", text)
	}
	auths, err := h.tokenStore.List(c.Request.Context())
	if err != nil {
		t.Fatalf("list auths: %v", err)
	}
	if len(auths) != 1 {
		t.Fatalf("auth count = %d, want 1", len(auths))
	}
	if auths[0].Provider != "kiro" {
		t.Fatalf("provider = %q, want kiro", auths[0].Provider)
	}
}
