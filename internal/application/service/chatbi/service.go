package chatbi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Outcome statuses.
const (
	// OutcomeOK means the question was answered with rows.
	OutcomeOK = "ok"
	// OutcomeClarify means the question needs the user's input.
	OutcomeClarify = "clarify"
)

// QueryRequest is one question to answer.
type QueryRequest struct {
	// TenantID is the tenant the question belongs to.
	TenantID uint64
	// Question is the user's question, in their own words.
	Question string
	// DatasetID narrows the question to one semantic model when the user
	// already chose one.
	DatasetID string
	// Filters are conditions the user stated outside the question.
	Filters map[string]any
	// ChatModel is the model of the current conversation. When it is set, the
	// semantic parsing uses it, so the question is answered by the model the
	// user is already talking to.
	ChatModel chat.Chat
}

// Outcome is the result of a question.
type Outcome struct {
	// Status is OutcomeOK or OutcomeClarify.
	Status string
	// Message is the text for the user. On a clarification it is the
	// question to ask; on a success it summarises the result.
	Message string
	// Options are the choices the user can pick from, on a clarification.
	Options []string
	// S2SQL is the semantic representation the model produced.
	S2SQL string
	// SQL is the physical query that ran.
	SQL string
	// Columns are the column names of the result.
	Columns []string
	// Rows are the values of the result.
	Rows [][]any
	// Chart is the chart the front end should draw.
	Chart ChartSpec
	// Warnings explain what the pipeline had to assume.
	Warnings []string
	// ElapsedMS is how long the whole question took.
	ElapsedMS int64
}

// ChatBIService answers questions about a tenant's semantic layer.
//
// It is the single entry point of the module: the agent tool and the
// management API both go through it.
type ChatBIService struct {
	repo          interfaces.BiSemanticLayerRepository
	db            *gorm.DB
	retriever     ElementRetriever
	executor      *Executor
	modelService  interfaces.ModelService
	tenantService interfaces.TenantService
	availability  Availability

	// setupOnce guards the lazy detection of what the deployment supports.
	setupOnce sync.Once
}

// NewChatBIService creates the service.
//
// The retriever and the executor may be nil: a deployment without an
// embedding model still answers questions through the dictionary and the
// keyword index, and a deployment without the module switched on never gets
// here at all.
func NewChatBIService(
	repo interfaces.BiSemanticLayerRepository,
	db *gorm.DB,
	modelService interfaces.ModelService,
	tenantService interfaces.TenantService,
) *ChatBIService {
	service := &ChatBIService{
		repo:          repo,
		db:            db,
		modelService:  modelService,
		tenantService: tenantService,
		executor:      NewExecutor(),
	}
	if db != nil {
		service.retriever = NewElementRetriever(db, service)
	}
	return service
}

// SetRetriever replaces the retrieval over the semantic element index.
//
// It exists so a deployment (or a test) can plug in a different index. The
// default retrieval reads the bi_element_embedding table.
func (s *ChatBIService) SetRetriever(retriever ElementRetriever) {
	s.retriever = retriever
}

// SetAvailability records what the module found when it started.
//
// The module is switched on per deployment and per tenant, and the check
// happens once at startup so that a request does not have to ask again.
func (s *ChatBIService) SetAvailability(availability Availability) {
	s.availability = availability
}

// Availability reports what the module can do.
//
// The detection happens once, on the first question. The startup path
// applies the migrations; this only finds out whether the semantic layer is
// there.
func (s *ChatBIService) Availability() Availability {
	s.setupOnce.Do(func() {
		if s.availability.Active() {
			return
		}
		s.availability = Detect(context.Background(), s.db)
	})
	return s.availability
}

// Close releases the connection pools.
func (s *ChatBIService) Close() {
	if s.executor != nil {
		s.executor.Close()
	}
}

// Available reports whether this tenant can ask questions.
//
// The tool is only registered when it is true: a model that can see a tool
// which always fails will keep trying it, which costs tokens and teaches
// the user nothing.
func (s *ChatBIService) Available(ctx context.Context, tenantID uint64) bool {
	// The detection runs here when it has not run yet: the tool has to be
	// registered on the first request, not from the second one on.
	if !s.Availability().Active() {
		return false
	}
	if s.repo == nil {
		return false
	}
	count, err := s.repo.CountActiveDatasets(ctx, tenantID)
	if err != nil {
		logger.Warnf(ctx, "Chat BI could not count the semantic models of tenant %d: %v", tenantID, err)
		return false
	}
	return count > 0
}

// PlanOutcome is the answer to a question before it runs.
type PlanOutcome struct {
	// S2SQL is the semantic representation the model produced.
	S2SQL string
	// SQL is the physical query that will run.
	SQL string
	// Warnings explain what the pipeline had to assume.
	Warnings []string
	// Chart is the chart the front end should draw.
	Chart ChartSpec
	// Candidates are the semantic elements the question may use.
	Candidates *Candidates
}

// Query answers a question about the tenant's semantic layer.
//
// Every step that cannot be sure returns a clarification instead of a
// number: the caller asks the user, and the question is answered once the
// user says what they meant.
func (s *ChatBIService) Query(ctx context.Context, request QueryRequest) (*Outcome, error) {
	started := time.Now()
	if strings.TrimSpace(request.Question) == "" {
		return nil, NewClarifyError("請問你想查詢什麼數據？", nil, "問題是空的")
	}
	if s.repo == nil {
		return nil, errors.New("chatbi: the semantic layer is not available")
	}

	// S1 to S4: recall the elements, write the semantic representation, check
	// it against the model and render the physical query.
	plan, err := s.Plan(ctx, request)
	if err != nil {
		var clarify *ClarifyError
		if errors.As(err, &clarify) {
			logger.Infof(ctx, "Chat BI asked the user instead of answering: %s", clarify.Reason)
		} else {
			logger.Warnf(ctx, "Chat BI could not answer the question: %v", err)
		}
		return clarifyOutcome(err, started), nil
	}

	// S5: guard and run.
	datasource, err := s.repo.GetDatasource(ctx, request.TenantID, plan.Candidates.Dataset.DatasourceID)
	if err != nil {
		return nil, err
	}
	if datasource == nil {
		return clarifyOutcome(
			NewClarifyError("這個語意模型的資料源不見了，請聯絡管理員。", nil, "找不到資料源"),
			started), nil
	}
	result, err := s.executor.Execute(ctx, datasource, plan.Candidates.Dataset, plan.SQL)
	if err != nil {
		return nil, err
	}

	outcome := &Outcome{
		Status:    OutcomeOK,
		S2SQL:     plan.S2SQL,
		SQL:       plan.SQL,
		Columns:   result.Columns,
		Rows:      result.Rows,
		Chart:     plan.Chart,
		Warnings:  plan.Warnings,
		ElapsedMS: time.Since(started).Milliseconds(),
	}
	outcome.Message = summarize(outcome, plan.Candidates)
	return outcome, nil
}

// Plan answers a question without running it.
//
// It is the part of the pipeline that decides what the question means: the
// semantic elements it may use, the semantic representation, and the
// physical query that would run. A question that cannot be answered without
// guessing returns a clarification.
func (s *ChatBIService) Plan(ctx context.Context, request QueryRequest) (*PlanOutcome, error) {
	if strings.TrimSpace(request.Question) == "" {
		return nil, NewClarifyError("請問你想查詢什麼數據？", nil, "問題是空的")
	}
	if s.repo == nil {
		return nil, errors.New("chatbi: the semantic layer is not available")
	}

	// S1: recall the semantic elements the question may use.
	recall, err := s.Recall(ctx, RecallRequest{
		TenantID:  request.TenantID,
		Question:  request.Question,
		DatasetID: request.DatasetID,
	})
	if err != nil {
		return nil, err
	}
	candidates := recall.Candidates

	// S2: the model writes the restricted representation.
	s2sql, err := s.generateS2SQL(ctx, request, candidates)
	if err != nil {
		return nil, NewClarifyError(
			"我還沒辦法把這個問題轉成查詢，可以換個說法嗎？", nil, err.Error())
	}

	plan, err := ParseS2SQL(s2sql)
	if err != nil {
		return nil, NewClarifyError(
			"我還沒辦法把這個問題轉成查詢，可以換個說法嗎？", nil,
			"語意查詢語法不合法: "+err.Error())
	}

	// The conditions the caller stated outside the question join the plan
	// before the checks run, so they are checked and value-mapped like the
	// ones the model wrote.
	if err := mergeFilters(plan, candidates, request.Filters); err != nil {
		return nil, err
	}

	// S3: check the plan against the semantic model.
	corrected, warnings, err := CorrectPlan(plan, candidates, s2sql)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, recall.Warnings...)

	// S4: render the physical query from the plan and the semantic model.
	datasource, err := s.repo.GetDatasource(ctx, request.TenantID, candidates.Dataset.DatasourceID)
	if err != nil {
		return nil, err
	}
	if datasource == nil {
		return nil, NewClarifyError(
			"這個語意模型的資料源不見了，請聯絡管理員。", nil, "找不到資料源")
	}
	dialect, err := BuildDialect(datasource.Dialect)
	if err != nil {
		return nil, NewClarifyError(
			"這個資料源目前還不能查詢，請聯絡管理員。", nil, err.Error())
	}
	rendered, err := RenderPlan(corrected, candidates, dialect)
	if err != nil {
		var limitErr *LimitExceededError
		if errors.As(err, &limitErr) {
			return nil, NewClarifyError(
				fmt.Sprintf("這次查詢想取 %d 筆，但語意模型最多允許 %d 筆，請縮小範圍。",
					limitErr.Requested, limitErr.Allowed),
				nil, err.Error())
		}
		return nil, NewClarifyError("這個問題我還沒辦法回答，請聯絡管理員。", nil, err.Error())
	}
	warnings = append(warnings, rendered.Warnings...)

	// S6: recommend a chart, and say which conditions it looked at.
	chart := RecommendChart(corrected, candidates)
	chart.Filters = ChartFilters(corrected, candidates, rendered.Scope)
	return &PlanOutcome{
		S2SQL:      s2sql,
		SQL:        rendered.SQL,
		Warnings:   warnings,
		Chart:      chart,
		Candidates: candidates,
	}, nil
}

// generateS2SQL asks the model for the restricted representation.
//
// The model is called once. A second call with the error would be a retry
// loop, and the design keeps the failure honest instead: a question that
// cannot be expressed is answered with a clarification.
func (s *ChatBIService) generateS2SQL(
	ctx context.Context, request QueryRequest, candidates *Candidates,
) (string, error) {
	model, err := s.chatModel(ctx, request)
	if err != nil {
		return "", err
	}
	prompt := BuildPrompt(candidates, request.Question, request.Filters)

	response, err := model.Chat(ctx, []chat.Message{
		{Role: "user", Content: prompt},
	}, nil)
	if err != nil {
		return "", fmt.Errorf("the semantic query could not be generated: %w", err)
	}
	if response == nil || strings.TrimSpace(response.Content) == "" {
		return "", errors.New("the model returned no semantic query")
	}
	return extractSQL(response.Content), nil
}

// chatModel picks the model that writes the semantic query.
//
// The model of the current conversation comes first, so the question is
// answered by the model the user is already talking to. The tenant's default
// model is the fallback.
func (s *ChatBIService) chatModel(ctx context.Context, request QueryRequest) (chat.Chat, error) {
	if request.ChatModel != nil {
		return request.ChatModel, nil
	}
	if s.modelService == nil || s.tenantService == nil {
		return nil, errors.New("no chat model is available")
	}
	tenant, err := s.tenantService.GetTenantByID(ctx, request.TenantID)
	if err != nil {
		return nil, fmt.Errorf("the tenant could not be read: %w", err)
	}
	if tenant == nil || tenant.DefaultSettings == nil || tenant.DefaultSettings.ChatModelID == "" {
		return nil, errors.New("the tenant has no default chat model")
	}
	model, err := s.modelService.GetChatModel(ctx, tenant.DefaultSettings.ChatModelID)
	if err != nil {
		return nil, fmt.Errorf("the chat model could not be prepared: %w", err)
	}
	return model, nil
}

// EmbedderForTenant returns the embedder of the tenant's default embedding
// model.
func (s *ChatBIService) EmbedderForTenant(ctx context.Context, tenantID uint64) (Embedder, error) {
	if s.modelService == nil || s.tenantService == nil {
		return nil, errors.New("no embedding model is available")
	}
	tenant, err := s.tenantService.GetTenantByID(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("the tenant could not be read: %w", err)
	}
	if tenant == nil || tenant.DefaultSettings == nil || tenant.DefaultSettings.EmbeddingModelID == "" {
		return nil, errors.New("the tenant has no default embedding model")
	}
	scoped := types.WithExecutionTenant(ctx, tenantID)
	embedder, err := s.modelService.GetEmbeddingModel(scoped, tenant.DefaultSettings.EmbeddingModelID)
	if err != nil {
		return nil, fmt.Errorf("the embedding model could not be prepared: %w", err)
	}
	return embedder, nil
}

// TestDatasource reports whether a datasource can be reached.
//
// It opens a connection and runs a statement that reads nothing, so the
// check does not touch the business data.
func (s *ChatBIService) TestDatasource(ctx context.Context, datasource *types.BiDatasource) error {
	if datasource == nil {
		return errors.New("the datasource is missing")
	}
	if _, err := BuildDialect(datasource.Dialect); err != nil {
		return err
	}
	pool, err := s.executor.poolFor(ctx, datasource)
	if err != nil {
		return err
	}
	connection, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("the datasource could not be reached: %w", err)
	}
	defer connection.Release()
	if _, err := connection.Exec(ctx, "SELECT 1"); err != nil {
		return fmt.Errorf("the datasource could not be reached: %w", err)
	}
	return nil
}

// clarifyOutcome turns an error into a clarification outcome.
func clarifyOutcome(err error, started time.Time) *Outcome {
	outcome := &Outcome{
		Status:    OutcomeClarify,
		ElapsedMS: time.Since(started).Milliseconds(),
	}
	var clarify *ClarifyError
	if errors.As(err, &clarify) {
		outcome.Message = clarify.Question
		outcome.Options = clarify.Options
		return outcome
	}
	outcome.Message = "這個問題我還沒辦法回答，可以換個說法嗎？"
	return outcome
}

// summarize writes the sentence that tells the user what came back.
func summarize(outcome *Outcome, candidates *Candidates) string {
	if len(outcome.Rows) == 0 {
		return "這次查詢沒有符合的資料。" + chartShownNote
	}
	metricName := ""
	if len(candidates.Metrics) > 0 {
		metricName = candidates.Metrics[0].Name
	}
	parts := []string{}
	if metricName != "" {
		parts = append(parts, metricName)
	}
	if len(candidates.Dimensions) > 0 {
		names := make([]string, 0, len(candidates.Dimensions))
		for _, dimension := range candidates.Dimensions {
			names = append(names, dimension.Name)
		}
		parts = append(parts, "依 "+strings.Join(names, "、"))
	}
	parts = append(parts, fmt.Sprintf("共 %d 筆", len(outcome.Rows)))
	return strings.Join(parts, "，") + "。" + chartShownNote
}

// chartShownNote tells the model that the picture already exists.
//
// The model only sees this text: it never sees the chart the front end
// draws. Without the note it concludes the tool returned plain rows, draws
// its own chart (Mermaid or ASCII bars) and tells the user it cannot produce
// an image — while the interface is showing exactly that image right there.
const chartShownNote = "\n（介面已把這次結果畫成圖表與表格，直接顯示在對話中。回答時只說明結論並引用畫面上的圖表，" +
	"不要自行用 Mermaid、純文字或 markdown 表格重畫資料，也不要說無法產出圖檔。）"


// extractSQL pulls the statement out of a model answer.
//
// The prompt asks for the statement alone, but a model sometimes wraps it in
// a code block anyway.
func extractSQL(content string) string {
	text := strings.TrimSpace(content)
	if start := strings.Index(text, "```"); start >= 0 {
		rest := text[start+3:]
		if newline := strings.Index(rest, "\n"); newline >= 0 {
			rest = rest[newline+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			rest = rest[:end]
		}
		text = strings.TrimSpace(rest)
	}
	return text
}
