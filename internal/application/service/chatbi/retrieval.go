package chatbi

import (
	"context"
	"fmt"
	"sync"

	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// Embedder is the part of the embedding model the module needs.
//
// It is the embedding.Embedder interface of the models package, narrowed to
// what retrieval uses so the module can be tested without a model server.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	BatchEmbed(ctx context.Context, texts []string) ([][]float32, error)
	GetModelName() string
	GetDimensions() int
	GetModelID() string
}

// EmbedderProvider returns the embedder of a tenant's default embedding
// model.
type EmbedderProvider interface {
	EmbedderForTenant(ctx context.Context, tenantID uint64) (Embedder, error)
}

// keywordScoreFunctionSQL probes for the function that scores a BM25 index.
const keywordScoreFunctionSQL = `
SELECT CASE
    WHEN to_regprocedure('paradedb.score(anyelement)') IS NOT NULL THEN 'paradedb.score'
    WHEN to_regprocedure('pgsearch.score(anyelement)') IS NOT NULL THEN 'pgsearch.score'
    ELSE ''
END AS score_function`

// pgElementRetriever searches the semantic element index.
//
// It is the module's own retrieval: it reads the bi_element_embedding table
// with its own queries instead of borrowing the knowledge base repository,
// whose SQL is bound to the embeddings table and its knowledge columns.
type pgElementRetriever struct {
	db        *gorm.DB
	embedders EmbedderProvider

	mu                 sync.Mutex
	keywordScoreFunc   string
	keywordScoreFailed bool
}

// NewElementRetriever creates the retrieval over the semantic element index.
func NewElementRetriever(db *gorm.DB, embedders EmbedderProvider) ElementRetriever {
	return &pgElementRetriever{db: db, embedders: embedders}
}

// VectorSearch finds the elements whose description is closest to the
// question.
func (r *pgElementRetriever) VectorSearch(
	ctx context.Context, tenantID uint64, question string, topK int,
) ([]ElementHit, error) {
	if r.embedders == nil {
		return nil, nil
	}
	embedder, err := r.embedders.EmbedderForTenant(ctx, tenantID)
	if err != nil {
		// A tenant without an embedding model still gets the dictionary and
		// keyword results; the vector part is simply missing.
		logger.Warnf(ctx, "Chat BI has no embedding model for tenant %d: %v", tenantID, err)
		return nil, nil
	}
	vector, err := embedder.Embed(ctx, question)
	if err != nil {
		return nil, fmt.Errorf("embed the question: %w", err)
	}
	if len(vector) == 0 {
		return nil, nil
	}

	query := `
SELECT source_id, source_type, 1 - (embedding <=> $1::halfvec) AS score
FROM bi_element_embedding
WHERE tenant_id = $2
  AND dimension = $3
  AND embedding_model_id = $4
ORDER BY embedding <=> $1::halfvec
LIMIT $5`

	var rows []struct {
		SourceID   string
		SourceType int16
		Score      float64
	}
	err = r.db.WithContext(ctx).Raw(query,
		pgvector.NewHalfVector(vector),
		tenantID,
		len(vector),
		embedder.GetModelID(),
		topK,
	).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("vector search over the semantic elements: %w", err)
	}

	hits := make([]ElementHit, 0, len(rows))
	for _, row := range rows {
		hits = append(hits, ElementHit{
			SourceID:   row.SourceID,
			SourceType: row.SourceType,
			Score:      row.Score,
		})
	}
	return hits, nil
}

// KeywordSearch finds the elements whose description mentions the words of
// the question.
func (r *pgElementRetriever) KeywordSearch(
	ctx context.Context, tenantID uint64, question string, topK int,
) ([]ElementHit, error) {
	scoreFunction, err := r.keywordScoreFunction(ctx)
	if err != nil {
		return nil, err
	}

	query := fmt.Sprintf(`
SELECT source_id, source_type, %s(id) AS score
FROM bi_element_embedding
WHERE tenant_id = ?
  AND content ||| ?
ORDER BY score DESC
LIMIT ?`, scoreFunction)

	var rows []struct {
		SourceID   string
		SourceType int16
		Score      float64
	}
	err = r.db.WithContext(ctx).Raw(query, tenantID, question, topK).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("keyword search over the semantic elements: %w", err)
	}

	hits := make([]ElementHit, 0, len(rows))
	for _, row := range rows {
		hits = append(hits, ElementHit{
			SourceID:   row.SourceID,
			SourceType: row.SourceType,
			Score:      row.Score,
		})
	}
	return hits, nil
}

// HasStaleIndex reports whether the index holds vectors of another
// embedding model.
//
// The vectors are not used in that case: they are not comparable with the
// ones the current model produces. The question may still be answered by the
// dictionary, but the semantic search needs the index to be rebuilt.
func (r *pgElementRetriever) HasStaleIndex(ctx context.Context, tenantID uint64) (bool, error) {
	if r.embedders == nil {
		return false, nil
	}
	embedder, err := r.embedders.EmbedderForTenant(ctx, tenantID)
	if err != nil {
		// Without an embedding model there is nothing to compare with.
		return false, nil
	}
	var count int64
	err = r.db.WithContext(ctx).Model(&types.BiElementEmbedding{}).
		Where("tenant_id = ? AND embedding_model_id <> ?", tenantID, embedder.GetModelID()).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("look for vectors of another model: %w", err)
	}
	return count > 0, nil
}

// keywordScoreFunction finds the function that scores the BM25 index.
//
// The extension is called paradedb in one version and pgsearch in another,
// so the name is probed once and remembered.
func (r *pgElementRetriever) keywordScoreFunction(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keywordScoreFunc != "" {
		return r.keywordScoreFunc, nil
	}
	if r.keywordScoreFailed {
		return "", fmt.Errorf(
			"the semantic element keyword search needs paradedb.score or pgsearch.score")
	}

	var row struct {
		ScoreFunction string
	}
	if err := r.db.WithContext(ctx).Raw(keywordScoreFunctionSQL).Scan(&row).Error; err != nil {
		r.keywordScoreFailed = true
		return "", fmt.Errorf("detect the keyword score function: %w", err)
	}
	switch row.ScoreFunction {
	case "paradedb.score", "pgsearch.score":
		r.keywordScoreFunc = row.ScoreFunction
		return r.keywordScoreFunc, nil
	default:
		r.keywordScoreFailed = true
		return "", fmt.Errorf(
			"the semantic element keyword search needs paradedb.score or pgsearch.score")
	}
}
