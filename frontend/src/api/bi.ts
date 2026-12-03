import { get, post, put, del } from '@/utils/request'

// The Chat BI semantic layer.
//
// The semantic layer is the only place a metric's meaning, a dimension's value
// map and a datasource's credentials live. The management API is the only
// way in: the language model never writes these rows itself.

// A datasource is one connection to an external business database.
export interface BiDatasource {
  id: string
  tenant_id: number
  name: string
  dialect: string
  host: string
  port: number
  db_name: string
  username: string
  ssl_mode: string
  allowed_schemas: string[]
  status: string
}

// A semantic model: one queryable subject bound to a physical table.
export interface BiDataset {
  id: string
  tenant_id: number
  datasource_id: string
  name: string
  biz_name: string
  domain: string
  description: string
  model_type: string
  table_name: string
  schema_name: string
  primary_keys: string[]
  partition_time_field: string
  default_time_range: Record<string, unknown>
  row_limit: number
  status: string
}

// A metric: the single source of truth for what a number means.
export interface BiMetric {
  id: string
  tenant_id: number
  dataset_id: string
  name: string
  biz_name: string
  description: string
  metric_type: string
  define_type: string
  agg: string
  expr: string
  filter_sql: string
  unit: string
  data_format: string
  alias: string[]
  relate_dimensions: string[]
  sort_order: number
  status: string
}

// A dimension: a groupable field, with the map from what a user says to the
// value stored in the table.
export interface BiDimension {
  id: string
  tenant_id: number
  dataset_id: string
  name: string
  biz_name: string
  description: string
  dim_type: string
  semantic_type: string
  expr: string
  data_type: string
  time_granularity: string
  is_primary: boolean
  alias: string[]
  value_map: Record<string, string | string[]>
  default_values: string[]
  sort_order: number
  status: string
}

// What a reindex did.
export interface BiReindexResult {
  dataset_id: string
  elements: number
  dimension: number
  model_id: string
  index_name: string
}

type ListResponse<T> = { success: boolean; data: T[] }

export function listBiDatasources() {
  return get<ListResponse<BiDatasource>>('/api/v1/bi/datasources')
}

export function createBiDatasource(payload: Record<string, unknown>) {
  return post<{ success: boolean; data: BiDatasource }>('/api/v1/bi/datasources', payload)
}

export function updateBiDatasource(id: string, payload: Record<string, unknown>) {
  return put<{ success: boolean }>(`/api/v1/bi/datasources/${id}`, payload)
}

export function deleteBiDatasource(id: string) {
  return del<{ success: boolean }>(`/api/v1/bi/datasources/${id}`)
}

export function testBiDatasource(id: string) {
  return post<{ success: boolean; message: string }>(`/api/v1/bi/datasources/${id}/test`)
}

export function listBiDatasets() {
  return get<ListResponse<BiDataset>>('/api/v1/bi/datasets')
}

export function createBiDataset(payload: Record<string, unknown>) {
  return post<{ success: boolean; data: BiDataset }>('/api/v1/bi/datasets', payload)
}

export function updateBiDataset(id: string, payload: Record<string, unknown>) {
  return put<{ success: boolean }>(`/api/v1/bi/datasets/${id}`, payload)
}

export function deleteBiDataset(id: string) {
  return del<{ success: boolean }>(`/api/v1/bi/datasets/${id}`)
}

export function reindexBiDataset(id: string) {
  return post<{ success: boolean; data: BiReindexResult }>(`/api/v1/bi/datasets/${id}/reindex`)
}

export function listBiMetrics(datasetId: string) {
  return get<ListResponse<BiMetric>>(`/api/v1/bi/datasets/${datasetId}/metrics`)
}

export function createBiMetric(datasetId: string, payload: Record<string, unknown>) {
  return post<{ success: boolean; data: BiMetric }>(`/api/v1/bi/datasets/${datasetId}/metrics`, payload)
}

export function updateBiMetric(id: string, payload: Record<string, unknown>) {
  return put<{ success: boolean }>(`/api/v1/bi/metrics/${id}`, payload)
}

export function deleteBiMetric(id: string) {
  return del<{ success: boolean }>(`/api/v1/bi/metrics/${id}`)
}

export function listBiDimensions(datasetId: string) {
  return get<ListResponse<BiDimension>>(`/api/v1/bi/datasets/${datasetId}/dimensions`)
}

export function createBiDimension(datasetId: string, payload: Record<string, unknown>) {
  return post<{ success: boolean; data: BiDimension }>(
    `/api/v1/bi/datasets/${datasetId}/dimensions`,
    payload
  )
}

export function updateBiDimension(id: string, payload: Record<string, unknown>) {
  return put<{ success: boolean }>(`/api/v1/bi/dimensions/${id}`, payload)
}

export function deleteBiDimension(id: string) {
  return del<{ success: boolean }>(`/api/v1/bi/dimensions/${id}`)
}
