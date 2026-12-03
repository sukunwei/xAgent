package bi

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// dimensionRequest is the body of a dimension write.
type dimensionRequest struct {
	DatasetID       string          `json:"dataset_id"`
	Name            string          `json:"name" binding:"required"`
	BizName         string          `json:"biz_name" binding:"required"`
	Description     string          `json:"description"`
	DimType         string          `json:"dim_type"`
	SemanticType    string          `json:"semantic_type"`
	Expr            string          `json:"expr" binding:"required"`
	DataType        string          `json:"data_type"`
	TimeGranularity string          `json:"time_granularity"`
	IsPrimary       bool            `json:"is_primary"`
	Alias           []string        `json:"alias"`
	ValueMap        json.RawMessage `json:"value_map"`
	DefaultValues   []string        `json:"default_values"`
	SortOrder       int             `json:"sort_order"`
	Status          string          `json:"status"`
}

// ListDimensions godoc
// @Summary      列出維度
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "語意模型 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id}/dimensions [get]
func (h *Handler) ListDimensions(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	dimensions, err := h.repo.ListDimensions(c.Request.Context(), tenant, c.Param("id"))
	if err != nil {
		fail(c, err, "failed to list the BI dimensions")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dimensions})
}

// CreateDimension godoc
// @Summary      建立維度
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        id       path      string            true  "語意模型 ID"
// @Param        request  body      dimensionRequest  true  "維度"
// @Success      201      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id}/dimensions [post]
func (h *Handler) CreateDimension(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request dimensionRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	datasetID := request.DatasetID
	if datasetID == "" {
		datasetID = c.Param("id")
	}
	dimension := &types.BiDimension{
		TenantID:        tenant,
		DatasetID:       datasetID,
		Name:            request.Name,
		BizName:         request.BizName,
		Description:     request.Description,
		DimType:         request.DimType,
		SemanticType:    request.SemanticType,
		Expr:            request.Expr,
		DataType:        request.DataType,
		TimeGranularity: request.TimeGranularity,
		IsPrimary:       request.IsPrimary,
		Alias:           types.JSON(jsonArray(request.Alias)),
		ValueMap:        types.JSON(jsonObject(request.ValueMap)),
		DefaultValues:   types.JSON(jsonArray(request.DefaultValues)),
		SortOrder:       request.SortOrder,
		Status:          request.Status,
	}
	normalizeDimension(dimension)
	if err := chatbi.ValidateDimensionDefinition(dimension); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if err := h.repo.CreateDimension(c.Request.Context(), dimension); err != nil {
		fail(c, err, "failed to create the BI dimension")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": dimension})
}

// UpdateDimension godoc
// @Summary      更新維度
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        id       path      string            true  "維度 ID"
// @Param        request  body      dimensionRequest  true  "維度"
// @Success      200      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/dimensions/{id} [put]
func (h *Handler) UpdateDimension(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request dimensionRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	existing, err := h.repo.GetDimension(c.Request.Context(), tenant, c.Param("id"))
	if err != nil {
		fail(c, err, "failed to read the BI dimension")
		return
	}
	if existing == nil {
		_ = c.Error(errors.NewNotFoundError("BI dimension not found"))
		return
	}
	dimension := &types.BiDimension{
		ID:              existing.ID,
		TenantID:        tenant,
		DatasetID:       existing.DatasetID,
		Name:            request.Name,
		BizName:         request.BizName,
		Description:     request.Description,
		DimType:         request.DimType,
		SemanticType:    request.SemanticType,
		Expr:            request.Expr,
		DataType:        request.DataType,
		TimeGranularity: request.TimeGranularity,
		IsPrimary:       request.IsPrimary,
		Alias:           types.JSON(jsonArray(request.Alias)),
		ValueMap:        types.JSON(jsonObject(request.ValueMap)),
		DefaultValues:   types.JSON(jsonArray(request.DefaultValues)),
		SortOrder:       request.SortOrder,
		Status:          request.Status,
	}
	normalizeDimension(dimension)
	if err := chatbi.ValidateDimensionDefinition(dimension); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if err := h.repo.UpdateDimension(c.Request.Context(), tenant, dimension); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI dimension not found"))
			return
		}
		fail(c, err, "failed to update the BI dimension")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI dimension updated"})
}

// DeleteDimension godoc
// @Summary      刪除維度
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "維度 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/dimensions/{id} [delete]
func (h *Handler) DeleteDimension(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	if err := h.repo.DeleteDimension(c.Request.Context(), tenant, c.Param("id")); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI dimension not found"))
			return
		}
		fail(c, err, "failed to delete the BI dimension")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI dimension deleted"})
}

// normalizeDimension fills in the values a request left out.
func normalizeDimension(dimension *types.BiDimension) {
	if dimension.DimType == "" {
		dimension.DimType = types.BiDimTypeCategorical
	}
	if dimension.SemanticType == "" {
		dimension.SemanticType = types.BiSemanticTypeCategory
	}
	if dimension.Status == "" {
		dimension.Status = types.BiStatusActive
	}
}

// relationRequest is the body of a relation write.
type relationRequest struct {
	FromDatasetID  string          `json:"from_dataset_id" binding:"required"`
	ToDatasetID    string          `json:"to_dataset_id" binding:"required"`
	JoinType       string          `json:"join_type"`
	JoinConditions json.RawMessage `json:"join_conditions"`
	Description    string          `json:"description"`
}

// ListRelations godoc
// @Summary      列出模型關係
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "語意模型 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id}/relations [get]
func (h *Handler) ListRelations(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	relations, err := h.repo.ListRelations(c.Request.Context(), tenant, c.Param("id"))
	if err != nil {
		fail(c, err, "failed to list the BI relations")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": relations})
}

// CreateRelation godoc
// @Summary      建立模型關係
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        request  body      relationRequest  true  "模型關係"
// @Success      201      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/relations [post]
func (h *Handler) CreateRelation(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request relationRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	relation := &types.BiRelation{
		TenantID:       tenant,
		FromDatasetID:  request.FromDatasetID,
		ToDatasetID:    request.ToDatasetID,
		JoinType:       request.JoinType,
		JoinConditions: types.JSON(jsonObject(request.JoinConditions)),
		Description:    request.Description,
	}
	if err := h.repo.CreateRelation(c.Request.Context(), relation); err != nil {
		fail(c, err, "failed to create the BI relation")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": relation})
}

// UpdateRelation godoc
// @Summary      更新模型關係
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        id       path      string           true  "模型關係 ID"
// @Param        request  body      relationRequest  true  "模型關係"
// @Success      200      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/relations/{id} [put]
func (h *Handler) UpdateRelation(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request relationRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	relation := &types.BiRelation{
		ID:             c.Param("id"),
		TenantID:       tenant,
		FromDatasetID:  request.FromDatasetID,
		ToDatasetID:    request.ToDatasetID,
		JoinType:       request.JoinType,
		JoinConditions: types.JSON(jsonObject(request.JoinConditions)),
		Description:    request.Description,
	}
	if err := h.repo.UpdateRelation(c.Request.Context(), tenant, relation); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI relation not found"))
			return
		}
		fail(c, err, "failed to update the BI relation")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI relation updated"})
}

// DeleteRelation godoc
// @Summary      刪除模型關係
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "模型關係 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/relations/{id} [delete]
func (h *Handler) DeleteRelation(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	if err := h.repo.DeleteRelation(c.Request.Context(), tenant, c.Param("id")); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI relation not found"))
			return
		}
		fail(c, err, "failed to delete the BI relation")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI relation deleted"})
}
