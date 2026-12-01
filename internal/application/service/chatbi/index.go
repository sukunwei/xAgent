package chatbi

import (
	"context"
	"fmt"

	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
)

// The vector index of the semantic elements.
//
// The index is built here rather than with the shared helper, because that
// helper hard codes the embeddings table, its index name and its lock key.
// The shared helper stays untouched: it manages the index of the knowledge
// embeddings, and a change there would affect every knowledge base.

// EnsureElementHNSWIndex makes sure the vector index of the given width
// exists.
//
// The width is not known at migration time: it depends on the tenant's
// embedding model. The index is therefore built when the index is written,
// with the width that was actually used.
func EnsureElementHNSWIndex(ctx context.Context, db *gorm.DB, dimension int) (string, error) {
	if db == nil {
		return "", fmt.Errorf("chatbi: database handle is nil")
	}
	if dimension <= 0 {
		return "", fmt.Errorf("chatbi: invalid vector dimension %d", dimension)
	}
	name := fmt.Sprintf("bi_element_embedding_hnsw_%d", dimension)

	exists, err := elementHNSWIndexExists(ctx, db, name)
	if err != nil {
		return "", err
	}
	if exists {
		return name, nil
	}

	statement := fmt.Sprintf(`
CREATE INDEX IF NOT EXISTS %s ON bi_element_embedding
    USING hnsw ((embedding::halfvec(%d)) halfvec_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE (dimension = %d)`, name, dimension, dimension)
	if err := db.WithContext(ctx).Exec(statement).Error; err != nil {
		return "", fmt.Errorf("chatbi: build the vector index: %w", err)
	}
	return name, nil
}

// elementHNSWIndexExists reports whether the index is there and usable.
//
// An index that exists but is not valid is the leftover of a build that did
// not finish; it is dropped and rebuilt.
func elementHNSWIndexExists(ctx context.Context, db *gorm.DB, name string) (bool, error) {
	var row struct {
		Name  string
		Valid bool
	}
	err := db.WithContext(ctx).Raw(`
SELECT i.relname AS name,
       COALESCE(n.indisvalid, false) AS valid
FROM pg_class i
JOIN pg_index n ON n.indexrelid = i.oid
WHERE i.relname = ?`, name).Scan(&row).Error
	if err != nil {
		return false, fmt.Errorf("chatbi: look for the vector index: %w", err)
	}
	if row.Name == "" {
		return false, nil
	}
	if row.Valid {
		return true, nil
	}
	if err := db.WithContext(ctx).Exec("DROP INDEX IF EXISTS " + name).Error; err != nil {
		return false, fmt.Errorf("chatbi: drop the unfinished vector index: %w", err)
	}
	return false, nil
}

// halfVector turns a vector into the value the database stores.
func halfVector(vector []float32) pgvector.HalfVector {
	return pgvector.NewHalfVector(vector)
}
