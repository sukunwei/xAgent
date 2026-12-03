package bi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/chatbi"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// biTestHandler creates a handler over an in-memory database.
//
// The module is switched on, so the endpoints answer instead of refusing.
func biTestHandler(t *testing.T) *Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.BiDatasource{},
		&types.BiDataset{},
		&types.BiMetric{},
		&types.BiDimension{},
		&types.BiRelation{},
	))
	repo := repository.NewBiSemanticLayerRepository(db)
	service := chatbi.NewChatBIService(repo, db, nil, nil)
	service.SetAvailability(chatbi.Availability{
		FlagOn: true, DialectSupported: true, TablesExist: true,
	})
	return NewHandler(repo, service)
}

// biCall runs one request against the handler and returns the recorder and
// the context, so the test can read the error the handler left.
func biCall(
	t *testing.T, h *Handler, method string, path string, body string, tenant uint64,
) (*httptest.ResponseRecorder, *gin.Context) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	c.Request = request
	c.Set(types.TenantIDContextKey.String(), tenant)
	c.Params = gin.Params{{Key: "id", Value: pathSegment(path)}}
	return recorder, c
}

// pathSegment reads the last segment of a path, which is the id in the
// routes this test calls.
func pathSegment(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

// appErrorCode reads the error code a handler left on the context.
func appErrorCode(t *testing.T, c *gin.Context) int {
	t.Helper()
	require.NotEmpty(t, c.Errors)
	var appErr *errors.AppError
	require.ErrorAs(t, c.Errors.Last().Err, &appErr)
	return appErr.HTTPCode
}

// A datasource of another tenant is invisible: the request reads as "not
// found" rather than as a refusal.
func TestUpdateMetricOfAnotherTenantIsNotFound(t *testing.T) {
	h := biTestHandler(t)
	ctx := context.Background()

	datasource := &types.BiDatasource{
		TenantID: 1, Name: "warehouse", Host: "db", DbName: "shop", Username: "reader",
		PasswordEncrypted: "enc:v1:x", AllowedSchemas: types.JSON(`["public"]`),
		Status: types.BiStatusActive,
	}
	require.NoError(t, h.repo.CreateDatasource(ctx, datasource))
	dataset := &types.BiDataset{
		TenantID: 1, DatasourceID: datasource.ID, Name: "電商營收", BizName: "orders",
		ModelType: "table_query", PhysicalTable: "orders", SchemaName: "public",
		PrimaryKeys: types.JSON(`[]`), DefaultTimeRange: types.JSON(`{}`),
		RowLimit: 1000, Status: types.BiStatusActive,
	}
	require.NoError(t, h.repo.CreateDataset(ctx, dataset))
	metric := &types.BiMetric{
		TenantID: 1, DatasetID: dataset.ID, Name: "成交總額", BizName: "gmv",
		MetricType: types.BiMetricTypeAtomic, DefineType: types.BiDefineTypeMeasure,
		Agg: "SUM", Expr: "amount", Alias: types.JSON(`[]`),
		RelateDimensions: types.JSON(`[]`), Status: types.BiStatusActive,
	}
	require.NoError(t, h.repo.CreateMetric(ctx, metric))

	// The owner may update it.
	recorder, c := biCall(t, h, http.MethodPut, "/bi/metrics/"+metric.ID,
		`{"name":"成交額","biz_name":"gmv","expr":"amount","agg":"SUM","define_type":"MEASURE"}`, 1)
	h.UpdateMetric(c)
	require.Equal(t, http.StatusOK, recorder.Code)

	// Another tenant may not.
	recorder, c = biCall(t, h, http.MethodPut, "/bi/metrics/"+metric.ID,
		`{"name":"stolen","biz_name":"gmv","expr":"amount","agg":"SUM","define_type":"MEASURE"}`, 2)
	h.UpdateMetric(c)
	require.Equal(t, http.StatusNotFound, appErrorCode(t, c))

	// And the row still belongs to the first tenant.
	stored, err := h.repo.GetMetric(ctx, 1, metric.ID)
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.Equal(t, "成交額", stored.Name)
}

// Without an encryption key a datasource password cannot be stored, and the
// request is refused instead of writing it in the clear.
func TestCreateDatasourceWithoutAnEncryptionKeyIsRefused(t *testing.T) {
	h := biTestHandler(t)
	t.Setenv("SYSTEM_AES_KEY", "")

	_, c := biCall(t, h, http.MethodPost, "/bi/datasources",
		`{"name":"warehouse","host":"db","db_name":"shop","username":"reader","password":"secret"}`, 1)
	h.CreateDatasource(c)
	require.Equal(t, http.StatusBadRequest, appErrorCode(t, c))

	datasources, err := h.repo.ListDatasources(context.Background(), 1)
	require.NoError(t, err)
	require.Empty(t, datasources)
}

// With an encryption key the password is stored encrypted and never comes
// back.
func TestCreateDatasourceEncryptsThePassword(t *testing.T) {
	h := biTestHandler(t)
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")

	recorder, c := biCall(t, h, http.MethodPost, "/bi/datasources",
		`{"name":"warehouse","host":"db","db_name":"shop","username":"reader","password":"secret"}`, 1)
	h.CreateDatasource(c)
	require.Equal(t, http.StatusCreated, recorder.Code)
	require.NotContains(t, recorder.Body.String(), "secret")

	datasources, err := h.repo.ListDatasources(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, datasources, 1)
	require.NotEqual(t, "secret", datasources[0].PasswordEncrypted)
	require.True(t, strings.HasPrefix(datasources[0].PasswordEncrypted, "enc:v1:"))
}

// A metric definition that would produce a wrong number is refused when it
// is written.
func TestCreateMetricRefusesABadDefinition(t *testing.T) {
	h := biTestHandler(t)

	_, c := biCall(t, h, http.MethodPost, "/bi/datasets/ds-1/metrics",
		`{"name":"成交總額","biz_name":"gmv","expr":"SUM(amount)","agg":"SUM","define_type":"MEASURE"}`, 1)
	h.CreateMetric(c)
	require.Equal(t, http.StatusBadRequest, appErrorCode(t, c))
}

// The module is switched off: the endpoints answer "not implemented"
// instead of failing, so the rest of the application keeps working.
func TestEndpointsAnswerNotImplementedWhenTheModuleIsOff(t *testing.T) {
	h := biTestHandler(t)
	h.service.SetAvailability(chatbi.Availability{})

	recorder, c := biCall(t, h, http.MethodGet, "/bi/datasets", "", 1)
	h.ListDatasets(c)
	require.Equal(t, http.StatusNotImplemented, recorder.Code)

	response := map[string]any{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, false, response["success"])
}
