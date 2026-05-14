package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	kiroauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/kiro"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	kiroprotocol "github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/kiro"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	log "github.com/sirupsen/logrus"
)

type KiroExecutor struct {
	cfg *config.Config
}

func NewKiroExecutor(cfg *config.Config) *KiroExecutor {
	return &KiroExecutor{cfg: cfg}
}

func (e *KiroExecutor) Identifier() string { return "kiro" }

func (e *KiroExecutor) PrepareRequest(req *http.Request, auth *coreauth.Auth) error {
	if req == nil {
		return nil
	}
	creds := kiroauth.CredentialsFromAuth(auth, e.cfg)
	token := creds.BearerToken()
	if strings.TrimSpace(token) == "" {
		return fmt.Errorf("kiro executor: missing bearer token")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if creds.IsAPIKey() {
		req.Header.Set("tokentype", "API_KEY")
	}
	return nil
}

func (e *KiroExecutor) HttpRequest(ctx context.Context, auth *coreauth.Auth, req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, fmt.Errorf("kiro executor: request is nil")
	}
	httpReq := req.WithContext(ctx)
	if err := e.PrepareRequest(httpReq, auth); err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(httpReq)
}

func (e *KiroExecutor) Execute(ctx context.Context, auth *coreauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	forceThinking := requestedModelWantsThinking(opts, req.Model)
	converted, err := kiroprotocol.ConvertAnthropicRequestWithThinkingHint(req.Payload, forceThinking)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	converted.ThinkingEnabled = converted.ThinkingEnabled || forceThinking
	upstreamBody, err := json.Marshal(converted.Request)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	creds := kiroauth.CredentialsFromAuth(auth, e.cfg)
	if creds.ProfileARN != "" {
		upstreamBody, err = kiroprotocol.InjectProfileARN(upstreamBody, creds.ProfileARN)
		if err != nil {
			return cliproxyexecutor.Response{}, err
		}
	}

	headers := http.Header{}
	inputReport := e.inputCacheReport(req.Payload)
	trueCache := e.trueCache(auth)
	if trueCache != nil && kiroprotocol.TrueCacheEligible(req.Payload) {
		if key, keyErr := kiroprotocol.TrueCacheKey(upstreamBody); keyErr == nil {
			if cached, ok := trueCache.Get(key); ok {
				refreshed := kiroprotocol.RefreshCachedAnthropicIDs(cached)
				if cacheableAnthropicResponse(refreshed) {
					headers.Set("x-kiro-true-cache", "hit")
					return cliproxyexecutor.Response{Payload: refreshed, Headers: headers}, nil
				}
			}
			resp, execErr := e.executeUpstream(ctx, auth, creds, upstreamBody, responseModel(req, converted), converted.ToolNameMap, converted.ThinkingEnabled)
			if execErr != nil {
				return cliproxyexecutor.Response{}, execErr
			}
			headers = resp.Headers.Clone()
			headers.Set("x-kiro-true-cache", "miss")
			resp.Payload = applyKiroInputCacheUsage(resp.Payload, inputReport)
			if cacheableAnthropicResponse(resp.Payload) {
				_ = trueCache.Put(key, resp.Payload)
			}
			resp.Headers = headers
			return resp, nil
		}
	}

	resp, err := e.executeUpstream(ctx, auth, creds, upstreamBody, responseModel(req, converted), converted.ToolNameMap, converted.ThinkingEnabled)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	if resp.Headers == nil {
		resp.Headers = http.Header{}
	}
	resp.Headers.Set("x-kiro-true-cache", "bypass")
	resp.Payload = applyKiroInputCacheUsage(resp.Payload, inputReport)
	return resp, nil
}

func (e *KiroExecutor) ExecuteStream(ctx context.Context, auth *coreauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (*cliproxyexecutor.StreamResult, error) {
	start := time.Now()
	forceThinking := requestedModelWantsThinking(opts, req.Model)
	converted, err := kiroprotocol.ConvertAnthropicRequestWithThinkingHint(req.Payload, forceThinking)
	if err != nil {
		return nil, err
	}
	converted.ThinkingEnabled = converted.ThinkingEnabled || forceThinking
	upstreamBody, err := json.Marshal(converted.Request)
	if err != nil {
		return nil, err
	}
	creds := kiroauth.CredentialsFromAuth(auth, e.cfg)
	if creds.ProfileARN != "" {
		upstreamBody, err = kiroprotocol.InjectProfileARN(upstreamBody, creds.ProfileARN)
		if err != nil {
			return nil, err
		}
	}

	inputReportCh := make(chan *kiroprotocol.InputCacheReport, 1)
	go func() {
		inputReportCh <- e.inputCacheReport(req.Payload)
	}()
	openStart := time.Now()
	httpResp, err := e.openUpstream(ctx, auth, creds, upstreamBody)
	openDuration := time.Since(openStart)
	if err != nil {
		return nil, err
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		defer httpResp.Body.Close()
		data, _ := io.ReadAll(httpResp.Body)
		return nil, statusErr{code: httpResp.StatusCode, msg: string(data)}
	}

	inputReport := nonBlockingInputCacheReport(inputReportCh, req.Payload)
	out := make(chan cliproxyexecutor.StreamChunk)
	converter := kiroprotocol.NewSSEConverter(responseModel(req, converted), converted.ToolNameMap, converted.ThinkingEnabled)
	converter.SetInputUsage(inputUsageFromReport(inputReport))
	go func() {
		defer close(out)
		defer httpResp.Body.Close()
		var firstUpstreamFrameAt time.Time
		var firstDownstreamPayloadAt time.Time
		frameCount := 0
		chunkCount := 0
		send := func(chunk []byte) bool {
			if len(chunk) > 0 && firstDownstreamPayloadAt.IsZero() {
				firstDownstreamPayloadAt = time.Now()
			}
			chunkCount++
			select {
			case out <- cliproxyexecutor.StreamChunk{Payload: chunk}:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for _, chunk := range converter.InitialChunks() {
			if !send(chunk) {
				return
			}
		}
		decoder := &kiroprotocol.EventStreamDecoder{}
		buf := make([]byte, 32*1024)
		for {
			n, readErr := httpResp.Body.Read(buf)
			if n > 0 {
				frames, errDecode := decoder.Feed(buf[:n])
				if errDecode != nil {
					select {
					case out <- cliproxyexecutor.StreamChunk{Err: errDecode}:
					case <-ctx.Done():
					}
					return
				}
				for _, frame := range frames {
					if firstUpstreamFrameAt.IsZero() {
						firstUpstreamFrameAt = time.Now()
					}
					frameCount++
					chunks, errConvert := converter.ProcessFrame(frame)
					if errConvert != nil {
						select {
						case out <- cliproxyexecutor.StreamChunk{Err: errConvert}:
						case <-ctx.Done():
						}
						return
					}
					for _, chunk := range chunks {
						if !send(chunk) {
							return
						}
					}
				}
			}
			if readErr != nil {
				if readErr != io.EOF {
					select {
					case out <- cliproxyexecutor.StreamChunk{Err: readErr}:
					case <-ctx.Done():
					}
					logKiroStreamTiming(req, len(upstreamBody), start, openDuration, firstUpstreamFrameAt, firstDownstreamPayloadAt, frameCount, chunkCount, readErr)
					return
				}
				for _, chunk := range converter.FinalChunks() {
					if !send(chunk) {
						logKiroStreamTiming(req, len(upstreamBody), start, openDuration, firstUpstreamFrameAt, firstDownstreamPayloadAt, frameCount, chunkCount, ctx.Err())
						return
					}
				}
				logKiroStreamTiming(req, len(upstreamBody), start, openDuration, firstUpstreamFrameAt, firstDownstreamPayloadAt, frameCount, chunkCount, nil)
				return
			}
		}
	}()
	headers := httpResp.Header.Clone()
	headers.Set("x-kiro-true-cache", "bypass")
	return &cliproxyexecutor.StreamResult{Headers: headers, Chunks: out}, nil
}

func nonBlockingInputCacheReport(ch <-chan *kiroprotocol.InputCacheReport, payload []byte) *kiroprotocol.InputCacheReport {
	select {
	case report := <-ch:
		return report
	default:
		rawInputTokens := kiroprotocol.EstimateAnthropicInputTokens(payload)
		return &kiroprotocol.InputCacheReport{
			RawInputTokens:               rawInputTokens,
			EstimatedBillableInputTokens: rawInputTokens,
			PrefixCacheState:             "pending",
			ToolResultCacheState:         "pending",
		}
	}
}

func logKiroStreamTiming(req cliproxyexecutor.Request, bodyBytes int, start time.Time, openDuration time.Duration, firstUpstreamFrameAt, firstDownstreamPayloadAt time.Time, frameCount, chunkCount int, err error) {
	total := time.Since(start)
	if total < 2*time.Second && openDuration < time.Second && err == nil {
		return
	}
	fields := log.Fields{
		"model":           req.Model,
		"body_bytes":      bodyBytes,
		"upstream_open":   openDuration.String(),
		"total":           total.String(),
		"upstream_frames": frameCount,
		"sse_chunks":      chunkCount,
	}
	if !firstUpstreamFrameAt.IsZero() {
		fields["first_upstream_frame"] = firstUpstreamFrameAt.Sub(start).String()
	}
	if !firstDownstreamPayloadAt.IsZero() {
		fields["first_downstream_payload"] = firstDownstreamPayloadAt.Sub(start).String()
	}
	if err != nil {
		fields["error"] = err.Error()
		log.WithFields(fields).Warn("kiro stream timing")
		return
	}
	log.WithFields(fields).Info("kiro stream timing")
}

func (e *KiroExecutor) Refresh(ctx context.Context, auth *coreauth.Auth) (*coreauth.Auth, error) {
	if auth == nil {
		return nil, fmt.Errorf("kiro refresh: auth is nil")
	}
	creds := kiroauth.CredentialsFromAuth(auth, e.cfg)
	if creds.IsAPIKey() {
		return auth, nil
	}
	updatedCreds, err := kiroauth.RefreshSocialToken(ctx, http.DefaultClient, creds)
	if err != nil {
		return nil, err
	}
	updated := auth.Clone()
	if updated.Metadata == nil {
		updated.Metadata = map[string]any{}
	}
	updated.Metadata["access_token"] = updatedCreds.AccessToken
	updated.Metadata["refresh_token"] = updatedCreds.RefreshToken
	updated.Metadata["profile_arn"] = updatedCreds.ProfileARN
	if !updatedCreds.ExpiresAt.IsZero() {
		updated.Metadata["expires_at"] = updatedCreds.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return updated, nil
}

func (e *KiroExecutor) CountTokens(ctx context.Context, auth *coreauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	inputTokens := kiroprotocol.EstimateAnthropicInputTokens(req.Payload)
	payload, _ := json.Marshal(map[string]any{"input_tokens": inputTokens})
	return cliproxyexecutor.Response{Payload: payload, Headers: http.Header{}}, nil
}

func (e *KiroExecutor) executeUpstream(ctx context.Context, auth *coreauth.Auth, creds kiroauth.Credentials, body []byte, model string, toolNameMap map[string]string, thinkingEnabled bool) (cliproxyexecutor.Response, error) {
	httpResp, err := e.openUpstream(ctx, auth, creds, body)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	defer httpResp.Body.Close()
	data, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return cliproxyexecutor.Response{}, statusErr{code: httpResp.StatusCode, msg: string(data)}
	}
	converted, wasEventStream, err := kiroprotocol.ConvertKiroUpstreamResponse(data, model, toolNameMap, thinkingEnabled)
	if err != nil {
		return cliproxyexecutor.Response{}, err
	}
	if wasEventStream {
		data = converted
	}
	return cliproxyexecutor.Response{Payload: data, Headers: httpResp.Header.Clone()}, nil
}

func (e *KiroExecutor) openUpstream(ctx context.Context, auth *coreauth.Auth, creds kiroauth.Credentials, body []byte) (*http.Response, error) {
	url := strings.TrimRight(attr(auth, "api_base_url"), "/")
	if url == "" {
		url = fmt.Sprintf("https://q.%s.amazonaws.com", creds.APIRegion)
	}
	url += "/generateAssistantResponse"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	applyKiroHeaders(httpReq, creds)
	if err := e.PrepareRequest(httpReq, auth); err != nil {
		return nil, err
	}
	httpResp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	return httpResp, nil
}

func applyKiroHeaders(req *http.Request, creds kiroauth.Credentials) {
	req.Header.Set("content-type", "application/json")
	req.Header.Set("Connection", "close")
	req.Header.Set("x-amzn-codewhisperer-optout", "true")
	req.Header.Set("x-amzn-kiro-agent-mode", "vibe")
	req.Header.Set("x-amz-user-agent", fmt.Sprintf("aws-sdk-js/1.0.34 KiroIDE-%s-%s", creds.Version, creds.MachineID))
	req.Header.Set("user-agent", fmt.Sprintf("aws-sdk-js/1.0.34 ua/2.1 os/linux lang/js md/nodejs#22 api/codewhispererstreaming#1.0.34 m/E KiroIDE-%s-%s", creds.Version, creds.MachineID))
	req.Header.Set("amz-sdk-invocation-id", time.Now().UTC().Format("20060102150405.000000000"))
	req.Header.Set("amz-sdk-request", "attempt=1; max=3")
}

func responseModel(req cliproxyexecutor.Request, converted kiroprotocol.ConvertResult) string {
	if strings.TrimSpace(req.Model) != "" {
		return req.Model
	}
	return converted.Request.ConversationState.CurrentMessage.UserInputMessage.ModelID
}

func requestedModelWantsThinking(opts cliproxyexecutor.Options, fallback string) bool {
	model := strings.TrimSpace(fallback)
	if opts.Metadata != nil {
		switch raw := opts.Metadata[cliproxyexecutor.RequestedModelMetadataKey].(type) {
		case string:
			if strings.TrimSpace(raw) != "" {
				model = raw
			}
		case []byte:
			if strings.TrimSpace(string(raw)) != "" {
				model = string(raw)
			}
		}
	}
	return strings.Contains(strings.ToLower(model), "thinking")
}

func (e *KiroExecutor) trueCache(auth *coreauth.Auth) *kiroprotocol.TrueCache {
	if attr(auth, "true_cache_enabled") == "false" {
		return nil
	}
	if e.cfg != nil && e.cfg.Kiro.Cache.TrueCacheEnabled != nil && !*e.cfg.Kiro.Cache.TrueCacheEnabled {
		return nil
	}
	authDir := "."
	if e.cfg != nil && strings.TrimSpace(e.cfg.AuthDir) != "" {
		authDir = e.cfg.AuthDir
	}
	ttl := 5 * time.Minute
	if e.cfg != nil {
		if parsed, err := time.ParseDuration(e.cfg.Kiro.Cache.TrueCacheTTL); err == nil && parsed > 0 {
			ttl = parsed
		}
	}
	if parsed, err := time.ParseDuration(attr(auth, "true_cache_ttl")); err == nil && parsed > 0 {
		ttl = parsed
	}
	maxBytes := 10 * 1024 * 1024
	if e.cfg != nil && e.cfg.Kiro.Cache.TrueCacheMaxResponseBytes > 0 {
		maxBytes = e.cfg.Kiro.Cache.TrueCacheMaxResponseBytes
	}
	return kiroprotocol.NewTrueCache(kiroCacheRoot(authDir), ttl, maxBytes)
}

func (e *KiroExecutor) inputCacheReport(payload []byte) *kiroprotocol.InputCacheReport {
	if e.cfg != nil && e.cfg.Kiro.Cache.InputCacheEnabled != nil && !*e.cfg.Kiro.Cache.InputCacheEnabled {
		return nil
	}
	authDir := "."
	shortTTL := 5 * time.Minute
	longTTL := time.Hour
	if e.cfg != nil {
		if strings.TrimSpace(e.cfg.AuthDir) != "" {
			authDir = e.cfg.AuthDir
		}
		if parsed, err := time.ParseDuration(e.cfg.Kiro.Cache.InputCacheShortTTL); err == nil && parsed > 0 {
			shortTTL = parsed
		}
		if parsed, err := time.ParseDuration(e.cfg.Kiro.Cache.InputCacheLongTTL); err == nil && parsed > 0 {
			longTTL = parsed
		}
	}
	cache := kiroprotocol.NewInputCache(kiroCacheRoot(authDir), int64(shortTTL.Seconds()), int64(longTTL.Seconds()))
	rawInputTokens := kiroprotocol.EstimateAnthropicInputTokens(payload)
	report := cache.AnalyzeAndStoreAt(payload, rawInputTokens, time.Now().Unix())
	return &report
}

func kiroCacheRoot(authDir string) string {
	authDir = strings.TrimSpace(authDir)
	if authDir == "" || authDir == "." {
		return filepath.Join(".", "kiro-cache")
	}
	return filepath.Join(filepath.Dir(authDir), "kiro-cache")
}

func attr(auth *coreauth.Auth, key string) string {
	if auth == nil || auth.Attributes == nil {
		return ""
	}
	return strings.TrimSpace(auth.Attributes[key])
}

func cacheableAnthropicResponse(payload []byte) bool {
	var value map[string]any
	if err := json.Unmarshal(payload, &value); err != nil {
		return false
	}
	stop, _ := value["stop_reason"].(string)
	if stop != "end_turn" && stop != "tool_use" {
		return false
	}
	content, _ := value["content"].([]any)
	if len(content) == 0 {
		return false
	}
	for _, item := range content {
		block, _ := item.(map[string]any)
		if len(block) == 0 {
			continue
		}
		switch block["type"] {
		case "text":
			if text, _ := block["text"].(string); text != "" {
				return true
			}
		case "thinking":
			if thinking, _ := block["thinking"].(string); thinking != "" {
				return true
			}
		case "tool_use":
			if name, _ := block["name"].(string); name != "" {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func applyKiroInputCacheUsage(payload []byte, report *kiroprotocol.InputCacheReport) []byte {
	if report == nil || len(payload) == 0 {
		return payload
	}
	var value map[string]any
	if err := json.Unmarshal(payload, &value); err != nil {
		return payload
	}
	usage, _ := value["usage"].(map[string]any)
	if usage == nil {
		usage = map[string]any{}
		value["usage"] = usage
	}
	usage["input_tokens"] = report.EstimatedBillableInputTokens
	usage["cache_read_input_tokens"] = report.SavedInputTokens
	creation := report.RawInputTokens - report.SavedInputTokens
	if creation < 0 {
		creation = 0
	}
	usage["cache_creation_input_tokens"] = creation
	out, err := json.Marshal(value)
	if err != nil {
		return payload
	}
	return out
}

func inputUsageFromReport(report *kiroprotocol.InputCacheReport) map[string]int64 {
	if report == nil {
		return nil
	}
	creation := report.RawInputTokens - report.SavedInputTokens
	if creation < 0 {
		creation = 0
	}
	return map[string]int64{
		"input_tokens":                report.EstimatedBillableInputTokens,
		"cache_read_input_tokens":     report.SavedInputTokens,
		"cache_creation_input_tokens": creation,
	}
}
