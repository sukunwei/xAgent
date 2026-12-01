package chatbi

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// The semantic element index is built by hand, not by a schedule.
//
// A portfolio-sized semantic model holds tens to hundreds of elements, so a
// full rebuild costs less than a second and there is nothing to schedule.
// Building it when the model changes also removes the failure mode where the
// index and the model disagree.

// ReindexResult reports what a reindex did.
type ReindexResult struct {
	// DatasetID is the semantic model that was reindexed.
	DatasetID string `json:"dataset_id"`
	// Elements is how many elements were indexed.
	Elements int `json:"elements"`
	// Dimension is the width of the vectors.
	Dimension int `json:"dimension"`
	// ModelID is the embedding model that produced the vectors.
	ModelID string `json:"model_id"`
	// IndexName is the vector index that serves the search.
	IndexName string `json:"index_name"`
}

// Reindex rebuilds the retrieval index of one semantic model.
//
// Every metric and dimension gets a sentence that says what it means. The
// sentence is what the keyword index searches and what the vector index
// compares, so it has to carry the name, the aliases, the unit and the
// aggregation: a user asks in words, not in technical names.
func (s *ChatBIService) Reindex(ctx context.Context, tenantID uint64, datasetID string) (*ReindexResult, error) {
	dataset, err := s.repo.GetDataset(ctx, tenantID, datasetID)
	if err != nil {
		return nil, err
	}
	if dataset == nil {
		return nil, fmt.Errorf("semantic model %s not found", datasetID)
	}
	metrics, err := s.repo.ListMetrics(ctx, tenantID, datasetID)
	if err != nil {
		return nil, err
	}
	dimensions, err := s.repo.ListDimensions(ctx, tenantID, datasetID)
	if err != nil {
		return nil, err
	}

	descriptions := []string{}
	sources := []string{}
	for _, metric := range metrics {
		descriptions = append(descriptions, describeMetric(metric))
		sources = append(sources, "metric:"+metric.ID)
	}
	for _, dimension := range dimensions {
		descriptions = append(descriptions, describeDimension(dimension))
		sources = append(sources, "dimension:"+dimension.ID)
	}

	result := &ReindexResult{DatasetID: datasetID, Elements: len(descriptions)}
	if len(descriptions) == 0 {
		// Nothing to index: drop the rows of the sources that are gone.
		if err := s.repo.ReplaceElementEmbeddings(ctx, tenantID, sources, nil); err != nil {
			return nil, err
		}
		return result, nil
	}

	embedder, err := s.EmbedderForTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	vectors, err := embedder.BatchEmbed(ctx, descriptions)
	if err != nil {
		return nil, fmt.Errorf("the element descriptions could not be embedded: %w", err)
	}
	if len(vectors) != len(descriptions) {
		return nil, fmt.Errorf("the embedding model returned %d vectors for %d elements",
			len(vectors), len(descriptions))
	}
	dimension := 0
	for _, vector := range vectors {
		if len(vector) > dimension {
			dimension = len(vector)
		}
	}
	if dimension == 0 {
		return nil, fmt.Errorf("the embedding model returned empty vectors")
	}

	rows := make([]*types.BiElementEmbedding, 0, len(descriptions))
	for index, description := range descriptions {
		rows = append(rows, &types.BiElementEmbedding{
			TenantID:         tenantID,
			SourceID:         sources[index],
			SourceType:       sourceTypeOf(sources[index]),
			Content:          description,
			EmbeddingModelID: embedder.GetModelID(),
			Dimension:        dimension,
			Embedding:        halfVector(vectors[index]),
		})
	}
	if err := s.repo.ReplaceElementEmbeddings(ctx, tenantID, sources, rows); err != nil {
		return nil, err
	}

	indexName, err := EnsureElementHNSWIndex(ctx, s.db, dimension)
	if err != nil {
		// The rows are written; the index is a performance detail. A missing
		// index makes the search slower, not wrong.
		logger.Warnf(ctx, "Chat BI could not build the vector index: %v", err)
	}
	result.Dimension = dimension
	result.ModelID = embedder.GetModelID()
	result.IndexName = indexName
	return result, nil
}

// describeMetric writes the sentence that describes a metric.
func describeMetric(metric *types.BiMetric) string {
	parts := []string{metric.BizName}
	if metric.Name != "" {
		parts = append(parts, metric.Name)
	}
	if aliases := decodeStringList(metric.Alias); len(aliases) > 0 {
		parts = append(parts, "別名："+strings.Join(aliases, "、"))
	}
	if metric.Unit != "" {
		parts = append(parts, "單位："+metric.Unit)
	}
	if metric.DefineType == types.BiDefineTypeMeasure && metric.Agg != "" {
		parts = append(parts, "聚合："+metric.Agg)
	}
	if metric.Description != "" {
		parts = append(parts, metric.Description)
	}
	return strings.Join(parts, "｜")
}

// describeDimension writes the sentence that describes a dimension.
func describeDimension(dimension *types.BiDimension) string {
	parts := []string{dimension.BizName}
	if dimension.Name != "" {
		parts = append(parts, dimension.Name)
	}
	if aliases := decodeStringList(dimension.Alias); len(aliases) > 0 {
		parts = append(parts, "別名："+strings.Join(aliases, "、"))
	}
	if dimension.DimType == types.BiDimTypeTime || dimension.DimType == types.BiDimTypePartitionTime {
		parts = append(parts, "時間欄位")
	}
	if dimension.Description != "" {
		parts = append(parts, dimension.Description)
	}
	return strings.Join(parts, "｜")
}

// sourceTypeOf reads the source type out of a source id.
func sourceTypeOf(sourceID string) int16 {
	if strings.HasPrefix(sourceID, "metric:") {
		return types.BiElementSourceTypeMetric
	}
	return types.BiElementSourceTypeDimension
}
