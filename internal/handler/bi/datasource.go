package bi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// datasourceRequest is the body of a datasource write.
//
// The password is write-only: it is encrypted on the way in and never sent
// back.
type datasourceRequest struct {
	Name           string   `json:"name" binding:"required"`
	Dialect        string   `json:"dialect"`
	Host           string   `json:"host" binding:"required"`
	Port           int      `json:"port"`
	DbName         string   `json:"db_name" binding:"required"`
	Username       string   `json:"username" binding:"required"`
	Password       string   `json:"password"`
	SSLMode        string   `json:"ssl_mode"`
	AllowedSchemas []string `json:"allowed_schemas"`
	Status         string   `json:"status"`
}

// ListDatasources godoc
// @Summary      列出數據源
// @Description  列出目前工作區的 BI 數據源。
// @Tags         BI
// @Produce      json
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasources [get]
func (h *Handler) ListDatasources(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	datasources, err := h.repo.ListDatasources(c.Request.Context(), tenant)
	if err != nil {
		fail(c, err, "failed to list the BI datasources")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": datasources})
}

// CreateDatasource godoc
// @Summary      建立數據源
// @Description  建立一個 BI 數據源，密碼會以 AES-GCM 加密儲存。
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        request  body      datasourceRequest  true  "數據源"
// @Success      201      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasources [post]
func (h *Handler) CreateDatasource(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request datasourceRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	encrypted, err := encryptDatasourcePassword(request.Password)
	if err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	datasource := &types.BiDatasource{
		TenantID:          tenant,
		Name:              request.Name,
		Dialect:           request.Dialect,
		Host:              request.Host,
		Port:              request.Port,
		DbName:            request.DbName,
		Username:          request.Username,
		PasswordEncrypted: encrypted,
		SSLMode:           request.SSLMode,
		AllowedSchemas:    schemasJSON(request.AllowedSchemas),
		Status:            request.Status,
	}
	if err := h.repo.CreateDatasource(c.Request.Context(), datasource); err != nil {
		fail(c, err, "failed to create the BI datasource")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": datasource})
}

// UpdateDatasource godoc
// @Summary      更新數據源
// @Tags         BI
// @Accept       json
// @Produce      json
// @Param        id       path      string             true  "數據源 ID"
// @Param        request  body      datasourceRequest  true  "數據源"
// @Success      200      {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasources/{id} [put]
func (h *Handler) UpdateDatasource(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	var request datasourceRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	encrypted := ""
	if request.Password != "" {
		var err error
		encrypted, err = encryptDatasourcePassword(request.Password)
		if err != nil {
			_ = c.Error(errors.NewBadRequestError(err.Error()))
			return
		}
	}

	datasource := &types.BiDatasource{
		ID:                c.Param("id"),
		TenantID:          tenant,
		Name:              request.Name,
		Dialect:           request.Dialect,
		Host:              request.Host,
		Port:              request.Port,
		DbName:            request.DbName,
		Username:          request.Username,
		PasswordEncrypted: encrypted,
		SSLMode:           request.SSLMode,
		AllowedSchemas:    schemasJSON(request.AllowedSchemas),
		Status:            request.Status,
	}
	if err := h.repo.UpdateDatasource(c.Request.Context(), tenant, datasource); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI datasource not found"))
			return
		}
		fail(c, err, "failed to update the BI datasource")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI datasource updated"})
}

// DeleteDatasource godoc
// @Summary      刪除數據源
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "數據源 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasources/{id} [delete]
func (h *Handler) DeleteDatasource(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	if err := h.repo.DeleteDatasource(c.Request.Context(), tenant, c.Param("id")); err != nil {
		if err == gorm.ErrRecordNotFound {
			_ = c.Error(errors.NewNotFoundError("BI datasource not found"))
			return
		}
		fail(c, err, "failed to delete the BI datasource")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "BI datasource deleted"})
}

// TestDatasource godoc
// @Summary      測試數據源連線
// @Description  嘗試連線到數據源並回報結果，不會修改任何資料。
// @Tags         BI
// @Produce      json
// @Param        id   path      string  true  "數據源 ID"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /bi/datasources/{id}/test [post]
func (h *Handler) TestDatasource(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	tenant, ok := requireTenant(c)
	if !ok {
		return
	}
	datasource, err := h.repo.GetDatasource(c.Request.Context(), tenant, c.Param("id"))
	if err != nil {
		fail(c, err, "failed to read the BI datasource")
		return
	}
	if datasource == nil {
		_ = c.Error(errors.NewNotFoundError("BI datasource not found"))
		return
	}
	if err := h.service.TestDatasource(c.Request.Context(), datasource); err != nil {
		logger.Warnf(c.Request.Context(), "BI datasource %s could not be reached: %v", datasource.ID, err)
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "connection succeeded"})
}

// encryptDatasourcePassword encrypts a datasource password.
//
// Without a usable key the password would be stored in the clear, so the
// request is refused instead. A deployment without a key keeps running; it
// simply cannot hold a datasource.
func encryptDatasourcePassword(password string) (string, error) {
	if password == "" {
		return "", nil
	}
	key := secutils.GetAESKey()
	if key == nil {
		return "", fmt.Errorf("the server has no encryption key (SYSTEM_AES_KEY); " +
			"a datasource password cannot be stored")
	}
	encrypted, err := secutils.EncryptAESGCM(password, key)
	if err != nil {
		return "", fmt.Errorf("the datasource password could not be encrypted: %w", err)
	}
	if !strings.HasPrefix(encrypted, secutils.EncPrefix) {
		return "", fmt.Errorf("the datasource password could not be encrypted")
	}
	return encrypted, nil
}

// schemasJSON renders the allowed schemas of a datasource.
func schemasJSON(schemas []string) types.JSON {
	if len(schemas) == 0 {
		return types.JSON(`["public"]`)
	}
	encoded, err := json.Marshal(schemas)
	if err != nil {
		return types.JSON(`["public"]`)
	}
	return types.JSON(encoded)
}
