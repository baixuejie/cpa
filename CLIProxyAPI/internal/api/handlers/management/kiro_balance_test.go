package management

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestFetchKiroBalanceAggregatesUsage(t *testing.T) {
	t.Parallel()

	h := &Handler{cfg: &config.Config{}}
	auth := &coreauth.Auth{
		Provider: "kiro",
		Attributes: map[string]string{
			"api_region":   "us-east-1",
			"kiro_version": "0.11.107",
			"machine_id":   "machine-test",
			"api_key":      "ksk_test",
		},
	}

	h.httpTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: io.NopCloser(bytes.NewBufferString(`{
				"nextDateReset": 1747137600,
				"subscriptionInfo": { "subscriptionTitle": "KIRO PRO+" },
				"usageBreakdownList": [{
					"currentUsageWithPrecision": 12.5,
					"usageLimitWithPrecision": 100,
					"freeTrialInfo": {
						"currentUsageWithPrecision": 1.5,
						"usageLimitWithPrecision": 10,
						"freeTrialStatus": "ACTIVE"
					},
					"bonuses": [{
						"currentUsage": 2.0,
						"usageLimit": 20.0,
						"status": "ACTIVE"
					}]
				}]
			}`)),
		}, nil
	})

	balance, err := h.fetchKiroBalance(context.Background(), auth)
	if err != nil {
		t.Fatalf("fetchKiroBalance() error = %v", err)
	}
	if balance.SubscriptionTitle == nil || *balance.SubscriptionTitle != "KIRO PRO+" {
		t.Fatalf("subscription title = %#v, want KIRO PRO+", balance.SubscriptionTitle)
	}
	if balance.CurrentUsage != 16.0 {
		t.Fatalf("current usage = %v, want 16", balance.CurrentUsage)
	}
	if balance.UsageLimit != 130.0 {
		t.Fatalf("usage limit = %v, want 130", balance.UsageLimit)
	}
	if balance.Remaining != 114.0 {
		t.Fatalf("remaining = %v, want 114", balance.Remaining)
	}
}

func TestFetchKiroBalanceFallsBackToIntegerUsageFields(t *testing.T) {
	t.Parallel()

	h := &Handler{cfg: &config.Config{}}
	auth := &coreauth.Auth{
		Provider: "kiro",
		Attributes: map[string]string{
			"api_region": "us-east-1",
			"api_key":    "ksk_test",
		},
	}

	h.httpTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: io.NopCloser(bytes.NewBufferString(`{
				"usageBreakdownList": [{
					"currentUsage": 7,
					"usageLimit": 100,
					"freeTrialInfo": {
						"currentUsage": 3,
						"usageLimit": 10,
						"freeTrialStatus": "ACTIVE"
					}
				}]
			}`)),
		}, nil
	})

	balance, err := h.fetchKiroBalance(context.Background(), auth)
	if err != nil {
		t.Fatalf("fetchKiroBalance() error = %v", err)
	}
	if balance.CurrentUsage != 10.0 {
		t.Fatalf("current usage = %v, want 10", balance.CurrentUsage)
	}
	if balance.UsageLimit != 110.0 {
		t.Fatalf("usage limit = %v, want 110", balance.UsageLimit)
	}
	if balance.Remaining != 100.0 {
		t.Fatalf("remaining = %v, want 100", balance.Remaining)
	}
}

func TestGetKiroBalanceReturnsBadRequestWithoutAuthIndex(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	h := &Handler{cfg: &config.Config{}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v0/management/kiro/balance", nil)

	h.GetKiroBalance(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestGetKiroBalanceRejectsNonKiroAuth(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{Provider: "claude", ID: "claude-test.json", FileName: "claude-test.json"}
	if _, err := manager.Register(context.Background(), auth); err != nil {
		t.Fatalf("register auth: %v", err)
	}
	list := manager.List()
	if len(list) != 1 {
		t.Fatalf("auth count = %d, want 1", len(list))
	}
	auth = list[0]
	h := &Handler{
		cfg:         &config.Config{},
		authManager: manager,
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v0/management/kiro/balance?auth_index="+auth.Index, nil)

	h.GetKiroBalance(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "not a kiro credential") {
		t.Fatalf("body = %s, want non-kiro error", rec.Body.String())
	}
}
