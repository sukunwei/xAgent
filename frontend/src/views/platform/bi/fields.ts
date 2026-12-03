// The fields of the semantic layer's management forms.
//
// The forms are data-driven: every entity declares its fields once, and the
// page renders them. A new field is a line here rather than a block of
// template.

// A field of a management form.
export interface BiField {
  // key is the name the API expects.
  key: string
  // label is the i18n key of the field's name.
  label: string
  // type decides the control: text, number, textarea, select, tags, json.
  type: 'text' | 'number' | 'textarea' | 'select' | 'tags' | 'json'
  // options are the choices of a select.
  options?: { label: string; value: string }[]
  // help is the i18n key of the field's explanation.
  help?: string
  // placeholder is the i18n key of the field's placeholder.
  placeholder?: string
  // required marks the field as required.
  required?: boolean
  // width is the width of the field in the form grid (1 or 2).
  width?: 1 | 2
}

// The entity a form edits.
export type BiEntity = 'datasource' | 'dataset' | 'metric' | 'dimension'

// The fields of each entity.
export const biFields: Record<BiEntity, BiField[]> = {
  datasource: [
    { key: 'name', label: 'bi.fields.datasource.name', type: 'text', required: true, width: 1 },
    {
      key: 'dialect',
      label: 'bi.fields.datasource.dialect',
      type: 'select',
      options: [
        { label: 'postgres', value: 'postgres' },
        { label: 'mysql', value: 'mysql' },
        { label: 'clickhouse', value: 'clickhouse' }
      ],
      width: 1
    },
    { key: 'host', label: 'bi.fields.datasource.host', type: 'text', required: true, width: 1 },
    { key: 'port', label: 'bi.fields.datasource.port', type: 'number', width: 1 },
    { key: 'db_name', label: 'bi.fields.datasource.dbName', type: 'text', required: true, width: 1 },
    { key: 'username', label: 'bi.fields.datasource.username', type: 'text', required: true, width: 1 },
    {
      key: 'password',
      label: 'bi.fields.datasource.password',
      type: 'text',
      help: 'bi.fields.datasource.passwordHelp',
      width: 1
    },
    {
      key: 'ssl_mode',
      label: 'bi.fields.datasource.sslMode',
      type: 'select',
      options: [
        { label: 'require', value: 'require' },
        { label: 'verify-full', value: 'verify-full' },
        { label: 'disable', value: 'disable' }
      ],
      width: 1
    },
    {
      key: 'allowed_schemas',
      label: 'bi.fields.datasource.allowedSchemas',
      type: 'tags',
      help: 'bi.fields.datasource.allowedSchemasHelp',
      width: 2
    }
  ],
  dataset: [
    {
      key: 'datasource_id',
      label: 'bi.fields.dataset.datasource',
      type: 'select',
      required: true,
      width: 1
    },
    { key: 'name', label: 'bi.fields.dataset.name', type: 'text', required: true, width: 1 },
    { key: 'biz_name', label: 'bi.fields.dataset.bizName', type: 'text', required: true, width: 1 },
    { key: 'domain', label: 'bi.fields.dataset.domain', type: 'text', width: 1 },
    { key: 'description', label: 'bi.fields.dataset.description', type: 'textarea', width: 2 },
    {
      key: 'table_name',
      label: 'bi.fields.dataset.tableName',
      type: 'text',
      required: true,
      help: 'bi.fields.dataset.tableNameHelp',
      width: 1
    },
    { key: 'schema_name', label: 'bi.fields.dataset.schemaName', type: 'text', width: 1 },
    {
      key: 'primary_keys',
      label: 'bi.fields.dataset.primaryKeys',
      type: 'tags',
      width: 1
    },
    {
      key: 'partition_time_field',
      label: 'bi.fields.dataset.partitionTimeField',
      type: 'text',
      help: 'bi.fields.dataset.partitionTimeFieldHelp',
      width: 1
    },
    {
      key: 'default_time_range',
      label: 'bi.fields.dataset.defaultTimeRange',
      type: 'json',
      help: 'bi.fields.dataset.defaultTimeRangeHelp',
      width: 2
    },
    { key: 'row_limit', label: 'bi.fields.dataset.rowLimit', type: 'number', width: 1 }
  ],
  metric: [
    { key: 'name', label: 'bi.fields.metric.name', type: 'text', required: true, width: 1 },
    { key: 'biz_name', label: 'bi.fields.metric.bizName', type: 'text', required: true, width: 1 },
    { key: 'description', label: 'bi.fields.metric.description', type: 'textarea', width: 2 },
    {
      key: 'metric_type',
      label: 'bi.fields.metric.metricType',
      type: 'select',
      options: [
        { label: 'ATOMIC', value: 'ATOMIC' },
        { label: 'DERIVED', value: 'DERIVED' }
      ],
      width: 1
    },
    {
      key: 'define_type',
      label: 'bi.fields.metric.defineType',
      type: 'select',
      options: [
        { label: 'MEASURE', value: 'MEASURE' },
        { label: 'METRIC', value: 'METRIC' }
      ],
      help: 'bi.fields.metric.defineTypeHelp',
      width: 1
    },
    {
      key: 'agg',
      label: 'bi.fields.metric.agg',
      type: 'select',
      options: [
        { label: 'SUM', value: 'SUM' },
        { label: 'AVG', value: 'AVG' },
        { label: 'MAX', value: 'MAX' },
        { label: 'MIN', value: 'MIN' },
        { label: 'COUNT', value: 'COUNT' },
        { label: 'COUNT_DISTINCT', value: 'COUNT_DISTINCT' }
      ],
      width: 1
    },
    {
      key: 'expr',
      label: 'bi.fields.metric.expr',
      type: 'text',
      required: true,
      help: 'bi.fields.metric.exprHelp',
      width: 1
    },
    {
      key: 'filter_sql',
      label: 'bi.fields.metric.filterSql',
      type: 'textarea',
      help: 'bi.fields.metric.filterSqlHelp',
      width: 2
    },
    { key: 'unit', label: 'bi.fields.metric.unit', type: 'text', width: 1 },
    { key: 'data_format', label: 'bi.fields.metric.dataFormat', type: 'text', width: 1 },
    {
      key: 'alias',
      label: 'bi.fields.metric.alias',
      type: 'tags',
      help: 'bi.fields.metric.aliasHelp',
      width: 2
    }
  ],
  dimension: [
    { key: 'name', label: 'bi.fields.dimension.name', type: 'text', required: true, width: 1 },
    { key: 'biz_name', label: 'bi.fields.dimension.bizName', type: 'text', required: true, width: 1 },
    { key: 'description', label: 'bi.fields.dimension.description', type: 'textarea', width: 2 },
    {
      key: 'dim_type',
      label: 'bi.fields.dimension.dimType',
      type: 'select',
      options: [
        { label: 'categorical', value: 'categorical' },
        { label: 'time', value: 'time' },
        { label: 'partition_time', value: 'partition_time' },
        { label: 'primary_key', value: 'primary_key' }
      ],
      width: 1
    },
    {
      key: 'semantic_type',
      label: 'bi.fields.dimension.semanticType',
      type: 'select',
      options: [
        { label: 'CATEGORY', value: 'CATEGORY' },
        { label: 'DATE', value: 'DATE' },
        { label: 'NUMBER', value: 'NUMBER' }
      ],
      width: 1
    },
    {
      key: 'expr',
      label: 'bi.fields.dimension.expr',
      type: 'text',
      required: true,
      help: 'bi.fields.dimension.exprHelp',
      width: 1
    },
    { key: 'data_type', label: 'bi.fields.dimension.dataType', type: 'text', width: 1 },
    {
      key: 'time_granularity',
      label: 'bi.fields.dimension.timeGranularity',
      type: 'select',
      options: [
        { label: 'day', value: 'day' },
        { label: 'week', value: 'week' },
        { label: 'month', value: 'month' },
        { label: 'quarter', value: 'quarter' },
        { label: 'year', value: 'year' }
      ],
      width: 1
    },
    {
      key: 'alias',
      label: 'bi.fields.dimension.alias',
      type: 'tags',
      help: 'bi.fields.dimension.aliasHelp',
      width: 2
    },
    {
      key: 'value_map',
      label: 'bi.fields.dimension.valueMap',
      type: 'json',
      help: 'bi.fields.dimension.valueMapHelp',
      width: 2
    }
  ]
}
