// Package bi holds the HTTP handlers of the Chat BI semantic layer.
//
// The semantic layer is a tenant-level setting: the datasources, the
// semantic models, the metrics and the dimensions of one workspace. The
// handlers read and write them through the repository, which filters on the
// tenant of the request.
package bi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Handler serves the semantic layer management endpoints.
type Handler struct {
	repo    interfaces.BiSemanticLayerRepository
	service *chatbi.ChatBIService
}

// NewHandler creates the handler.
func NewHandler(
	repo interfaces.BiSemanticLayerRepository,
	service *chatbi.ChatBIService,
) *Handler {
	return &Handler{repo: repo, service: service}
}

// tenantID reads the tenant of the request.
func tenantID(c *gin.Context) (uint64, bool) {
	value, exists := c.Get(types.TenantIDContextKey.String())
	if !exists {
		return 0, false
	}
	tenant, ok := value.(uint64)
	return tenant, ok
}

// requireTenant reads the tenant of the request or refuses the request.
func requireTenant(c *gin.Context) (uint64, bool) {
	tenant, ok := tenantID(c)
	if !ok {
		_ = c.Error(errors.NewUnauthorizedError("Unauthorized"))
		return 0, false
	}
	return tenant, true
}

// notImplemented refuses a request when the module is switched off.
//
// The Lite edition cannot hold the semantic layer, so the endpoints answer
// with "not implemented" instead of failing. The rest of the application
// keeps working.
func notImplemented(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{
		"success": false,
		"message": "Chat BI is not available in this deployment",
	})
}

// unavailable refuses a request when the module is switched off for a reason
// other than the database.
func (h *Handler) unavailable(c *gin.Context) bool {
	if h.service == nil || !h.service.Availability().Active() {
		notImplemented(c)
		return true
	}
	return false
}

// fail turns an error into an HTTP error.
func fail(c *gin.Context, err error, message string) {
	logger.ErrorWithFields(c.Request.Context(), err, nil)
	_ = c.Error(errors.NewInternalServerError(message))
}
