package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// biQueryTool is the only way into the Chat BI module.
//
// The tool asks the semantic layer what the question means, writes the
// restricted representation, checks it against the model, renders the
// physical query and runs it. The agent never writes SQL itself, and never
// sees a number the semantic layer did not produce.
var biQueryTool = BaseTool{
	name: ToolBIQuery,
	description: `查詢語義層定義的業務資料（指標/維度），回傳表格與圖表建議。

當使用者問的是數據（銷售額、GMV、留存、排行、趨勢）時使用此工具。
同比/環比本期不計算：工具會回 status=clarify，此時必須向使用者說明，不得編造漲幅。
本工具會自行完成語義召回 → SQL 生成 → 校驗 → 執行，不要自行撰寫 SQL。`,
	schema: utils.GenerateSchema[BIQueryInput](),
}

// BIQueryInput is the argument of the question-answering tool.
type BIQueryInput struct {
	// Question is the user's question, in their own words.
	Question string `json:"question" jsonschema:"使用者的完整問題（原文）"`
	// DatasetID is the semantic model the user already chose.
	DatasetID string `json:"dataset_id,omitempty" jsonschema:"可選：使用者已指定的語義模型 id"`
	// Filters are conditions the user stated outside the question.
	Filters map[string]any `json:"filters,omitempty" jsonschema:"可選：使用者明確指定但未寫在問題中的篩選條件"`
}

// BIQueryTool answers a question about the tenant's semantic layer.
type BIQueryTool struct {
	BaseTool
	service   *chatbi.ChatBIService
	sessionID string
	// chatModel is the model of the current conversation. When it is set,
	// the semantic parsing uses it, so the question is answered by the model
	// the user is already talking to.
	chatModel chat.Chat
}

// NewBIQueryTool creates the question-answering tool.
func NewBIQueryTool(
	service *chatbi.ChatBIService,
	sessionID string,
	chatModel chat.Chat,
) *BIQueryTool {
	return &BIQueryTool{
		BaseTool:  biQueryTool,
		service:   service,
		sessionID: sessionID,
		chatModel: chatModel,
	}
}

// Execute answers the question.
func (t *BIQueryTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	logger.Infof(ctx, "[Tool][BIQuery] Execute started")

	var input BIQueryInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{
			Success: false,
			Error:   fmt.Sprintf("Failed to parse args: %v", err),
		}, err
	}
	if strings.TrimSpace(input.Question) == "" {
		return &types.ToolResult{
			Success: false,
			Error:   "Missing or invalid 'question' parameter",
		}, fmt.Errorf("missing question parameter")
	}
	if t.service == nil {
		return &types.ToolResult{
			Success: false,
			Error:   "The question-answering service is not available",
		}, fmt.Errorf("the chatbi service is not available")
	}

	tenantID := uint64(0)
	if tid, ok := ctx.Value(types.TenantIDContextKey).(uint64); ok {
		tenantID = tid
	}

	outcome, err := t.service.Query(ctx, chatbi.QueryRequest{
		TenantID:  tenantID,
		Question:  input.Question,
		DatasetID: input.DatasetID,
		Filters:   input.Filters,
		ChatModel: t.chatModel,
	})
	if err != nil {
		logger.Errorf(ctx, "[Tool][BIQuery] The question could not be answered: %v", err)
		return &types.ToolResult{
			Success: false,
			Error:   fmt.Sprintf("The question could not be answered: %v", err),
		}, err
	}

	data := map[string]any{
		"display_type": "bi_query",
		"status":       outcome.Status,
		"s2sql":        outcome.S2SQL,
		"sql":          outcome.SQL,
		"columns":      outcome.Columns,
		"chart":        outcome.Chart,
		"warnings":     outcome.Warnings,
		"elapsed_ms":   outcome.ElapsedMS,
	}
	// A clarification carries no rows at all: the agent has to ask the user
	// before there is anything to show.
	if outcome.Status == chatbi.OutcomeClarify {
		data["candidates"] = outcome.Options
	} else {
		data["rows"] = outcome.Rows
	}

	return &types.ToolResult{
		Success: true,
		Output:  outcome.Message,
		Data:    data,
	}, nil
}
