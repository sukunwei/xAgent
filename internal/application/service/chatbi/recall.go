package chatbi

import (
	"context"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// The recall step finds the semantic elements a question may use.
//
// Three sources run in parallel: the dictionary (an exact match on a name
// or an alias), the vector index and the keyword index. Their results are
// fused with a weighted reciprocal rank fusion.
//
// The dictionary hit is what keeps the module usable for a question that
// names a metric exactly: it does not depend on a score, so a good alias
// always wins over a lucky embedding.

// RecallTopK is how many elements one source contributes.
const RecallTopK = 10

// RecallConfidenceThreshold is the normalized score a candidate has to reach
// before the pipeline trusts it.
//
// Below the threshold the pipeline asks the user instead of guessing. The
// value is written into the contract tests, so a change to it has to be a
// deliberate one.
const RecallConfidenceThreshold = 0.35

// Recall weights, taken from the shared retrieval configuration.
const (
	recallVectorWeight  = 0.7
	recallKeywordWeight = 0.3
	recallRRFK          = 60
)

// ElementHit is one element found by one retrieval source.
type ElementHit struct {
	// SourceID is "metric:<id>" or "dimension:<id>".
	SourceID string
	// SourceType is 1 for a metric, 2 for a dimension.
	SourceType int16
	// Score is the source's own score.
	Score float64
}

// StaleIndexReporter is implemented by a retriever that can tell whether the
// index holds vectors of another embedding model.
type StaleIndexReporter interface {
	// HasStaleIndex reports whether the index of the tenant holds vectors
	// that the current embedding model did not produce.
	HasStaleIndex(ctx context.Context, tenantID uint64) (bool, error)
}

// ElementRetriever searches the semantic element index.
//
// The interface exists so the recall logic can be tested without a database.
type ElementRetriever interface {
	// VectorSearch finds the elements whose description is closest to the
	// question.
	VectorSearch(ctx context.Context, tenantID uint64, question string, topK int) ([]ElementHit, error)
	// KeywordSearch finds the elements whose description mentions the words
	// of the question.
	KeywordSearch(ctx context.Context, tenantID uint64, question string, topK int) ([]ElementHit, error)
}

// RecallRequest is what the recall step needs.
type RecallRequest struct {
	// TenantID is the tenant the question belongs to.
	TenantID uint64
	// Question is the user's question, in its own words.
	Question string
	// DatasetID narrows the search to one semantic model when the user
	// already chose one.
	DatasetID string
}

// ratioKeywords are the ways a question asks for a comparison with another
// period.
//
// The MVP does not compute them: a comparison over a period is answered with
// the current number only, and a wrong comparison is a wrong number with a
// very convincing shape. A question that asks for one is therefore answered
// with a clarification, not with a number.
var ratioKeywords = []string{
	"同比", "环比", "環比", "年增", "月增", "較去年", "比去年", "較上月", "比上月",
	"yoy", "mom", "qoq", "同比增長", "環比增長", "成長率", "增长",
}

// asksForRatio reports whether the question asks for a comparison with
// another period.
func asksForRatio(question string) bool {
	normalized := normalizeTerm(question)
	for _, keyword := range ratioKeywords {
		if strings.Contains(normalized, normalizeTerm(keyword)) {
			return true
		}
	}
	return false
}

// RecallResult is what the recall step found.
type RecallResult struct {
	// Candidates are the elements the question may use.
	Candidates *Candidates
	// Score is the normalized score of the best candidate.
	Score float64
	// ExactMatch is true when the dictionary found the element.
	ExactMatch bool
	// Warnings explain what the recall had to work around.
	Warnings []string
}

// Recall finds the semantic elements a question may use.
//
// It returns a clarification when the question is too vague to answer: a
// low score means the pipeline does not know which metric is meant, and
// elements from two datasets mean the question spans two subjects.
func (s *ChatBIService) Recall(ctx context.Context, request RecallRequest) (*RecallResult, error) {
	datasets, err := s.repo.ListDatasets(ctx, request.TenantID)
	if err != nil {
		return nil, err
	}
	if len(datasets) == 0 {
		return nil, NewClarifyError(
			"目前這個工作區還沒有語意模型，請先建立一個再問數。", nil, "沒有語意模型")
	}

	if asksForRatio(request.Question) {
		return nil, NewClarifyError(
			"本期只回答本期的數字，還不能算同比或環比；你要的話我可以先給你本期的數字。",
			nil,
			"問題要求同比或環比",
		)
	}

	elements, err := s.loadElements(ctx, request.TenantID, datasets)
	if err != nil {
		return nil, err
	}

	// The dictionary: an element whose name or alias appears in the
	// question.
	exact := map[string]bool{}
	for _, element := range elements {
		if elementMatchesQuestion(element, request.Question) {
			exact[element.SourceID] = true
		}
	}

	vectorHits := []ElementHit{}
	keywordHits := []ElementHit{}
	if s.retriever != nil {
		// A missing or broken index is not the end of the question: the
		// dictionary still finds the elements whose name the user used.
		vectorHits, err = s.retriever.VectorSearch(ctx, request.TenantID, request.Question, RecallTopK)
		if err != nil {
			logger.Warnf(ctx, "Chat BI vector search over the semantic elements failed: %v", err)
			vectorHits = nil
		}
		keywordHits, err = s.retriever.KeywordSearch(ctx, request.TenantID, request.Question, RecallTopK)
		if err != nil {
			logger.Warnf(ctx, "Chat BI keyword search over the semantic elements failed: %v", err)
			keywordHits = nil
		}
	}

	scores := fuseRecallScores(vectorHits, keywordHits)

	// The candidates are the elements that scored well, plus every element
	// the dictionary found.
	selected := map[string]bool{}
	for sourceID := range exact {
		selected[sourceID] = true
	}
	best := 0.0
	for sourceID, score := range scores {
		if score >= RecallConfidenceThreshold {
			selected[sourceID] = true
		}
		if score > best {
			best = score
		}
	}
	if len(exact) > 0 {
		best = 1.0
	}
	if len(selected) == 0 || (best < RecallConfidenceThreshold && len(exact) == 0) {
		return nil, NewClarifyError(
			s.recallMissMessage(ctx, request.TenantID),
			nil,
			"召回信心不足",
		)
	}

	candidates, err := s.buildCandidates(ctx, request, datasets, elements, selected, exact)
	if err != nil {
		return nil, err
	}
	warnings := []string{}
	if stale, err := s.hasStaleElementIndex(ctx, request.TenantID); err != nil {
		logger.Warnf(ctx, "Chat BI could not check the semantic element index: %v", err)
	} else if stale {
		// The vectors of another model are not comparable, so they are not
		// used. The index has to be rebuilt before the semantic search works
		// again.
		warnings = append(warnings,
			"語義元素索引與目前的向量模型不一致，請重新建立索引。")
	}

	return &RecallResult{
		Candidates: candidates,
		Score:      best,
		ExactMatch: len(exact) > 0,
		Warnings:   warnings,
	}, nil
}

// hasStaleElementIndex reports whether the index holds vectors of another
// embedding model.
//
// Vectors of different models are not comparable, so they are never used.
// The question may still be answered by the dictionary, but the semantic
// search needs the index to be rebuilt.
func (s *ChatBIService) hasStaleElementIndex(ctx context.Context, tenantID uint64) (bool, error) {
	reporter, ok := s.retriever.(StaleIndexReporter)
	if !ok {
		return false, nil
	}
	return reporter.HasStaleIndex(ctx, tenantID)
}

// recallMissMessage explains why the recall found nothing.
//
// The most common reason is not a vague question but an index that was never
// built: without it there is nothing to search but the exact names, and a
// paraphrase does not match. Saying so saves the user from rephrasing a
// question that was fine.
func (s *ChatBIService) recallMissMessage(ctx context.Context, tenantID uint64) string {
	if s.repo != nil {
		count, err := s.repo.CountElementEmbeddings(ctx, tenantID)
		if err == nil && count == 0 {
			return "這個工作區的語意索引尚未建立，請先由管理員建立語意模型並重建索引。"
		}
	}
	return "我沒有把握理解你想問的數字，可以再說明一點嗎？例如用指标的正式名稱或別名。"
}

// semanticElement is one element of the semantic model, with the source id
// the index uses.
type semanticElement struct {
	SourceID   string
	SourceType int16
	DatasetID  string
	BizName    string
	Name       string
	Aliases    []string
	Metric     *types.BiMetric
	Dimension  *types.BiDimension
}

// loadElements reads every metric and dimension of the tenant's datasets.
func (s *ChatBIService) loadElements(
	ctx context.Context, tenantID uint64, datasets []*types.BiDataset,
) ([]semanticElement, error) {
	elements := []semanticElement{}
	for _, dataset := range datasets {
		metrics, err := s.repo.ListMetrics(ctx, tenantID, dataset.ID)
		if err != nil {
			return nil, err
		}
		for _, metric := range metrics {
			elements = append(elements, semanticElement{
				SourceID:   "metric:" + metric.ID,
				SourceType: types.BiElementSourceTypeMetric,
				DatasetID:  dataset.ID,
				BizName:    metric.BizName,
				Name:       metric.Name,
				Aliases:    decodeStringList(metric.Alias),
				Metric:     metric,
			})
		}
		dimensions, err := s.repo.ListDimensions(ctx, tenantID, dataset.ID)
		if err != nil {
			return nil, err
		}
		for _, dimension := range dimensions {
			elements = append(elements, semanticElement{
				SourceID:   "dimension:" + dimension.ID,
				SourceType: types.BiElementSourceTypeDimension,
				DatasetID:  dataset.ID,
				BizName:    dimension.BizName,
				Name:       dimension.Name,
				Aliases:    decodeStringList(dimension.Alias),
				Dimension:  dimension,
			})
		}
	}
	return elements, nil
}

// elementMatchesQuestion reports whether the question mentions the element's
// name or one of its aliases.
func elementMatchesQuestion(element semanticElement, question string) bool {
	normalized := normalizeTerm(question)
	if normalized == "" {
		return false
	}
	names := append([]string{element.Name, element.BizName}, element.Aliases...)
	for _, name := range names {
		normalizedName := normalizeTerm(name)
		if normalizedName == "" {
			continue
		}
		if strings.Contains(normalized, normalizedName) {
			return true
		}
	}
	return false
}

// fuseRecallScores merges the two ranked lists into one normalized score.
//
// The score of an element is the sum of its weighted reciprocal ranks. It is
// divided by the best score the fusion could produce, so the result is a
// number between zero and one that can be compared against a threshold.
func fuseRecallScores(vectorHits, keywordHits []ElementHit) map[string]float64 {
	scores := map[string]float64{}
	add := func(hits []ElementHit, weight float64) {
		for index, hit := range hits {
			rank := index + 1
			scores[hit.SourceID] += weight / float64(recallRRFK+rank)
		}
	}
	add(vectorHits, recallVectorWeight)
	add(keywordHits, recallKeywordWeight)

	bestPossible := (recallVectorWeight + recallKeywordWeight) / float64(recallRRFK+1)
	if bestPossible <= 0 {
		return scores
	}
	for sourceID, score := range scores {
		scores[sourceID] = score / bestPossible
	}
	return scores
}

// buildCandidates turns the selected elements into the candidate set.
//
// The candidate set holds exactly one dataset. When the selected elements
// span two datasets, the question has to say which subject it means.
func (s *ChatBIService) buildCandidates(
	ctx context.Context,
	request RecallRequest,
	datasets []*types.BiDataset,
	elements []semanticElement,
	selected map[string]bool,
	exact map[string]bool,
) (*Candidates, error) {
	bySource := map[string]semanticElement{}
	for _, element := range elements {
		bySource[element.SourceID] = element
	}

	// Order the selected elements by score so the most likely dataset comes
	// first; a question that already named a dataset wins over the score.
	datasetIDs := map[string]bool{}
	chosen := []semanticElement{}
	for sourceID := range selected {
		element, ok := bySource[sourceID]
		if !ok {
			continue
		}
		chosen = append(chosen, element)
		datasetIDs[element.DatasetID] = true
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		if exact[chosen[i].SourceID] != exact[chosen[j].SourceID] {
			return exact[chosen[i].SourceID]
		}
		return chosen[i].SourceID < chosen[j].SourceID
	})

	if request.DatasetID != "" {
		// The user already chose the subject: keep only its elements.
		filtered := chosen[:0]
		for _, element := range chosen {
			if element.DatasetID == request.DatasetID {
				filtered = append(filtered, element)
			}
		}
		chosen = filtered
		datasetIDs = map[string]bool{request.DatasetID: true}
	}

	if len(datasetIDs) > 1 {
		options := []string{}
		for _, dataset := range datasets {
			if datasetIDs[dataset.ID] {
				options = append(options, dataset.Name)
			}
		}
		return nil, NewClarifyError(
			"這個問題同時提到多個語意模型，請先選定要問哪一個。",
			options,
			"候選跨越多個語意模型",
		)
	}
	if len(chosen) == 0 {
		return nil, NewClarifyError(
			"我沒有把握理解你想問的數字，可以再說明一點嗎？", nil, "沒有候選元素")
	}

	datasetID := ""
	for _, element := range chosen {
		datasetID = element.DatasetID
		break
	}
	dataset, err := s.repo.GetDataset(ctx, request.TenantID, datasetID)
	if err != nil {
		return nil, err
	}
	if dataset == nil {
		return nil, NewClarifyError(
			"目前這個工作區還沒有語意模型，請先建立一個再問數。", nil, "找不到語意模型")
	}

	candidates := &Candidates{Dataset: dataset}
	for _, element := range chosen {
		if element.Metric != nil {
			candidates.Metrics = append(candidates.Metrics, element.Metric)
		}
		if element.Dimension != nil {
			candidates.Dimensions = append(candidates.Dimensions, element.Dimension)
		}
	}
	// The time dimension is always part of the candidate set. A question
	// without a time condition still gets the model's default range, and a
	// question with one has to be able to name the time field.
	for _, element := range elements {
		if element.DatasetID != dataset.ID || element.Dimension == nil {
			continue
		}
		if !isTimeDimension(element.Dimension) &&
			element.Dimension.BizName != dataset.PartitionTimeField {
			continue
		}
		if candidates.DimensionByName(element.Dimension.BizName) != nil {
			continue
		}
		candidates.Dimensions = append(candidates.Dimensions, element.Dimension)
	}
	return candidates, nil
}
