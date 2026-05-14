package management

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	kiroauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/kiro"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

type kiroBalanceResponse struct {
	SubscriptionTitle *string `json:"subscription_title,omitempty"`
	CurrentUsage      float64 `json:"current_usage"`
	UsageLimit        float64 `json:"usage_limit"`
	Remaining         float64 `json:"remaining"`
	UsagePercentage   float64 `json:"usage_percentage"`
	NextResetAt       *int64  `json:"next_reset_at,omitempty"`
}

type kiroUsageLimitsResponse struct {
	NextDateReset    *float64                 `json:"nextDateReset,omitempty"`
	SubscriptionInfo *kiroSubscriptionInfo    `json:"subscriptionInfo,omitempty"`
	UsageBreakdowns  []kiroUsageBreakdownItem `json:"usageBreakdownList,omitempty"`
}

type kiroSubscriptionInfo struct {
	SubscriptionTitle *string `json:"subscriptionTitle,omitempty"`
}

type kiroUsageBreakdownItem struct {
	CurrentUsage              int64              `json:"currentUsage"`
	CurrentUsageWithPrecision float64            `json:"currentUsageWithPrecision"`
	Bonuses                   []kiroUsageBonus   `json:"bonuses,omitempty"`
	FreeTrialInfo             *kiroFreeTrialInfo `json:"freeTrialInfo,omitempty"`
	NextDateReset             *float64           `json:"nextDateReset,omitempty"`
	UsageLimit                int64              `json:"usageLimit"`
	UsageLimitWithPrecision   float64            `json:"usageLimitWithPrecision"`
}

type kiroUsageBonus struct {
	CurrentUsage float64 `json:"currentUsage"`
	UsageLimit   float64 `json:"usageLimit"`
	Status       *string `json:"status,omitempty"`
}

type kiroFreeTrialInfo struct {
	CurrentUsage              int64   `json:"currentUsage"`
	CurrentUsageWithPrecision float64 `json:"currentUsageWithPrecision"`
	UsageLimit                int64   `json:"usageLimit"`
	UsageLimitWithPrecision   float64 `json:"usageLimitWithPrecision"`
	FreeTrialStatus           *string `json:"freeTrialStatus,omitempty"`
}

func (h *Handler) GetKiroBalance(c *gin.Context) {
	authIndex := strings.TrimSpace(c.Query("auth_index"))
	auth := h.authByIndex(authIndex)
	if auth == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid auth_index"})
		return
	}
	if !strings.EqualFold(strings.TrimSpace(auth.Provider), "kiro") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "auth is not a kiro credential"})
		return
	}

	resp, err := h.fetchKiroBalance(c.Request.Context(), auth)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "kiro balance fetch failed", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *Handler) fetchKiroBalance(ctx context.Context, auth *coreauth.Auth) (*kiroBalanceResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if auth == nil {
		return nil, fmt.Errorf("auth is nil")
	}

	token, err := h.resolveTokenForAuth(ctx, auth)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("kiro token not found")
	}

	creds := kiroauth.CredentialsFromAuth(auth, h.cfg)
	region := strings.TrimSpace(creds.APIRegion)
	if region == "" {
		region = kiroauth.DefaultRegion
	}
	host := fmt.Sprintf("q.%s.amazonaws.com", region)
	requestURL := fmt.Sprintf(
		"https://%s/getUsageLimits?origin=AI_EDITOR&resourceType=AGENTIC_REQUEST",
		host,
	)
	if strings.TrimSpace(creds.ProfileARN) != "" {
		requestURL += "&profileArn=" + url.QueryEscape(strings.TrimSpace(creds.ProfileARN))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("host", host)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Connection", "close")
	req.Header.Set("x-amz-user-agent", fmt.Sprintf("aws-sdk-js/1.0.0 KiroIDE-%s-%s", creds.Version, creds.MachineID))
	req.Header.Set(
		"user-agent",
		fmt.Sprintf(
			"aws-sdk-js/1.0.0 ua/2.1 os/linux lang/js md/nodejs#22 api/codewhispererruntime#1.0.0 m/N,E KiroIDE-%s-%s",
			creds.Version,
			creds.MachineID,
		),
	)
	req.Header.Set("amz-sdk-invocation-id", time.Now().UTC().Format("20060102150405.000000000"))
	req.Header.Set("amz-sdk-request", "attempt=1; max=1")
	if creds.IsAPIKey() {
		req.Header.Set("tokentype", "API_KEY")
	}

	client := &http.Client{
		Timeout: 60 * time.Second,
	}
	if h != nil && h.httpTransport != nil {
		client.Transport = h.httpTransport
	} else {
		client.Transport = h.apiCallTransport(auth)
	}
	httpResp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("status %d", httpResp.StatusCode)
	}

	var payload kiroUsageLimitsResponse
	if err := json.NewDecoder(httpResp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	currentUsage := kiroCurrentUsage(payload)
	usageLimit := kiroUsageLimit(payload)
	remaining := usageLimit - currentUsage
	if remaining < 0 {
		remaining = 0
	}
	usagePercentage := 0.0
	if usageLimit > 0 {
		usagePercentage = (currentUsage / usageLimit) * 100.0
		if usagePercentage > 100 {
			usagePercentage = 100
		}
	}

	var nextResetAt *int64
	if payload.NextDateReset != nil {
		ts := int64(*payload.NextDateReset)
		nextResetAt = &ts
	}

	var subscriptionTitle *string
	if payload.SubscriptionInfo != nil && payload.SubscriptionInfo.SubscriptionTitle != nil {
		title := strings.TrimSpace(*payload.SubscriptionInfo.SubscriptionTitle)
		if title != "" {
			subscriptionTitle = &title
		}
	}

	return &kiroBalanceResponse{
		SubscriptionTitle: subscriptionTitle,
		CurrentUsage:      currentUsage,
		UsageLimit:        usageLimit,
		Remaining:         remaining,
		UsagePercentage:   usagePercentage,
		NextResetAt:       nextResetAt,
	}, nil
}

func kiroUsageLimit(payload kiroUsageLimitsResponse) float64 {
	if len(payload.UsageBreakdowns) == 0 {
		return 0
	}
	breakdown := payload.UsageBreakdowns[0]
	total := breakdown.UsageLimitWithPrecision
	if total == 0 && breakdown.UsageLimit > 0 {
		total = float64(breakdown.UsageLimit)
	}
	if breakdown.FreeTrialInfo != nil && kiroStatusActive(breakdown.FreeTrialInfo.FreeTrialStatus) {
		trialLimit := breakdown.FreeTrialInfo.UsageLimitWithPrecision
		if trialLimit == 0 && breakdown.FreeTrialInfo.UsageLimit > 0 {
			trialLimit = float64(breakdown.FreeTrialInfo.UsageLimit)
		}
		total += trialLimit
	}
	for _, bonus := range breakdown.Bonuses {
		if kiroStatusActive(bonus.Status) {
			total += bonus.UsageLimit
		}
	}
	return total
}

func kiroCurrentUsage(payload kiroUsageLimitsResponse) float64 {
	if len(payload.UsageBreakdowns) == 0 {
		return 0
	}
	breakdown := payload.UsageBreakdowns[0]
	total := breakdown.CurrentUsageWithPrecision
	if total == 0 && breakdown.CurrentUsage > 0 {
		total = float64(breakdown.CurrentUsage)
	}
	if breakdown.FreeTrialInfo != nil && kiroStatusActive(breakdown.FreeTrialInfo.FreeTrialStatus) {
		trialUsage := breakdown.FreeTrialInfo.CurrentUsageWithPrecision
		if trialUsage == 0 && breakdown.FreeTrialInfo.CurrentUsage > 0 {
			trialUsage = float64(breakdown.FreeTrialInfo.CurrentUsage)
		}
		total += trialUsage
	}
	for _, bonus := range breakdown.Bonuses {
		if kiroStatusActive(bonus.Status) {
			total += bonus.CurrentUsage
		}
	}
	return total
}

func kiroStatusActive(status *string) bool {
	if status == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(*status), "ACTIVE")
}
