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

// datasetRequest is the body of a dataset write.
type datasetRequest struct {
	DatasourceID       string          `json:"datasource_id" binding:"required"`
	Name               string          `json:"name" binding:"required"`
	BizName            string          `json:"biz_name" binding:"required"`
	Domain             string          `json:"domain"`
	Description        string          `json:"description"`
	ModelType          string          `json:"model_type"`
	TableName          string          `json:"table_name" binding:"required"`
	SchemaName         string          `json:"schema_name"`
	PrimaryKeys        []string        `json:"primary_keys"`
	PartitionTimeField string          `json:"partition_time_field"`
	DefaultTimeRange   json.RawMessage `json:"default_time_range"`
	RowLimit           int             `json:"row_limit"`
	Status             string          `json:"status"`
}

// normalizeDataset fills in the values a request left out.
//
// A request that names only what it wants to change should not have to
// repeat the defaults, and a dataset that arrives without a model type would
// fail the validation for the wrong reason.
func normalizeDataset(dataset *types.BiDataset) {
	if dataset.ModelType == "" {
		dataset.ModelType = "table_query"
	}
	if dataset.SchemaName == "" {
		dataset.SchemaName = "public"
	}
	if dataset.RowLimit == 0 {
		dataset.RowLimit = 1000
	}
	if dataset.Status == "" {
		dataset.Status = types.BiStatusActive
	}
}

// ListDatasets godoc
// @Summary      列出語意模型
// @Tags         BI
// @Produce      json
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets [get]
func (h *Handler) ListDatasets(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	datasets, err := h.repo.ListDatasets(c.Request.Context(), tenant)
	if err != nil {
		fail(c, err, "failed to list the BI datasets")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": datasets})
}

// CreateDataset godoc
// @Summary      建立語意模型
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        request  body      datasetRequest  true  "語意模型"
// @Success      201      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets [post]
func (h *Handler) CreateDataset(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request datasetRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	dataset := &types.BiDataset{
		TenantID:           tenant,
		DatasourceID:       request.DatasourceID,
		Name:               request.Name,
		BizName:            request.BizName,
		Domain:             request.Domain,
		Description:        request.Description,
		ModelType:          request.ModelType,
		PhysicalTable:      request.TableName,
		SchemaName:         request.SchemaName,
		PrimaryKeys:        types.JSON(jsonArray(request.PrimaryKeys)),
		PartitionTimeField: request.PartitionTimeField,
		DefaultTimeRange:   types.JSON(jsonObject(request.DefaultTimeRange)),
		RowLimit:           request.RowLimit,
		Status:             request.Status,
	}
	normalizeDataset(dataset)
	if err := chatbi.ValidateDatasetDefinition(dataset); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if err := h.repo.CreateDataset(c.Request.Context(), dataset); err != nil {
		fail(c, err, "failed to create the BI dataset")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": dataset})
}

// UpdateDataset godoc
// @Summary      更新語意模型
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        id       path      string          true  "語意模型 ID"
// @Param        request  body      datasetRequest  true  "語意模型"
// @Success      200      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id} [put]
func (h *Handler) UpdateDataset(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request datasetRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	dataset := &types.BiDataset{
		ID:                 c.Param("id"),
		TenantID:           tenant,
		DatasourceID:       request.DatasourceID,
		Name:               request.Name,
		BizName:            request.BizName,
		Domain:             request.Domain,
		Description:        request.Description,
		ModelType:          request.ModelType,
		PhysicalTable:      request.TableName,
		SchemaName:         request.SchemaName,
		PrimaryKeys:        types.JSON(jsonArray(request.PrimaryKeys)),
		PartitionTimeField: request.PartitionTimeField,
		DefaultTimeRange:   types.JSON(jsonObject(request.DefaultTimeRange)),
		RowLimit:           request.RowLimit,
		Status:             request.Status,
	}
	normalizeDataset(dataset)
	if err := chatbi.ValidateDatasetDefinition(dataset); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if err := h.repo.UpdateDataset(c.Request.Context(), tenant, dataset); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI dataset not found"))
			return
		}
		fail(c, err, "failed to update the BI dataset")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI dataset updated"})
}

// DeleteDataset godoc
// @Summary      刪除語意模型
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "語意模型 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id} [delete]
func (h *Handler) DeleteDataset(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	if err := h.repo.DeleteDataset(c.Request.Context(), tenant, c.Param("id")); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI dataset not found"))
			return
		}
		fail(c, err, "failed to delete the BI dataset")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI dataset deleted"})
}

// ReindexDataset godoc
// @Summary      重建語意模型索引
// @Description  為語意模型的指標與維度產生描述、向量與檢索索引。
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "語意模型 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id}/reindex [post]
func (h *Handler) ReindexDataset(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	result, err := h.service.Reindex(c.Request.Context(), tenant, c.Param("id"))
	if err != nil {
		fail(c, err, "failed to reindex the BI dataset")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

// jsonArray renders a list as JSON, falling back to an empty list.
func jsonArray(values []string) []byte {
	if len(values) == 0 {
		return []byte(`[]`)
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return []byte(`[]`)
	}
	return encoded
}

// jsonObject renders an object as JSON, falling back to an empty object.
func jsonObject(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte(`{}`)
	}
	return raw
}
