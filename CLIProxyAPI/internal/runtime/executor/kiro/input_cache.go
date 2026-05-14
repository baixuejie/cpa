package kiro

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	maxInputCacheSavingsRatio = 0.90
	minInputCacheSegmentBytes = 64
)

type InputCache struct {
	root         string
	shortTTLSecs int64
	longTTLSecs  int64
}

type InputCacheReport struct {
	RawInputTokens               int64   `json:"rawInputTokens"`
	EstimatedBillableInputTokens int64   `json:"estimatedBillableInputTokens"`
	SavedInputTokens             int64   `json:"savedInputTokens"`
	InputCacheHitRate            float64 `json:"inputCacheHitRate"`
	PrefixCacheState             string  `json:"prefixCacheState"`
	ToolResultCacheState         string  `json:"toolResultCacheState"`
	InputCacheTTLSecs            int64   `json:"inputCacheTtlSecs,omitempty"`
}

type inputSegment struct {
	Key           string
	Kind          string
	TTL           int64
	TokenEstimate int64
	ShouldStore   bool
}

type inputSegmentEntry struct {
	CachedAt      int64  `json:"cached_at"`
	TTL           int64  `json:"ttl_secs"`
	TokenEstimate int64  `json:"token_estimate"`
	Kind          string `json:"kind"`
}

func NewInputCache(root string, shortTTLSecs, longTTLSecs int64) *InputCache {
	return &InputCache{root: root, shortTTLSecs: shortTTLSecs, longTTLSecs: longTTLSecs}
}

func (c *InputCache) AnalyzeAndStoreAt(rawRequest []byte, rawInputTokens int64, nowSecs int64) InputCacheReport {
	if rawInputTokens <= 0 {
		return inputCacheBypass(0)
	}
	segments := c.extractSegments(rawRequest)
	if len(segments) == 0 {
		return inputCacheBypass(rawInputTokens)
	}
	var saved int64
	var prefixSaw, prefixHit, prefixStored bool
	var toolSaw, toolHit, toolStored bool
	var observedTTL int64
	for _, segment := range segments {
		if segment.TTL > observedTTL {
			observedTTL = segment.TTL
		}
		hit := c.segmentFresh(segment, nowSecs)
		switch segment.Kind {
		case "prefix", "message-prefix":
			prefixSaw = true
			prefixHit = prefixHit || hit
			prefixStored = prefixStored || (!hit && segment.ShouldStore)
			if hit {
				saved += segment.TokenEstimate
			}
		case "tool-result":
			toolSaw = true
			toolHit = toolHit || hit
			toolStored = toolStored || (!hit && segment.ShouldStore)
			if hit {
				saved += segment.TokenEstimate
			}
		}
	}
	for _, segment := range segments {
		if segment.ShouldStore {
			_ = c.storeSegment(segment, nowSecs)
		}
	}
	maxSavings := int64(float64(rawInputTokens) * maxInputCacheSavingsRatio)
	if saved > maxSavings {
		saved = maxSavings
	}
	if saved < 0 {
		saved = 0
	}
	return InputCacheReport{
		RawInputTokens:               rawInputTokens,
		EstimatedBillableInputTokens: rawInputTokens - saved,
		SavedInputTokens:             saved,
		InputCacheHitRate:            float64(saved) / float64(rawInputTokens),
		PrefixCacheState:             cacheState(prefixSaw, prefixHit, prefixStored),
		ToolResultCacheState:         cacheState(toolSaw, toolHit, toolStored),
		InputCacheTTLSecs:            observedTTL,
	}
}

func inputCacheBypass(rawInputTokens int64) InputCacheReport {
	return InputCacheReport{
		RawInputTokens:               rawInputTokens,
		EstimatedBillableInputTokens: rawInputTokens,
		PrefixCacheState:             "bypass",
		ToolResultCacheState:         "bypass",
	}
}

func (c *InputCache) extractSegments(raw []byte) []inputSegment {
	var req map[string]any
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil
	}
	var segments []inputSegment
	if system, ok := req["system"]; ok {
		segments = appendSegment(segments, "prefix", c.longTTLSecs, system, true)
	}
	if tools, ok := req["tools"]; ok {
		segments = appendSegment(segments, "prefix", c.longTTLSecs, tools, true)
	}
	if messages, ok := req["messages"].([]any); ok && len(messages) > 0 {
		segments = appendSegment(segments, "message-prefix", c.shortTTLSecs, messages, true)
		for i := 1; i < len(messages); i++ {
			segments = appendSegment(segments, "message-prefix", c.shortTTLSecs, messages[:i], false)
		}
		for _, msg := range messages {
			collectToolResultSegments(msg, func(v any) {
				segments = appendSegment(segments, "tool-result", c.shortTTLSecs, v, true)
			})
		}
	}
	return segments
}

func appendSegment(segments []inputSegment, kind string, ttl int64, value any, shouldStore bool) []inputSegment {
	canonical, err := json.Marshal(value)
	if err != nil || len(canonical) < minInputCacheSegmentBytes {
		return segments
	}
	sum := sha256.Sum256(append([]byte(kind+"\x00"), canonical...))
	return append(segments, inputSegment{
		Key:           hex.EncodeToString(sum[:]),
		Kind:          kind,
		TTL:           ttl,
		TokenEstimate: int64((len(canonical) + 3) / 4),
		ShouldStore:   shouldStore,
	})
}

func collectToolResultSegments(value any, visit func(any)) {
	obj, ok := value.(map[string]any)
	if !ok {
		return
	}
	blocks, ok := obj["content"].([]any)
	if !ok {
		return
	}
	for _, block := range blocks {
		if blockObj, ok := block.(map[string]any); ok && blockObj["type"] == "tool_result" {
			visit(blockObj)
		}
	}
}

func (c *InputCache) segmentFresh(segment inputSegment, nowSecs int64) bool {
	data, err := os.ReadFile(c.segmentPath(segment.Key))
	if err != nil {
		return false
	}
	var entry inputSegmentEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return false
	}
	ttl := entry.TTL
	if segment.TTL < ttl {
		ttl = segment.TTL
	}
	return nowSecs-entry.CachedAt < ttl
}

func (c *InputCache) storeSegment(segment inputSegment, nowSecs int64) error {
	entry := inputSegmentEntry{
		CachedAt:      nowSecs,
		TTL:           segment.TTL,
		TokenEstimate: segment.TokenEstimate,
		Kind:          segment.Kind,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	path := c.segmentPath(segment.Key)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (c *InputCache) segmentPath(key string) string {
	fanout := "xx"
	if len(key) >= 2 {
		fanout = key[:2]
	}
	return filepath.Join(c.root, "input-segments", fanout, key+".json")
}

func cacheState(saw, hit, stored bool) string {
	switch {
	case !saw:
		return "bypass"
	case hit && stored:
		return "partial-hit"
	case hit:
		return "hit"
	case stored:
		return "miss-stored"
	default:
		return "miss"
	}
}
