package management

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/kiro"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

// ImportKiroCredential creates a Kiro auth record from a refresh token.
func (h *Handler) ImportKiroCredential(c *gin.Context) {
	if h == nil || h.cfg == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config unavailable"})
		return
	}
	if h.cfg.AuthDir == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "auth directory not configured"})
		return
	}

	refreshToken := strings.TrimSpace(c.PostForm("refresh_token"))
	if err := kiro.ValidateRefreshToken(refreshToken); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid refresh_token", "message": err.Error()})
		return
	}

	label := strings.TrimSpace(c.PostForm("label"))
	if label == "" {
		label = "Kiro User"
	}

	region := firstNonEmpty(strings.TrimSpace(c.PostForm("region")), kiro.DefaultRegion)
	authRegion := firstNonEmpty(strings.TrimSpace(c.PostForm("auth_region")), region)
	apiRegion := firstNonEmpty(strings.TrimSpace(c.PostForm("api_region")), region)
	version := firstNonEmpty(strings.TrimSpace(c.PostForm("kiro_version")), kiro.DefaultVersion)
	endpoint := firstNonEmpty(strings.TrimSpace(c.PostForm("endpoint")), kiro.DefaultEndpoint)
	profileARN := strings.TrimSpace(c.PostForm("profile_arn"))
	accessToken := strings.TrimSpace(c.PostForm("access_token"))
	expiresAtRaw := strings.TrimSpace(c.PostForm("expires_at"))
	refreshBaseURL := strings.TrimSpace(c.PostForm("refresh_base_url"))
	machineID := strings.TrimSpace(c.PostForm("machine_id"))

	var expiresAt string
	if expiresAtRaw != "" {
		parsed, err := time.Parse(time.RFC3339, expiresAtRaw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid expires_at", "message": err.Error()})
			return
		}
		expiresAt = parsed.UTC().Format(time.RFC3339)
	}

	if machineID == "" {
		machineID = kiroMachineIDFromSeed(refreshToken)
	}

	filePart := sanitizeKiroFilePart(label)
	fileName := fmt.Sprintf("kiro-%s.json", filePart)
	record := &coreauth.Auth{
		ID:       fileName,
		Provider: "kiro",
		FileName: fileName,
		Label:    label,
		Attributes: map[string]string{
			"auth_kind":    "oauth",
			"auth_method":  "social",
			"region":       region,
			"auth_region":  authRegion,
			"api_region":   apiRegion,
			"kiro_version": version,
			"endpoint":     endpoint,
			"machine_id":   machineID,
		},
		Metadata: map[string]any{
			"refresh_token": refreshToken,
			"type":          "kiro",
			"label":         label,
			"region":        region,
			"auth_region":   authRegion,
			"api_region":    apiRegion,
			"kiro_version":  version,
			"endpoint":      endpoint,
		},
	}
	if accessToken != "" {
		record.Metadata["access_token"] = accessToken
	}
	if expiresAt != "" {
		record.Metadata["expires_at"] = expiresAt
	}
	if profileARN != "" {
		record.Metadata["profile_arn"] = profileARN
	}
	if refreshBaseURL != "" {
		record.Attributes["refresh_base_url"] = refreshBaseURL
	}

	ctx := context.Background()
	if reqCtx := c.Request.Context(); reqCtx != nil {
		ctx = reqCtx
	}
	savedPath, err := h.saveTokenRecord(ctx, record)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed", "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":      "ok",
		"auth-file":   savedPath,
		"provider":    "kiro",
		"label":       label,
		"region":      region,
		"auth_kind":   "oauth",
		"auth_method": "social",
	})
}

func sanitizeKiroFilePart(s string) string {
	out := strings.TrimSpace(strings.ToLower(s))
	replacers := []string{"/", "_", "\\", "_", ":", "_", " ", "-", "@", "-"}
	for i := 0; i < len(replacers); i += 2 {
		out = strings.ReplaceAll(out, replacers[i], replacers[i+1])
	}
	out = strings.Trim(out, "-_")
	if out == "" {
		return "user"
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func kiroMachineIDFromSeed(seed string) string {
	seed = strings.TrimSpace(seed)
	if seed == "" {
		return "cli-proxy-api"
	}
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:8])
}
