package kiro

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

type TrueCache struct {
	root             string
	ttl              time.Duration
	maxResponseBytes int
}

type cachedResponse struct {
	CachedAt int64           `json:"cached_at"`
	Value    json.RawMessage `json:"value"`
}

func NewTrueCache(root string, ttl time.Duration, maxResponseBytes int) *TrueCache {
	return &TrueCache{root: root, ttl: ttl, maxResponseBytes: maxResponseBytes}
}

func TrueCacheKey(body []byte) (string, error) {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return "", err
	}
	normalizer := &toolUseIDNormalizer{ids: map[string]string{}}
	normalized := normalizer.normalize(value, "")
	if obj, ok := normalized.(map[string]any); ok {
		if state, ok := obj["conversationState"].(map[string]any); ok {
			delete(state, "conversationId")
			delete(state, "agentContinuationId")
		}
	}
	canonical, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func TrueCacheEligible(rawAnthropicRequest []byte) bool {
	var value map[string]any
	if err := json.Unmarshal(rawAnthropicRequest, &value); err != nil {
		return false
	}
	choice, ok := value["tool_choice"]
	if !ok || choice == nil {
		return true
	}
	if s, ok := choice.(string); ok {
		return s == "auto" || s == "none"
	}
	if obj, ok := choice.(map[string]any); ok {
		t, _ := obj["type"].(string)
		return t == "auto" || t == "none"
	}
	return false
}

func (c *TrueCache) Get(key string) (json.RawMessage, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	path := c.path(key)
	info, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	if c.maxResponseBytes > 0 && info.Size() > int64(c.maxResponseBytes) {
		_ = os.Remove(path)
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var cached cachedResponse
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil, false
	}
	if c.ttl > 0 && time.Since(time.Unix(cached.CachedAt, 0)) >= c.ttl {
		_ = os.Remove(path)
		return nil, false
	}
	return cached.Value, true
}

func (c *TrueCache) Put(key string, value json.RawMessage) error {
	if c == nil || key == "" || len(value) == 0 {
		return nil
	}
	cached := cachedResponse{CachedAt: time.Now().Unix(), Value: append(json.RawMessage(nil), value...)}
	data, err := json.Marshal(cached)
	if err != nil {
		return err
	}
	if c.maxResponseBytes > 0 && len(data) > c.maxResponseBytes {
		return nil
	}
	path := c.path(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (c *TrueCache) path(key string) string {
	fanout := "xx"
	if len(key) >= 2 {
		fanout = key[:2]
	}
	return filepath.Join(c.root, "responses", fanout, key+".json")
}

func RefreshCachedAnthropicIDs(data []byte) []byte {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return data
	}
	refreshed := refreshAnthropicIDs(value)
	out, err := json.Marshal(refreshed)
	if err != nil {
		return data
	}
	return out
}

func refreshAnthropicIDs(value any) any {
	switch typed := value.(type) {
	case []any:
		for i := range typed {
			typed[i] = refreshAnthropicIDs(typed[i])
		}
	case map[string]any:
		if id, ok := typed["id"].(string); ok {
			if strings.HasPrefix(id, "msg_") {
				typed["id"] = "msg_" + uuid.NewString()
			}
			if strings.HasPrefix(id, "toolu") || strings.HasPrefix(id, "tooluse_") {
				typed["id"] = "tooluse_" + uuid.NewString()
			}
		}
		for k, v := range typed {
			typed[k] = refreshAnthropicIDs(v)
		}
	}
	return value
}

type toolUseIDNormalizer struct {
	ids map[string]string
}

func (n *toolUseIDNormalizer) normalize(value any, key string) any {
	switch typed := value.(type) {
	case []any:
		for i := range typed {
			typed[i] = n.normalize(typed[i], "")
		}
		return typed
	case map[string]any:
		isToolUse := typed["type"] == "tool_use"
		for k, v := range typed {
			if k == "toolUseId" || k == "tool_use_id" || (isToolUse && k == "id") {
				if s, ok := v.(string); ok {
					typed[k] = n.normalizedID(s)
					continue
				}
			}
			typed[k] = n.normalize(v, k)
		}
		return typed
	default:
		return typed
	}
}

func (n *toolUseIDNormalizer) normalizedID(id string) string {
	if got, ok := n.ids[id]; ok {
		return got
	}
	next := "tooluse_" + hex.EncodeToString([]byte{byte(len(n.ids) + 1)})
	n.ids[id] = next
	return next
}
