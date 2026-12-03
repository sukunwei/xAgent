package bi

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// metricRequest is the body of a metric write.
type metricRequest struct {
	DatasetID        string   `json:"dataset_id"`
	Name             string   `json:"name" binding:"required"`
	BizName          string   `json:"biz_name" binding:"required"`
	Description      string   `json:"description"`
	MetricType       string   `json:"metric_type"`
	DefineType       string   `json:"define_type"`
	Agg              string   `json:"agg"`
	Expr             string   `json:"expr" binding:"required"`
	FilterSQL        string   `json:"filter_sql"`
	Unit             string   `json:"unit"`
	DataFormat       string   `json:"data_format"`
	Alias            []string `json:"alias"`
	RelateDimensions []string `json:"relate_dimensions"`
	SortOrder        int      `json:"sort_order"`
	RatioType        string   `json:"ratio_type"`
	RatioBaseMetric  string   `json:"ratio_base_metric"`
	RatioGranularity string   `json:"ratio_granularity"`
	Status           string   `json:"status"`
}

// ListMetrics godoc
// @Summary      列出指標
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "語意模型 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id}/metrics [get]
func (h *Handler) ListMetrics(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	metrics, err := h.repo.ListMetrics(c.Request.Context(), tenant, c.Param("id"))
	if err != nil {
		fail(c, err, "failed to list the BI metrics")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": metrics})
}

// CreateMetric godoc
// @Summary      建立指標
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        id       path      string         true  "語意模型 ID"
// @Param        request  body      metricRequest  true  "指標"
// @Success      201      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasets/{id}/metrics [post]
func (h *Handler) CreateMetric(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request metricRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	datasetID := request.DatasetID
	if datasetID == "" {
		datasetID = c.Param("id")
	}
	metric := &types.BiMetric{
		TenantID:         tenant,
		DatasetID:        datasetID,
		Name:             request.Name,
		BizName:          request.BizName,
		Description:      request.Description,
		MetricType:       request.MetricType,
		DefineType:       request.DefineType,
		Agg:              request.Agg,
		Expr:             request.Expr,
		FilterSQL:        request.FilterSQL,
		Unit:             request.Unit,
		DataFormat:       request.DataFormat,
		Alias:            types.JSON(jsonArray(request.Alias)),
		RelateDimensions: types.JSON(jsonArray(request.RelateDimensions)),
		SortOrder:        request.SortOrder,
		RatioType:        request.RatioType,
		RatioBaseMetric:  request.RatioBaseMetric,
		RatioGranularity: request.RatioGranularity,
		Status:           request.Status,
	}
	normalizeMetric(metric)
	if err := h.validateMetric(c, tenant, metric); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if err := h.repo.CreateMetric(c.Request.Context(), metric); err != nil {
		fail(c, err, "failed to create the BI metric")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": metric})
}

// UpdateMetric godoc
// @Summary      更新指標
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        id       path      string         true  "指標 ID"
// @Param        request  body      metricRequest  true  "指標"
// @Success      200      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/metrics/{id} [put]
func (h *Handler) UpdateMetric(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request metricRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	existing, err := h.repo.GetMetric(c.Request.Context(), tenant, c.Param("id"))
	if err != nil {
		fail(c, err, "failed to read the BI metric")
		return
	}
	if existing == nil {
		_ = c.Error(errors.NewNotFoundError("BI metric not found"))
		return
	}
	metric := &types.BiMetric{
		ID:               existing.ID,
		TenantID:         tenant,
		DatasetID:        existing.DatasetID,
		Name:             request.Name,
		BizName:          request.BizName,
		Description:      request.Description,
		MetricType:       request.MetricType,
		DefineType:       request.DefineType,
		Agg:              request.Agg,
		Expr:             request.Expr,
		FilterSQL:        request.FilterSQL,
		Unit:             request.Unit,
		DataFormat:       request.DataFormat,
		Alias:            types.JSON(jsonArray(request.Alias)),
		RelateDimensions: types.JSON(jsonArray(request.RelateDimensions)),
		SortOrder:        request.SortOrder,
		RatioType:        request.RatioType,
		RatioBaseMetric:  request.RatioBaseMetric,
		RatioGranularity: request.RatioGranularity,
		Status:           request.Status,
	}
	normalizeMetric(metric)
	if err := h.validateMetric(c, tenant, metric); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	if err := h.repo.UpdateMetric(c.Request.Context(), tenant, metric); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI metric not found"))
			return
		}
		fail(c, err, "failed to update the BI metric")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI metric updated"})
}

// DeleteMetric godoc
// @Summary      刪除指標
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "指標 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/metrics/{id} [delete]
func (h *Handler) DeleteMetric(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	if err := h.repo.DeleteMetric(c.Request.Context(), tenant, c.Param("id")); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI metric not found"))
			return
		}
		fail(c, err, "failed to delete the BI metric")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI metric deleted"})
}

// normalizeMetric fills in the values a request left out.
//
// A request that names only what it wants to change should not have to
// repeat the defaults, and a metric that arrives without a type would fail
// the validation for the wrong reason.
func normalizeMetric(metric *types.BiMetric) {
	if metric.MetricType == "" {
		metric.MetricType = types.BiMetricTypeAtomic
	}
	if metric.DefineType == "" {
		metric.DefineType = types.BiDefineTypeMeasure
	}
	if metric.Agg == "" && metric.DefineType == types.BiDefineTypeMeasure {
		metric.Agg = "SUM"
	}
	if metric.Status == "" {
		metric.Status = types.BiStatusActive
	}
}

// validateMetric checks a metric definition before it is written.
//
// The checks happen here, where the metric is written, so a definition that
// would produce a wrong number never reaches a question.
func (h *Handler) validateMetric(c *gin.Context, tenant uint64, metric *types.BiMetric) error {
	datasetID := metric.DatasetID
	others, err := h.repo.ListMetrics(c.Request.Context(), tenant, datasetID)
	if err != nil {
		fail(c, err, "failed to read the BI metrics")
		return err
	}
	if err := chatbi.ValidateMetricDefinition(metric, others); err != nil {
		return err
	}
	return chatbi.ValidateMetricGraph(others)
}
