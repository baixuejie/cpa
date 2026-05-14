package kiro

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const toolNameMaxLen = 63

type ConvertResult struct {
	Request         KiroRequest
	ToolNameMap     map[string]string
	ThinkingEnabled bool
}

type KiroRequest struct {
	ConversationState ConversationState `json:"conversationState"`
	ProfileARN        string            `json:"profileArn,omitempty"`
}

type ConversationState struct {
	ConversationID      string         `json:"conversationId"`
	AgentContinuationID string         `json:"agentContinuationId,omitempty"`
	AgentTaskType       string         `json:"agentTaskType,omitempty"`
	ChatTriggerType     string         `json:"chatTriggerType,omitempty"`
	CurrentMessage      CurrentMessage `json:"currentMessage"`
	History             []HistoryEntry `json:"history,omitempty"`
}

type CurrentMessage struct {
	UserInputMessage UserInputMessage `json:"userInputMessage"`
}

type UserInputMessage struct {
	Content                 string                   `json:"content"`
	ModelID                 string                   `json:"modelId"`
	Origin                  string                   `json:"origin,omitempty"`
	UserInputMessageContext *UserInputMessageContext `json:"userInputMessageContext,omitempty"`
	Images                  []KiroImage              `json:"images,omitempty"`
}

type UserInputMessageContext struct {
	Tools       []Tool       `json:"tools,omitempty"`
	ToolResults []ToolResult `json:"toolResults,omitempty"`
}

type Tool struct {
	ToolSpecification ToolSpecification `json:"toolSpecification"`
}

type ToolSpecification struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	InputSchema InputSchema `json:"inputSchema"`
}

type InputSchema struct {
	JSON map[string]any `json:"json"`
}

type ToolResult struct {
	ToolUseID string           `json:"toolUseId"`
	Content   []map[string]any `json:"content"`
	Status    string           `json:"status,omitempty"`
	IsError   bool             `json:"isError,omitempty"`
}

type HistoryEntry struct {
	UserInputMessage         *UserInputMessage         `json:"userInputMessage,omitempty"`
	AssistantResponseMessage *AssistantResponseMessage `json:"assistantResponseMessage,omitempty"`
}

type AssistantResponseMessage struct {
	Content  string    `json:"content"`
	ToolUses []ToolUse `json:"toolUses,omitempty"`
}

type ToolUse struct {
	ToolUseID string         `json:"toolUseId"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input"`
}

type KiroImage struct {
	Format string `json:"format"`
	Source struct {
		Bytes string `json:"bytes"`
	} `json:"source"`
}

type anthropicRequest struct {
	Model    string             `json:"model"`
	System   json.RawMessage    `json:"system"`
	Messages []anthropicMessage `json:"messages"`
	Tools    []anthropicTool    `json:"tools"`
	Metadata struct {
		UserID string `json:"user_id"`
	} `json:"metadata"`
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

func ConvertAnthropicRequest(raw []byte) (ConvertResult, error) {
	return ConvertAnthropicRequestWithThinkingHint(raw, false)
}

func ConvertAnthropicRequestWithThinkingHint(raw []byte, forceThinking bool) (ConvertResult, error) {
	var req anthropicRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return ConvertResult{}, err
	}
	modelID, ok := MapModel(req.Model)
	if !ok {
		return ConvertResult{}, fmt.Errorf("unsupported kiro model: %s", req.Model)
	}
	if len(req.Messages) == 0 {
		return ConvertResult{}, fmt.Errorf("kiro request has no messages")
	}
	messages := trimToLastUser(req.Messages)
	if len(messages) == 0 {
		return ConvertResult{}, fmt.Errorf("kiro request has no user messages")
	}
	thinkingEnabled := forceThinking || thinkingEnabledForRequest(raw, req.Model)

	toolNameMap := make(map[string]string)
	tools := convertTools(req.Tools, toolNameMap)
	history := convertHistory(messages[:len(messages)-1], modelID, toolNameMap)
	currentText, toolResults := messageTextAndToolResults(messages[len(messages)-1].Content)

	// Inject system message as user+assistant pair at the beginning of history (Kiro API requirement)
	systemContent := extractSystemText(req.System)
	if systemContent != "" || thinkingEnabled {
		prefix := buildThinkingPrefix(raw)
		if prefix == "" && forceThinking {
			prefix = buildThinkingPrefixForModel(req.Model)
		}
		if prefix != "" && systemContent != "" {
			systemContent = prefix + "\n" + systemContent
		} else if prefix != "" {
			systemContent = prefix
		}
		systemHistory := []HistoryEntry{
			{UserInputMessage: &UserInputMessage{
				Content: systemContent,
				ModelID: modelID,
				Origin:  "AI_EDITOR",
			}},
			{AssistantResponseMessage: &AssistantResponseMessage{
				Content: "I will follow these instructions.",
			}},
		}
		history = append(systemHistory, history...)
	}

	// Kiro rejects orphaned or duplicate tool_result/tool_use pairs with 400.
	var orphanedToolUseIDs map[string]bool
	toolResults, orphanedToolUseIDs = validateToolPairing(history, toolResults)
	history = removeOrphanedToolUses(history, orphanedToolUseIDs)

	// Ensure all tools referenced in history have definitions
	tools = ensureHistoryToolsDefined(tools, history, toolNameMap)
	history = normalizeHistoryTurns(history, modelID)

	conversationID := conversationIDFromRequest(req, messages, modelID)
	state := ConversationState{
		ConversationID:      conversationID,
		AgentContinuationID: deterministicUUID("kiro-agent-continuation", conversationID),
		AgentTaskType:       "vibe",
		ChatTriggerType:     "MANUAL",
		History:             history,
		CurrentMessage: CurrentMessage{UserInputMessage: UserInputMessage{
			Content: currentText,
			ModelID: modelID,
			Origin:  "AI_EDITOR",
			UserInputMessageContext: &UserInputMessageContext{
				Tools:       tools,
				ToolResults: toolResults,
			},
		}},
	}
	return ConvertResult{Request: KiroRequest{ConversationState: state}, ToolNameMap: toolNameMap, ThinkingEnabled: thinkingEnabled}, nil
}

func InjectProfileARN(body []byte, profileARN string) ([]byte, error) {
	if strings.TrimSpace(profileARN) == "" {
		return body, nil
	}
	var value map[string]any
	if err := json.Unmarshal(body, &value); err != nil {
		return nil, err
	}
	value["profileArn"] = profileARN
	return json.Marshal(value)
}

func trimToLastUser(messages []anthropicMessage) []anthropicMessage {
	if len(messages) == 0 || strings.EqualFold(messages[len(messages)-1].Role, "user") {
		return messages
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if strings.EqualFold(messages[i].Role, "user") {
			return messages[:i+1]
		}
	}
	return nil
}

func convertTools(in []anthropicTool, toolNameMap map[string]string) []Tool {
	out := make([]Tool, 0, len(in))
	for _, tool := range in {
		name := mapToolName(tool.Name, toolNameMap)
		desc := tool.Description
		if len(desc) > 10000 {
			desc = desc[:10000]
		}
		out = append(out, Tool{ToolSpecification: ToolSpecification{
			Name:        name,
			Description: desc,
			InputSchema: InputSchema{JSON: normalizeSchema(tool.InputSchema)},
		}})
	}
	return out
}

func convertHistory(messages []anthropicMessage, modelID string, toolNameMap map[string]string) []HistoryEntry {
	out := make([]HistoryEntry, 0, len(messages))
	for _, msg := range messages {
		text, toolResults := messageTextAndToolResults(msg.Content)
		if strings.EqualFold(msg.Role, "assistant") {
			toolUses := assistantToolUses(msg.Content, toolNameMap)
			content := text
			if content == "" && len(toolUses) > 0 {
				content = " "
			}
			out = append(out, HistoryEntry{AssistantResponseMessage: &AssistantResponseMessage{
				Content:  content,
				ToolUses: toolUses,
			}})
			continue
		}
		entry := &UserInputMessage{
			Content: text,
			ModelID: modelID,
			Origin:  "AI_EDITOR",
		}
		if len(toolResults) > 0 {
			entry.UserInputMessageContext = &UserInputMessageContext{
				ToolResults: toolResults,
			}
		}
		out = append(out, HistoryEntry{UserInputMessage: entry})
	}
	return out
}

func normalizeHistoryTurns(history []HistoryEntry, modelID string) []HistoryEntry {
	out := make([]HistoryEntry, 0, len(history))
	for _, entry := range history {
		if entry.UserInputMessage != nil {
			if len(out) > 0 && out[len(out)-1].UserInputMessage != nil {
				out[len(out)-1].UserInputMessage = mergeUserInputMessages(out[len(out)-1].UserInputMessage, entry.UserInputMessage, modelID)
				continue
			}
			out = append(out, entry)
			continue
		}
		if entry.AssistantResponseMessage != nil {
			if len(out) > 0 && out[len(out)-1].AssistantResponseMessage != nil {
				out[len(out)-1].AssistantResponseMessage = mergeAssistantResponseMessages(out[len(out)-1].AssistantResponseMessage, entry.AssistantResponseMessage)
				continue
			}
			out = append(out, entry)
		}
	}
	if len(out) > 0 && out[len(out)-1].UserInputMessage != nil {
		out = append(out, HistoryEntry{AssistantResponseMessage: &AssistantResponseMessage{Content: "OK"}})
	}
	return out
}

func mergeUserInputMessages(left, right *UserInputMessage, modelID string) *UserInputMessage {
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	merged := *left
	if strings.TrimSpace(merged.ModelID) == "" {
		merged.ModelID = modelID
	}
	if strings.TrimSpace(merged.Origin) == "" {
		merged.Origin = "AI_EDITOR"
	}
	merged.Content = joinNonEmpty("\n", merged.Content, right.Content)
	merged.Images = append(append([]KiroImage{}, left.Images...), right.Images...)
	merged.UserInputMessageContext = mergeUserInputMessageContexts(left.UserInputMessageContext, right.UserInputMessageContext)
	return &merged
}

func mergeUserInputMessageContexts(left, right *UserInputMessageContext) *UserInputMessageContext {
	if left == nil && right == nil {
		return nil
	}
	merged := &UserInputMessageContext{}
	if left != nil {
		merged.Tools = append(merged.Tools, left.Tools...)
		merged.ToolResults = append(merged.ToolResults, left.ToolResults...)
	}
	if right != nil {
		merged.Tools = append(merged.Tools, right.Tools...)
		merged.ToolResults = append(merged.ToolResults, right.ToolResults...)
	}
	if len(merged.Tools) == 0 && len(merged.ToolResults) == 0 {
		return nil
	}
	return merged
}

func mergeAssistantResponseMessages(left, right *AssistantResponseMessage) *AssistantResponseMessage {
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	merged := &AssistantResponseMessage{
		Content:  joinNonEmpty("\n\n", left.Content, right.Content),
		ToolUses: append(append([]ToolUse{}, left.ToolUses...), right.ToolUses...),
	}
	if strings.TrimSpace(merged.Content) == "" && len(merged.ToolUses) > 0 {
		merged.Content = " "
	}
	if len(merged.ToolUses) == 0 {
		merged.ToolUses = nil
	}
	return merged
}

func joinNonEmpty(sep string, values ...string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, sep)
}

func messageTextAndToolResults(raw json.RawMessage) (string, []ToolResult) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", nil
	}
	textParts := make([]string, 0, len(blocks))
	results := make([]ToolResult, 0)
	for _, block := range blocks {
		switch block["type"] {
		case "text":
			if text, ok := block["text"].(string); ok {
				textParts = append(textParts, text)
			}
		case "thinking":
			if thinking, ok := block["thinking"].(string); ok && thinking != "" {
				textParts = append(textParts, "<thinking>"+thinking+"</thinking>")
			}
		case "tool_result":
			id, _ := block["tool_use_id"].(string)
			if id == "" {
				continue
			}
			results = append(results, ToolResult{
				ToolUseID: id,
				Content:   toolResultContentBlocks(block["content"]),
				Status:    toolResultStatus(block["is_error"]),
				IsError:   toolResultIsError(block["is_error"]),
			})
		}
	}
	return joinMessageTextParts(textParts), results
}

func joinMessageTextParts(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	var out strings.Builder
	for i, part := range parts {
		if i > 0 {
			previous := parts[i-1]
			if strings.HasPrefix(part, "<thinking>") || strings.HasSuffix(previous, "</thinking>") {
				out.WriteString("\n\n")
			} else {
				out.WriteString("\n")
			}
		}
		out.WriteString(part)
	}
	return out.String()
}

func assistantToolUses(raw json.RawMessage, toolNameMap map[string]string) []ToolUse {
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil
	}
	var out []ToolUse
	for _, block := range blocks {
		if block["type"] != "tool_use" {
			continue
		}
		id, _ := block["id"].(string)
		name, _ := block["name"].(string)
		input, _ := block["input"].(map[string]any)
		if input == nil {
			input = map[string]any{}
		}
		out = append(out, ToolUse{
			ToolUseID: id,
			Name:      mapToolName(name, toolNameMap),
			Input:     input,
		})
	}
	return out
}

func blockContentText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if obj, ok := item.(map[string]any); ok {
				if text, ok := obj["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		if value == nil {
			return ""
		}
		encoded, _ := json.Marshal(value)
		return string(encoded)
	}
}

func toolResultStatus(value any) string {
	if toolResultIsError(value) {
		return "error"
	}
	return "success"
}

func toolResultIsError(value any) bool {
	isError, _ := value.(bool)
	return isError
}

func toolResultContentBlocks(value any) []map[string]any {
	return []map[string]any{{"text": blockContentText(value)}}
}

func validateToolPairing(history []HistoryEntry, currentResults []ToolResult) ([]ToolResult, map[string]bool) {
	toolUseIDs := make(map[string]bool)
	historyResultIDs := make(map[string]bool)
	for _, entry := range history {
		if entry.AssistantResponseMessage != nil {
			for _, tu := range entry.AssistantResponseMessage.ToolUses {
				toolUseIDs[tu.ToolUseID] = true
			}
		}
		if entry.UserInputMessage != nil && entry.UserInputMessage.UserInputMessageContext != nil {
			for _, r := range entry.UserInputMessage.UserInputMessageContext.ToolResults {
				historyResultIDs[r.ToolUseID] = true
			}
		}
	}

	unpaired := make(map[string]bool)
	for id := range toolUseIDs {
		if !historyResultIDs[id] {
			unpaired[id] = true
		}
	}

	out := make([]ToolResult, 0, len(currentResults))
	for _, r := range currentResults {
		if unpaired[r.ToolUseID] {
			out = append(out, r)
			delete(unpaired, r.ToolUseID)
		}
	}

	return out, unpaired
}

func removeOrphanedToolUses(history []HistoryEntry, orphanedToolUseIDs map[string]bool) []HistoryEntry {
	if len(orphanedToolUseIDs) == 0 {
		return history
	}
	for i, entry := range history {
		if entry.AssistantResponseMessage != nil && len(entry.AssistantResponseMessage.ToolUses) > 0 {
			filtered := make([]ToolUse, 0, len(entry.AssistantResponseMessage.ToolUses))
			for _, tu := range entry.AssistantResponseMessage.ToolUses {
				if !orphanedToolUseIDs[tu.ToolUseID] {
					filtered = append(filtered, tu)
				}
			}
			if len(filtered) == 0 {
				history[i].AssistantResponseMessage.ToolUses = nil
			} else {
				history[i].AssistantResponseMessage.ToolUses = filtered
			}
		}
	}
	return history
}

func ensureHistoryToolsDefined(tools []Tool, history []HistoryEntry, toolNameMap map[string]string) []Tool {
	existing := make(map[string]bool)
	for _, t := range tools {
		existing[strings.ToLower(t.ToolSpecification.Name)] = true
	}
	for _, entry := range history {
		if entry.AssistantResponseMessage != nil {
			for _, tu := range entry.AssistantResponseMessage.ToolUses {
				name := strings.ToLower(tu.Name)
				if !existing[name] {
					tools = append(tools, Tool{ToolSpecification: ToolSpecification{
						Name:        tu.Name,
						Description: "Tool referenced in conversation history",
						InputSchema: InputSchema{JSON: map[string]any{"type": "object"}},
					}})
					existing[name] = true
				}
			}
		}
	}
	return tools
}

func extractSystemText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err == nil {
		parts := make([]string, 0, len(blocks))
		for _, b := range blocks {
			if strings.TrimSpace(b.Text) != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func hasThinkingConfig(raw []byte) bool {
	var obj struct {
		Thinking *struct {
			Type string `json:"type"`
		} `json:"thinking"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Thinking != nil {
		return !strings.EqualFold(strings.TrimSpace(obj.Thinking.Type), "disabled")
	}
	return false
}

func thinkingEnabledForRequest(raw []byte, model string) bool {
	if hasThinkingConfig(raw) {
		return true
	}
	return strings.Contains(strings.ToLower(model), "thinking")
}

func buildThinkingPrefix(raw []byte) string {
	var obj struct {
		Model    string `json:"model"`
		Thinking *struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil || obj.Thinking == nil {
		return buildThinkingPrefixForModel(obj.Model)
	}
	switch obj.Thinking.Type {
	case "enabled":
		budget := obj.Thinking.BudgetTokens
		if budget <= 0 {
			budget = 10000
		}
		return fmt.Sprintf("<thinking_mode>enabled</thinking_mode><max_thinking_length>%d</max_thinking_length>", budget)
	case "adaptive":
		effort := "high"
		if obj.OutputConfig != nil && obj.OutputConfig.Effort != "" {
			effort = obj.OutputConfig.Effort
		}
		return fmt.Sprintf("<thinking_mode>adaptive</thinking_mode><thinking_effort>%s</thinking_effort>", effort)
	}
	return ""
}

func buildThinkingPrefixForModel(model string) string {
	modelLower := strings.ToLower(model)
	if strings.Contains(modelLower, "opus") && (strings.Contains(modelLower, "4-6") || strings.Contains(modelLower, "4.6")) {
		return "<thinking_mode>adaptive</thinking_mode><thinking_effort>high</thinking_effort>"
	}
	return "<thinking_mode>enabled</thinking_mode><max_thinking_length>20000</max_thinking_length>"
}

func normalizeSchema(schema map[string]any) map[string]any {
	if schema == nil {
		schema = make(map[string]any)
	}
	delete(schema, "$schema")
	if _, ok := schema["type"].(string); !ok {
		schema["type"] = "object"
	}
	if _, ok := schema["properties"].(map[string]any); !ok {
		schema["properties"] = map[string]any{}
	}
	if _, ok := schema["required"].([]any); !ok {
		schema["required"] = []any{}
	}
	if _, ok := schema["additionalProperties"]; !ok {
		schema["additionalProperties"] = true
	}
	return schema
}

func mapToolName(name string, toolNameMap map[string]string) string {
	if len(name) <= toolNameMaxLen {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	suffix := hex.EncodeToString(sum[:])[:8]
	prefixMax := toolNameMaxLen - 1 - len(suffix)
	short := name
	if len(short) > prefixMax {
		short = short[:prefixMax]
	}
	short = short + "_" + suffix
	toolNameMap[short] = name
	return short
}

func conversationIDFromRequest(req anthropicRequest, messages []anthropicMessage, modelID string) string {
	if id := sessionIDFromUserID(req.Metadata.UserID); id != "" {
		return id
	}
	seed := modelID
	if len(messages) > 0 {
		seed += ":" + string(messages[0].Content)
	}
	return deterministicUUID("kiro-conversation", seed)
}

func sessionIDFromUserID(userID string) string {
	var value struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(userID), &value); err == nil && value.SessionID != "" {
		if _, err := uuid.Parse(value.SessionID); err == nil {
			return value.SessionID
		}
	}
	const marker = "session_"
	if idx := strings.Index(userID, marker); idx >= 0 {
		candidate := userID[idx+len(marker):]
		if len(candidate) >= 36 {
			candidate = candidate[:36]
			if _, err := uuid.Parse(candidate); err == nil {
				return candidate
			}
		}
	}
	return ""
}

func deterministicUUID(namespace, seed string) string {
	sum := sha256.Sum256([]byte(namespace + "\x00" + seed))
	id, _ := uuid.FromBytes(sum[:16])
	return id.String()
}
