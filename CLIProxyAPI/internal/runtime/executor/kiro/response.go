package kiro

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

type anthropicResponse struct {
	ID           string           `json:"id"`
	Type         string           `json:"type"`
	Role         string           `json:"role"`
	Model        string           `json:"model"`
	Content      []map[string]any `json:"content"`
	StopReason   string           `json:"stop_reason"`
	StopSequence any              `json:"stop_sequence"`
	Usage        map[string]int64 `json:"usage"`
}

type kiroToolAccumulator struct {
	Name     string
	ID       string
	Input    strings.Builder
	Complete bool
}

type SSEConverter struct {
	Model           string
	ToolNameMap     map[string]string
	ThinkingEnabled bool
	id              string
	nextIndex       int
	textIndex       int
	thinkingIndex   int
	inText          bool
	inThinking      bool
	thinkingDone    bool
	thinkingBuffer  string
	outputTokens    int64
	toolAcc         map[string]*kiroToolAccumulator
	toolOrder       []string
	hasToolUse      bool
	started         bool
	inputUsage      map[string]int64
}

func NewSSEConverter(model string, toolNameMap map[string]string, thinkingEnabled bool) *SSEConverter {
	return &SSEConverter{
		Model:           model,
		ToolNameMap:     toolNameMap,
		ThinkingEnabled: thinkingEnabled,
		id:              "msg_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		textIndex:       -1,
		thinkingIndex:   -1,
		toolAcc:         make(map[string]*kiroToolAccumulator),
	}
}

func (c *SSEConverter) SetInputUsage(usage map[string]int64) {
	c.inputUsage = usage
}

func (c *SSEConverter) InitialChunks() [][]byte {
	if c.started {
		return nil
	}
	c.started = true
	usage := map[string]int64{"input_tokens": 0, "output_tokens": 0}
	for key, value := range c.inputUsage {
		usage[key] = value
	}
	if _, ok := usage["output_tokens"]; !ok {
		usage["output_tokens"] = 0
	}
	return [][]byte{sseChunk("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id": c.id, "type": "message", "role": "assistant", "model": c.Model,
			"content": []any{}, "stop_reason": nil, "stop_sequence": nil,
			"usage": usage,
		},
	})}
}

func (c *SSEConverter) ProcessFrame(frame EventFrame) ([][]byte, error) {
	if frame.MessageType() == "exception" {
		return nil, fmt.Errorf("kiro upstream exception: %s", strings.TrimSpace(string(frame.Payload)))
	}
	switch frame.EventType() {
	case "assistantResponseEvent":
		var event struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(frame.Payload, &event); err != nil {
			return nil, err
		}
		return c.processText(event.Content), nil
	case "toolUseEvent":
		var event struct {
			Name      string `json:"name"`
			ToolUseID string `json:"toolUseId"`
			Input     string `json:"input"`
			Stop      bool   `json:"stop"`
		}
		if err := json.Unmarshal(frame.Payload, &event); err != nil {
			return nil, err
		}
		return c.processToolUse(event), nil
	default:
		return nil, nil
	}
}

func (c *SSEConverter) FinalChunks() [][]byte {
	chunks := c.flushThinkingAtEnd()
	chunks = append(chunks, c.closeOpenTextOrThinking()...)
	stopReason := "end_turn"
	if c.hasToolUse {
		stopReason = "tool_use"
	}
	chunks = append(chunks, sseChunk("message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   stopReason,
			"stop_sequence": nil,
		},
		"usage": map[string]int64{"output_tokens": c.outputTokens},
	}))
	chunks = append(chunks, sseChunk("message_stop", map[string]any{"type": "message_stop"}))
	return chunks
}

func (c *SSEConverter) processText(text string) [][]byte {
	if text == "" {
		return nil
	}
	c.outputTokens += estimateTokens(text)
	if c.ThinkingEnabled || c.thinkingBuffer != "" || c.inThinking || !c.thinkingDone {
		return c.processThinkingText(text)
	}
	return c.emitTextDelta(text)
}

func (c *SSEConverter) processThinkingText(text string) [][]byte {
	c.thinkingBuffer += text
	var chunks [][]byte
	for {
		if !c.inThinking && !c.thinkingDone {
			start := strings.Index(c.thinkingBuffer, "<thinking>")
			if start < 0 {
				keep := len("<thinking>") - 1
				if !c.ThinkingEnabled && !isThinkingTagPrefix(c.thinkingBuffer) {
					safe := c.thinkingBuffer
					c.thinkingBuffer = ""
					if safe != "" {
						chunks = append(chunks, c.emitTextDelta(safe)...)
					}
					break
				}
				if len(c.thinkingBuffer) > keep {
					safe := c.thinkingBuffer[:len(c.thinkingBuffer)-keep]
					if strings.TrimSpace(safe) != "" {
						chunks = append(chunks, c.emitTextDelta(safe)...)
					}
					c.thinkingBuffer = c.thinkingBuffer[len(c.thinkingBuffer)-keep:]
				}
				break
			}
			before := c.thinkingBuffer[:start]
			if strings.TrimSpace(before) != "" {
				chunks = append(chunks, c.emitTextDelta(before)...)
			}
			c.thinkingBuffer = c.thinkingBuffer[start+len("<thinking>"):]
			if strings.HasPrefix(c.thinkingBuffer, "\n") {
				c.thinkingBuffer = c.thinkingBuffer[1:]
			}
			c.inThinking = true
			if c.ThinkingEnabled {
				c.thinkingIndex = c.nextBlockIndex()
				chunks = append(chunks, sseChunk("content_block_start", map[string]any{
					"type": "content_block_start", "index": c.thinkingIndex,
					"content_block": map[string]any{"type": "thinking", "thinking": ""},
				}))
			}
			continue
		}
		if c.inThinking {
			end, tagLen := thinkingEndIndex(c.thinkingBuffer)
			if end < 0 {
				keep := len("</thinking>\n\n") - 1
				if len(c.thinkingBuffer) > keep {
					safe := c.thinkingBuffer[:len(c.thinkingBuffer)-keep]
					if c.ThinkingEnabled && safe != "" {
						chunks = append(chunks, c.emitThinkingDelta(safe))
					}
					c.thinkingBuffer = c.thinkingBuffer[len(c.thinkingBuffer)-keep:]
				}
				break
			}
			if c.ThinkingEnabled {
				if thinking := c.thinkingBuffer[:end]; thinking != "" {
					chunks = append(chunks, c.emitThinkingDelta(thinking))
				}
				chunks = append(chunks, c.emitThinkingDelta(""))
				chunks = append(chunks, sseChunk("content_block_stop", map[string]any{"type": "content_block_stop", "index": c.thinkingIndex}))
			}
			c.inThinking = false
			c.thinkingDone = true
			c.thinkingIndex = -1
			c.thinkingBuffer = strings.TrimLeft(c.thinkingBuffer[end+tagLen:], " \t\r\n")
			continue
		}
		if c.thinkingDone {
			if c.thinkingBuffer != "" {
				chunks = append(chunks, c.emitTextDelta(c.thinkingBuffer)...)
				c.thinkingBuffer = ""
			}
			break
		}
		break
	}
	return chunks
}

func (c *SSEConverter) processToolUse(event struct {
	Name      string `json:"name"`
	ToolUseID string `json:"toolUseId"`
	Input     string `json:"input"`
	Stop      bool   `json:"stop"`
}) [][]byte {
	if event.ToolUseID == "" {
		event.ToolUseID = "toolu_" + uuid.NewString()
	}
	acc := c.toolAcc[event.ToolUseID]
	if acc == nil {
		acc = &kiroToolAccumulator{Name: originalToolName(event.Name, c.ToolNameMap), ID: event.ToolUseID}
		c.toolAcc[event.ToolUseID] = acc
		c.toolOrder = append(c.toolOrder, event.ToolUseID)
	}
	if event.Name != "" {
		acc.Name = originalToolName(event.Name, c.ToolNameMap)
	}
	acc.Input.WriteString(event.Input)
	if !event.Stop {
		return nil
	}
	acc.Complete = true
	c.hasToolUse = true
	chunks := c.flushThinkingBeforeTool()
	chunks = append(chunks, c.closeOpenTextOrThinking()...)
	index := c.nextBlockIndex()
	input := parseToolInput(acc.Input.String())
	chunks = append(chunks, sseChunk("content_block_start", map[string]any{
		"type": "content_block_start", "index": index,
		"content_block": map[string]any{"type": "tool_use", "id": acc.ID, "name": acc.Name, "input": map[string]any{}},
	}))
	inputJSON, _ := json.Marshal(input)
	if string(inputJSON) != "{}" {
		chunks = append(chunks, sseChunk("content_block_delta", map[string]any{
			"type": "content_block_delta", "index": index,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": string(inputJSON)},
		}))
	}
	chunks = append(chunks, sseChunk("content_block_stop", map[string]any{"type": "content_block_stop", "index": index}))
	return chunks
}

func (c *SSEConverter) emitTextDelta(text string) [][]byte {
	if text == "" {
		return nil
	}
	var chunks [][]byte
	if !c.inText {
		c.textIndex = c.nextBlockIndex()
		c.inText = true
		chunks = append(chunks, sseChunk("content_block_start", map[string]any{
			"type": "content_block_start", "index": c.textIndex,
			"content_block": map[string]any{"type": "text", "text": ""},
		}))
	}
	chunks = append(chunks, sseChunk("content_block_delta", map[string]any{
		"type": "content_block_delta", "index": c.textIndex,
		"delta": map[string]any{"type": "text_delta", "text": text},
	}))
	return chunks
}

func (c *SSEConverter) emitThinkingDelta(thinking string) []byte {
	return sseChunk("content_block_delta", map[string]any{
		"type": "content_block_delta", "index": c.thinkingIndex,
		"delta": map[string]any{"type": "thinking_delta", "thinking": thinking},
	})
}

func (c *SSEConverter) closeOpenTextOrThinking() [][]byte {
	var chunks [][]byte
	if c.inThinking && c.thinkingIndex >= 0 {
		chunks = append(chunks, c.emitThinkingDelta(""))
		chunks = append(chunks, sseChunk("content_block_stop", map[string]any{"type": "content_block_stop", "index": c.thinkingIndex}))
		c.inThinking = false
		c.thinkingIndex = -1
		c.thinkingDone = true
	}
	if c.inText && c.textIndex >= 0 {
		chunks = append(chunks, sseChunk("content_block_stop", map[string]any{"type": "content_block_stop", "index": c.textIndex}))
		c.inText = false
		c.textIndex = -1
	}
	return chunks
}

func (c *SSEConverter) flushThinkingBeforeTool() [][]byte {
	if !c.ThinkingEnabled || c.thinkingBuffer == "" {
		return nil
	}
	if c.inThinking {
		if end := strings.Index(c.thinkingBuffer, "</thinking>"); end >= 0 {
			var chunks [][]byte
			if c.ThinkingEnabled {
				if thinking := c.thinkingBuffer[:end]; thinking != "" {
					chunks = append(chunks, c.emitThinkingDelta(thinking))
				}
			}
			c.thinkingBuffer = strings.TrimLeft(c.thinkingBuffer[end+len("</thinking>"):], " \t\r\n")
			return chunks
		}
		return nil
	}
	if !c.thinkingDone {
		buffered := c.thinkingBuffer
		c.thinkingBuffer = ""
		if strings.TrimSpace(buffered) != "" {
			return c.emitTextDelta(buffered)
		}
	}
	return nil
}

func (c *SSEConverter) flushThinkingAtEnd() [][]byte {
	if c.thinkingBuffer == "" {
		return nil
	}
	if c.inThinking {
		if end := strings.Index(c.thinkingBuffer, "</thinking>"); end >= 0 {
			var chunks [][]byte
			if c.ThinkingEnabled {
				if thinking := c.thinkingBuffer[:end]; thinking != "" {
					chunks = append(chunks, c.emitThinkingDelta(thinking))
				}
			}
			c.thinkingBuffer = strings.TrimLeft(c.thinkingBuffer[end+len("</thinking>"):], " \t\r\n")
			c.inThinking = false
			c.thinkingDone = true
			chunks = append(chunks, c.closeOpenTextOrThinking()...)
			if c.thinkingBuffer != "" {
				chunks = append(chunks, c.emitTextDelta(c.thinkingBuffer)...)
				c.thinkingBuffer = ""
			}
			return chunks
		}
		if c.ThinkingEnabled {
			chunks := [][]byte{c.emitThinkingDelta(c.thinkingBuffer)}
			c.thinkingBuffer = ""
			return chunks
		}
		c.thinkingBuffer = ""
		return nil
	}
	buffered := c.thinkingBuffer
	c.thinkingBuffer = ""
	if strings.TrimSpace(buffered) == "" {
		return nil
	}
	return c.emitTextDelta(buffered)
}

func (c *SSEConverter) nextBlockIndex() int {
	idx := c.nextIndex
	c.nextIndex++
	return idx
}

func thinkingEndIndex(text string) (int, int) {
	if idx := strings.Index(text, "</thinking>\n\n"); idx >= 0 {
		return idx, len("</thinking>\n\n")
	}
	if idx := strings.Index(text, "</thinking>"); idx >= 0 {
		return idx, len("</thinking>")
	}
	return -1, 0
}

func isThinkingTagPrefix(text string) bool {
	if text == "" {
		return false
	}
	tag := "<thinking>"
	if len(text) > len(tag) {
		text = text[len(text)-len(tag)+1:]
	}
	return strings.HasPrefix(tag, text)
}

func ConvertKiroUpstreamResponse(data []byte, model string, toolNameMap map[string]string, thinkingEnabled bool) ([]byte, bool, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return data, false, nil
	}
	if json.Valid(trimmed) && !LooksLikeEventStream(trimmed) {
		return data, false, nil
	}
	if !LooksLikeEventStream(trimmed) {
		return data, false, nil
	}
	frames, err := DecodeEventStream(trimmed)
	if err != nil {
		return nil, true, err
	}
	payload, err := FramesToAnthropicMessage(frames, model, toolNameMap, thinkingEnabled)
	return payload, true, err
}

func FramesToAnthropicMessage(frames []EventFrame, model string, toolNameMap map[string]string, thinkingEnabled bool) ([]byte, error) {
	var text strings.Builder
	toolsByID := make(map[string]*kiroToolAccumulator)
	toolOrder := make([]string, 0)
	for _, frame := range frames {
		if frame.MessageType() == "exception" {
			return nil, fmt.Errorf("kiro upstream exception: %s", strings.TrimSpace(string(frame.Payload)))
		}
		switch frame.EventType() {
		case "assistantResponseEvent":
			var event struct {
				Content string `json:"content"`
			}
			if err := json.Unmarshal(frame.Payload, &event); err != nil {
				return nil, err
			}
			text.WriteString(event.Content)
		case "toolUseEvent":
			var event struct {
				Name      string `json:"name"`
				ToolUseID string `json:"toolUseId"`
				Input     string `json:"input"`
				Stop      bool   `json:"stop"`
			}
			if err := json.Unmarshal(frame.Payload, &event); err != nil {
				return nil, err
			}
			if event.ToolUseID == "" {
				event.ToolUseID = "toolu_" + uuid.NewString()
			}
			acc := toolsByID[event.ToolUseID]
			if acc == nil {
				acc = &kiroToolAccumulator{Name: originalToolName(event.Name, toolNameMap), ID: event.ToolUseID}
				toolsByID[event.ToolUseID] = acc
				toolOrder = append(toolOrder, event.ToolUseID)
			}
			if event.Name != "" {
				acc.Name = originalToolName(event.Name, toolNameMap)
			}
			acc.Input.WriteString(event.Input)
			if event.Stop {
				acc.Complete = true
			}
		}
	}

	content := make([]map[string]any, 0, 1+len(toolOrder))
	if text.Len() > 0 {
		thinking, remainingText := extractThinkingFromCompleteText(text.String())
		if thinkingEnabled && thinking != "" {
			content = append(content, map[string]any{"type": "thinking", "thinking": thinking})
		}
		if thinking != "" {
			if remainingText != "" {
				content = append(content, map[string]any{"type": "text", "text": remainingText})
			}
		} else {
			content = append(content, map[string]any{"type": "text", "text": text.String()})
		}
	}
	completeToolCount := 0
	for _, id := range toolOrder {
		acc := toolsByID[id]
		if acc == nil || !acc.Complete {
			continue
		}
		completeToolCount++
		content = append(content, map[string]any{
			"type":  "tool_use",
			"id":    acc.ID,
			"name":  acc.Name,
			"input": parseToolInput(acc.Input.String()),
		})
	}
	if len(content) == 0 {
		return nil, fmt.Errorf("kiro upstream produced no Anthropic content from %d event frames", len(frames))
	}
	stopReason := "end_turn"
	if completeToolCount > 0 {
		stopReason = "tool_use"
	}
	resp := anthropicResponse{
		ID:           "msg_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		Type:         "message",
		Role:         "assistant",
		Model:        model,
		Content:      content,
		StopReason:   stopReason,
		StopSequence: nil,
		Usage: map[string]int64{
			"input_tokens":  0,
			"output_tokens": estimateContentTokens(content),
		},
	}
	return json.Marshal(resp)
}

func AnthropicMessageToSSE(payload []byte) [][]byte {
	var msg anthropicResponse
	if err := json.Unmarshal(payload, &msg); err != nil || msg.Type != "message" {
		return [][]byte{payload}
	}
	chunks := make([][]byte, 0, len(msg.Content)*3+3)
	start := map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id": msg.ID, "type": msg.Type, "role": msg.Role, "model": msg.Model,
			"content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": msg.Usage,
		},
	}
	chunks = append(chunks, sseChunk("message_start", start))
	for i, block := range msg.Content {
		startBlock := map[string]any{"type": "content_block_start", "index": i, "content_block": block}
		if block["type"] == "text" {
			startBlock["content_block"] = map[string]any{"type": "text", "text": ""}
		} else if block["type"] == "thinking" {
			startBlock["content_block"] = map[string]any{"type": "thinking", "thinking": ""}
		} else if block["type"] == "tool_use" {
			startBlock["content_block"] = map[string]any{
				"type":  "tool_use",
				"id":    block["id"],
				"name":  block["name"],
				"input": map[string]any{},
			}
		}
		chunks = append(chunks, sseChunk("content_block_start", startBlock))
		if block["type"] == "text" {
			text, _ := block["text"].(string)
			if text != "" {
				chunks = append(chunks, sseChunk("content_block_delta", map[string]any{
					"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": text},
				}))
			}
		} else if block["type"] == "thinking" {
			thinking, _ := block["thinking"].(string)
			if thinking != "" {
				chunks = append(chunks, sseChunk("content_block_delta", map[string]any{
					"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "thinking_delta", "thinking": thinking},
				}))
			}
		} else if block["type"] == "tool_use" {
			input := block["input"]
			if input == nil {
				input = map[string]any{}
			}
			inputJSON, _ := json.Marshal(input)
			if string(inputJSON) != "{}" {
				chunks = append(chunks, sseChunk("content_block_delta", map[string]any{
					"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(inputJSON)},
				}))
			}
		}
		chunks = append(chunks, sseChunk("content_block_stop", map[string]any{"type": "content_block_stop", "index": i}))
	}
	chunks = append(chunks, sseChunk("message_delta", map[string]any{
		"type": "message_delta", "delta": map[string]any{"stop_reason": msg.StopReason, "stop_sequence": msg.StopSequence}, "usage": map[string]int64{"output_tokens": msg.Usage["output_tokens"]},
	}))
	chunks = append(chunks, sseChunk("message_stop", map[string]any{"type": "message_stop"}))
	return chunks
}

func sseChunk(event string, data any) []byte {
	payload, _ := json.Marshal(data)
	return []byte("event: " + event + "\n" + "data: " + string(payload) + "\n\n")
}

func parseToolInput(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]any{}
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(raw), &value); err == nil && value != nil {
		return value
	}
	return map[string]any{"_raw": raw}
}

func extractThinkingFromCompleteText(text string) (string, string) {
	start := strings.Index(text, "<thinking>")
	if start < 0 {
		return "", text
	}
	afterOpenStart := start + len("<thinking>")
	afterOpen := text[afterOpenStart:]

	end := strings.Index(afterOpen, "</thinking>\n\n")
	endTagLen := len("</thinking>\n\n")
	trimTextAfter := false
	if end < 0 {
		end = strings.Index(afterOpen, "</thinking>")
		endTagLen = len("</thinking>")
		trimTextAfter = true
	}
	if end < 0 {
		return "", text
	}

	thinking := strings.TrimPrefix(afterOpen[:end], "\n")
	before := text[:start]
	textAfter := afterOpen[end+endTagLen:]
	if trimTextAfter {
		textAfter = strings.TrimLeft(textAfter, " \t\r\n")
	}
	var remaining strings.Builder
	if strings.TrimSpace(before) != "" {
		remaining.WriteString(before)
	}
	remaining.WriteString(textAfter)
	if thinking == "" {
		return "", remaining.String()
	}
	return thinking, remaining.String()
}

func originalToolName(name string, toolNameMap map[string]string) string {
	if toolNameMap == nil {
		return name
	}
	if original := toolNameMap[name]; original != "" {
		return original
	}
	return name
}

func estimateTokens(text string) int64 {
	if text == "" {
		return 0
	}
	return int64((len(text) + 3) / 4)
}

func estimateContentTokens(content []map[string]any) int64 {
	if len(content) == 0 {
		return 0
	}
	encoded, _ := json.Marshal(content)
	tokens := estimateTokens(string(encoded))
	if tokens == 0 {
		return 1
	}
	return tokens
}
