package chatbi_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
)

// fakeEmbedder is an embedder with a fixed model and dimension.
type fakeEmbedder struct {
	modelID string
}

func (e fakeEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return []float32{0.1, 0.2, 0.3}, nil
}

func (e fakeEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for range texts {
		out = append(out, []float32{0.1, 0.2, 0.3})
	}
	return out, nil
}

func (e fakeEmbedder) GetModelName() string { return e.modelID }

func (e fakeEmbedder) GetDimensions() int { return 3 }

func (e fakeEmbedder) GetModelID() string { return e.modelID }

// fakeEmbedderProvider hands out one embedder.
type fakeEmbedderProvider struct {
	embedder chatbi.Embedder
}

func (p fakeEmbedderProvider) EmbedderForTenant(_ context.Context, _ uint64) (chatbi.Embedder, error) {
	return p.embedder, nil
}

// The vectors of another embedding model are not comparable, so they are
// never used. The index has to be rebuilt before the semantic search works
// again, and the module says so.
func TestTheIndexOfAnotherModelIsReportedAsStale(t *testing.T) {
	dsn := os.Getenv("WEKNORA_BI_TEST_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_BI_TEST_DSN is not set; skipping the database test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)

	ctx := context.Background()
	require.NoError(t, db.Exec("DELETE FROM bi_element_embedding WHERE tenant_id = ?", 4242).Error)
	require.NoError(t, db.Exec(`INSERT INTO bi_element_embedding
		(tenant_id, source_id, source_type, content, embedding_model_id, dimension)
		VALUES (4242, 'metric:stale', 1, 'stale', 'model-old', 3)`).Error)
	defer func() {
		_ = db.Exec("DELETE FROM bi_element_embedding WHERE tenant_id = ?", 4242).Error
	}()

	retriever := chatbi.NewElementRetriever(db, fakeEmbedderProvider{
		embedder: fakeEmbedder{modelID: "model-new"},
	})
	reporter, ok := retriever.(chatbi.StaleIndexReporter)
	require.True(t, ok, "the retrieval has to be able to report a stale index")

	stale, err := reporter.HasStaleIndex(ctx, 4242)
	require.NoError(t, err)
	require.True(t, stale, "the index of another model has to be reported as stale")

	// An index of the current model is not stale.
	require.NoError(t, db.Exec(`UPDATE bi_element_embedding
		SET embedding_model_id = 'model-new' WHERE tenant_id = 4242`).Error)
	stale, err = reporter.HasStaleIndex(ctx, 4242)
	require.NoError(t, err)
	require.False(t, stale)
}

// The migration does not fix the vector dimension.
//
// The dimension follows the tenant's embedding model, so a constant in the
// migration would be wrong for every tenant that does not use that model.
func TestTheMigrationDoesNotFixTheVectorDimension(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(
		repoRoot(t), "migrations", "bi", "000002_bi_element_embedding.up.sql"))
	require.NoError(t, err)

	text := strings.ToLower(string(source))
	require.NotContains(t, text, "using hnsw",
		"the vector index is built when the index is written, not by the migration")
	require.Contains(t, text, "chinese_lindera",
		"the keyword index uses the tokenizer the knowledge embeddings use")
}
