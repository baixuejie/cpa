package executor

import (
	"context"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func TestKiroExecutorIdentifier(t *testing.T) {
	if got := NewKiroExecutor(&config.Config{}).Identifier(); got != "kiro" {
		t.Fatalf("Identifier() = %q, want kiro", got)
	}
}

func TestKiroExecutorPrepareRequestAPIKey(t *testing.T) {
	exec := NewKiroExecutor(&config.Config{})
	req, _ := http.NewRequest(http.MethodPost, "https://example.com", nil)
	auth := &coreauth.Auth{
		Provider:   "kiro",
		Attributes: map[string]string{"auth_method": "api_key"},
		Metadata:   map[string]any{"kiro_api_key": "ksk_test"},
	}

	if err := exec.PrepareRequest(req, auth); err != nil {
		t.Fatalf("PrepareRequest() error = %v", err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer ksk_test" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := req.Header.Get("tokentype"); got != "API_KEY" {
		t.Fatalf("tokentype = %q, want API_KEY", got)
	}
}

func TestKiroExecutorCountTokensUsesKiroEstimator(t *testing.T) {
	exec := NewKiroExecutor(&config.Config{})
	resp, err := exec.CountTokens(context.Background(), nil, cliproxyexecutor.Request{
		Payload: []byte(`{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}]}`),
	}, cliproxyexecutor.Options{})
	if err != nil {
		t.Fatalf("CountTokens() error = %v", err)
	}
	if got := string(resp.Payload); got != `{"input_tokens":1}` {
		t.Fatalf("CountTokens() payload = %s, want input_tokens 1", got)
	}
}

func TestKiroExecutorExecuteConvertsEventStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		_, _ = w.Write(testKiroExecutorEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`)))
		_, _ = w.Write(testKiroExecutorEventFrame(t, "assistantResponseEvent", []byte(`{"content":" world"}`)))
	}))
	defer server.Close()

	cfg := &config.Config{AuthDir: t.TempDir()}
	exec := NewKiroExecutor(cfg)
	auth := &coreauth.Auth{
		ID:       "kiro-eventstream-test",
		Provider: "kiro",
		Attributes: map[string]string{
			"auth_method":  "api_key",
			"api_region":   "us-east-1",
			"api_base_url": server.URL,
		},
		Metadata: map[string]any{"kiro_api_key": "ksk_test"},
	}
	req := cliproxyexecutor.Request{
		Model:   "claude-sonnet-4-20250514",
		Format:  sdktranslator.FromString("claude"),
		Payload: []byte(`{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hello"}]}`),
	}

	resp, err := exec.Execute(context.Background(), auth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FromString("claude")})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(string(resp.Payload), `"type":"message"`) || !strings.Contains(string(resp.Payload), "hello world") {
		t.Fatalf("payload was not converted to Anthropic message: %s", resp.Payload)
	}
}

func TestKiroExecutorExecuteStreamStreamsEventFrames(t *testing.T) {
	firstWritten := make(chan struct{})
	releaseSecond := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		_, _ = w.Write(testKiroExecutorEventFrame(t, "assistantResponseEvent", []byte(`{"content":"hello"}`)))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		close(firstWritten)
		<-releaseSecond
		_, _ = w.Write(testKiroExecutorEventFrame(t, "assistantResponseEvent", []byte(`{"content":" world"}`)))
	}))
	defer server.Close()

	cfg := &config.Config{AuthDir: t.TempDir()}
	exec := NewKiroExecutor(cfg)
	auth := &coreauth.Auth{
		ID:       "kiro-stream-test",
		Provider: "kiro",
		Attributes: map[string]string{
			"auth_method":  "api_key",
			"api_region":   "us-east-1",
			"api_base_url": server.URL,
		},
		Metadata: map[string]any{"kiro_api_key": "ksk_test"},
	}
	req := cliproxyexecutor.Request{
		Model:   "claude-sonnet-4-20250514",
		Format:  sdktranslator.FromString("claude"),
		Payload: []byte(`{"model":"claude-sonnet-4-20250514","stream":true,"messages":[{"role":"user","content":"hello"}]}`),
	}

	result, err := exec.ExecuteStream(context.Background(), auth, req, cliproxyexecutor.Options{SourceFormat: sdktranslator.FromString("claude"), Stream: true})
	if err != nil {
		t.Fatalf("ExecuteStream() error = %v", err)
	}
	<-firstWritten
	var firstPayload string
	deadline := time.After(2 * time.Second)
	for !strings.Contains(firstPayload, "hello") {
		select {
		case chunk := <-result.Chunks:
			if chunk.Err != nil {
				t.Fatalf("stream chunk error = %v", chunk.Err)
			}
			firstPayload += string(chunk.Payload)
		case <-deadline:
			t.Fatalf("timed out waiting for first streamed payload, got %s", firstPayload)
		}
	}
	if strings.Contains(firstPayload, "world") {
		t.Fatalf("stream returned second payload before upstream released it: %s", firstPayload)
	}
	close(releaseSecond)
	var rest string
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			t.Fatalf("stream chunk error = %v", chunk.Err)
		}
		rest += string(chunk.Payload)
	}
	if !strings.Contains(rest, "world") {
		t.Fatalf("stream missing second payload: first=%s rest=%s", firstPayload, rest)
	}
}

func testKiroExecutorEventFrame(t *testing.T, eventType string, payload []byte) []byte {
	t.Helper()
	headers := append(testKiroExecutorStringHeader(":message-type", "event"), testKiroExecutorStringHeader(":event-type", eventType)...)
	totalLength := 12 + len(headers) + len(payload) + 4
	frame := make([]byte, totalLength)
	binary.BigEndian.PutUint32(frame[0:4], uint32(totalLength))
	binary.BigEndian.PutUint32(frame[4:8], uint32(len(headers)))
	binary.BigEndian.PutUint32(frame[8:12], crc32.ChecksumIEEE(frame[:8]))
	copy(frame[12:], headers)
	copy(frame[12+len(headers):], payload)
	binary.BigEndian.PutUint32(frame[totalLength-4:], crc32.ChecksumIEEE(frame[:totalLength-4]))
	return frame
}

func testKiroExecutorStringHeader(name, value string) []byte {
	out := []byte{byte(len(name))}
	out = append(out, []byte(name)...)
	out = append(out, 7)
	valueBytes := []byte(value)
	length := make([]byte, 2)
	binary.BigEndian.PutUint16(length, uint16(len(valueBytes)))
	out = append(out, length...)
	out = append(out, valueBytes...)
	return out
}

func TestKiroExecutorExecuteUsesUpstreamAndCache(t *testing.T) {
	var calls int
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "conversationState") {
			t.Fatalf("upstream body missing conversationState: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_test","type":"message","role":"assistant","model":"claude-sonnet-4.5","content":[{"type":"text","text":"cached hello"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2}}`))
	}))
	defer server.Close()

	cfg := &config.Config{AuthDir: t.TempDir()}
	exec := NewKiroExecutor(cfg)
	auth := &coreauth.Auth{
		ID:       "kiro-test",
		Provider: "kiro",
		Attributes: map[string]string{
			"auth_method":     "api_key",
			"api_region":      "us-east-1",
			"api_base_url":    server.URL,
			"true_cache_ttl":  "1h",
			"input_cache_ttl": "5m",
			"kiro_version":    "0.11.107",
			"machine_id":      "machine-test",
		},
		Metadata: map[string]any{"kiro_api_key": "ksk_test"},
	}
	req := cliproxyexecutor.Request{
		Model:   "claude-sonnet-4-20250514",
		Format:  sdktranslator.FromString("claude"),
		Payload: []byte(`{"model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hello"}]}`),
	}
	opts := cliproxyexecutor.Options{SourceFormat: sdktranslator.FromString("claude")}

	first, err := exec.Execute(context.Background(), auth, req, opts)
	if err != nil {
		t.Fatalf("first Execute() error = %v", err)
	}
	second, err := exec.Execute(context.Background(), auth, req, opts)
	if err != nil {
		t.Fatalf("second Execute() error = %v", err)
	}

	if calls != 1 {
		t.Fatalf("upstream calls = %d, want 1 due to true-cache hit", calls)
	}
	if gotAuth != "Bearer ksk_test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if !strings.Contains(string(first.Payload), "cached hello") || !strings.Contains(string(second.Payload), "cached hello") {
		t.Fatalf("responses missing expected content: first=%s second=%s", first.Payload, second.Payload)
	}
	if second.Headers.Get("x-kiro-true-cache") != "hit" {
		t.Fatalf("second cache header = %q, want hit", second.Headers.Get("x-kiro-true-cache"))
	}
}

func TestKiroCacheRootIsOutsideAuthDir(t *testing.T) {
	authDir := filepath.Join(t.TempDir(), "auths")
	got := kiroCacheRoot(authDir)
	want := filepath.Join(filepath.Dir(authDir), "kiro-cache")
	if got != want {
		t.Fatalf("kiroCacheRoot() = %q, want %q", got, want)
	}
	if strings.HasPrefix(got, authDir+string(filepath.Separator)) {
		t.Fatalf("kiro cache root %q must not be inside auth dir %q", got, authDir)
	}
}
