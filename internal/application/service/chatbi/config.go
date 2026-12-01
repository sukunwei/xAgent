package chatbi

import (
	"context"
	"os"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// ChatBIEnabledEnvVar is the feature flag that turns the question-answering
// capability on.
//
// The flag is read here rather than from the shared configuration struct on
// purpose: adding a field to that struct would make every upstream merge
// touch a shared file, and the Chat BI module has to survive those merges
// without anyone remembering to re-add the field.
const ChatBIEnabledEnvVar = "CHATBI_ENABLED"

// Enabled reports whether the feature flag allows the module to run.
//
// An unset flag means off: a deployment that has never heard of Chat BI must
// not start answering questions nobody asked for.
func Enabled() bool {
	raw := strings.TrimSpace(os.Getenv(ChatBIEnabledEnvVar))
	if raw == "" {
		return false
	}
	switch strings.ToLower(raw) {
	case "1", "true", "yes", "on", "enabled":
		return true
	case "0", "false", "no", "off", "disabled":
		return false
	default:
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return false
		}
		return parsed
	}
}

// Availability describes whether the Chat BI module can run in this
// deployment.
type Availability struct {
	// FlagOn is the value of the feature flag.
	FlagOn bool
	// DialectSupported is false when the database cannot hold the semantic
	// layer, which is the case for the Lite (SQLite) edition.
	DialectSupported bool
	// TablesExist is false when the semantic layer has not been migrated
	// yet.
	TablesExist bool
}

// Active reports whether the module may serve questions.
//
// All three conditions have to hold: the operator turned the feature on, the
// database can hold the semantic layer, and the semantic layer is there.
func (a Availability) Active() bool {
	return a.FlagOn && a.DialectSupported && a.TablesExist
}

// Reason explains, in one sentence, why the module is inactive.
func (a Availability) Reason() string {
	switch {
	case !a.FlagOn:
		return "Chat BI is disabled (" + ChatBIEnabledEnvVar + " is not set)"
	case !a.DialectSupported:
		return "Chat BI needs PostgreSQL; this deployment uses another database"
	case !a.TablesExist:
		return "the Chat BI semantic layer has not been migrated"
	default:
		return ""
	}
}

// Setup prepares the module and reports what it can do.
//
// It applies the BI migrations on a database that can hold them, and then
// detects what the deployment supports. A database that cannot hold the
// semantic layer is not an error: the module stays switched off and the rest
// of the application keeps working.
func Setup(ctx context.Context, db *gorm.DB) Availability {
	if db == nil {
		return Availability{FlagOn: Enabled()}
	}
	if supportsSemanticLayer(db) {
		if err := RunMigrations(ctx, db); err != nil {
			logger.Warnf(ctx, "Chat BI migrations could not be applied: %v", err)
		}
	}
	availability := Detect(ctx, db)
	if availability.Active() {
		logger.Infof(ctx, "Chat BI is available")
	} else {
		logger.Infof(ctx, "Chat BI is switched off: %s", availability.Reason())
	}
	return availability
}

// Detect reports whether the module can run against the given database.
//
// It never fails. A database that cannot host the semantic layer is a
// configuration fact, not an error: the Lite edition must keep working with
// the module switched off.
func Detect(ctx context.Context, db *gorm.DB) Availability {
	availability := Availability{FlagOn: Enabled()}

	if db == nil {
		return availability
	}
	if !supportsSemanticLayer(db) {
		return availability
	}
	availability.DialectSupported = true

	migrator := db.Migrator()
	if migrator.HasTable(&types.BiDataset{}) && migrator.HasTable(&types.BiElementEmbedding{}) {
		availability.TablesExist = true
	} else {
		logger.Infof(ctx, "Chat BI semantic layer tables are missing")
	}
	return availability
}

// supportsSemanticLayer reports whether the database can hold the semantic
// layer. The layer needs pgvector's halfvec and ParadeDB's bm25, which only
// PostgreSQL provides.
func supportsSemanticLayer(db *gorm.DB) bool {
	if db.Dialector == nil {
		return false
	}
	return db.Dialector.Name() == "postgres"
}
