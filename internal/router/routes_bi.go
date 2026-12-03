package router

import (
	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/handler/bi"
)

// RegisterBIRoutes registers the semantic layer management routes.
//
// The semantic layer is a workspace setting, not a knowledge base resource:
// the datasources hold the credentials of an external business database, and
// the metrics hold the meaning of a number. It is therefore an administrator
// surface, and reading it needs no more than a viewer.
//
// The routes are registered on the plain group on purpose. An API key may
// only reach a route whose policy was declared with apiKeyGroup, and
// assertAPIKeyPoliciesMatchRoutes panics at startup when a declared policy
// has no route. Registering the routes without a declaration keeps the
// default-deny behaviour for API keys without that risk.
//
// Should the endpoints be opened to API keys later, the group has to be
// wrapped with apiKeyGroup and the declared policy has to match the routes
// that actually exist.
func RegisterBIRoutes(v1 *gin.RouterGroup, h *bi.Handler, g *rbacGuards) {
	biRoutes := v1.Group("/bi")
	{
		// Datasources hold the credentials of an external database, so
		// managing them needs an administrator.
		biRoutes.GET("/datasources", g.Admin(), h.ListDatasources)
		biRoutes.POST("/datasources", g.Admin(), h.CreateDatasource)
		biRoutes.PUT("/datasources/:id", g.Admin(), h.UpdateDatasource)
		biRoutes.DELETE("/datasources/:id", g.Admin(), h.DeleteDatasource)
		biRoutes.POST("/datasources/:id/test", g.Admin(), h.TestDatasource)

		// Datasets, metrics and dimensions describe what can be asked.
		biRoutes.GET("/datasets", g.Viewer(), h.ListDatasets)
		biRoutes.POST("/datasets", g.Admin(), h.CreateDataset)
		biRoutes.PUT("/datasets/:id", g.Admin(), h.UpdateDataset)
		biRoutes.DELETE("/datasets/:id", g.Admin(), h.DeleteDataset)
		biRoutes.POST("/datasets/:id/reindex", g.Admin(), h.ReindexDataset)

		biRoutes.GET("/datasets/:id/metrics", g.Viewer(), h.ListMetrics)
		biRoutes.POST("/datasets/:id/metrics", g.Admin(), h.CreateMetric)
		biRoutes.PUT("/metrics/:id", g.Admin(), h.UpdateMetric)
		biRoutes.DELETE("/metrics/:id", g.Admin(), h.DeleteMetric)

		biRoutes.GET("/datasets/:id/dimensions", g.Viewer(), h.ListDimensions)
		biRoutes.POST("/datasets/:id/dimensions", g.Admin(), h.CreateDimension)
		biRoutes.PUT("/dimensions/:id", g.Admin(), h.UpdateDimension)
		biRoutes.DELETE("/dimensions/:id", g.Admin(), h.DeleteDimension)

		biRoutes.GET("/datasets/:id/relations", g.Viewer(), h.ListRelations)
		biRoutes.POST("/relations", g.Admin(), h.CreateRelation)
		biRoutes.PUT("/relations/:id", g.Admin(), h.UpdateRelation)
		biRoutes.DELETE("/relations/:id", g.Admin(), h.DeleteRelation)
	}
}
