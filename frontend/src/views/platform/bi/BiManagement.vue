<!-- frontend/src/views/platform/bi/BiManagement.vue -->
<template>
  <div class="bi-management">
    <div class="section-header">
      <h2>{{ t('bi.title') }}</h2>
      <p class="section-description">{{ t('bi.description') }}</p>
    </div>

    <t-alert v-if="unavailable" theme="warning" :message="t('bi.unavailable')" />

    <t-alert
      v-else-if="!embeddingModelReady"
      theme="info"
      :message="t('bi.embeddingMissing')"
      :description="t('bi.embeddingMissingHint')"
    />

    <t-tabs v-model="tab" class="bi-tabs">
      <!-- Datasources -->
      <t-tab-panel :value="datasources" :label="t('bi.tabs.datasources')">
        <div class="bi-toolbar">
          <t-button size="small" theme="primary" :disabled="unavailable" @click="openCreate('datasource')">
            {{ t('bi.addDatasource') }}
          </t-button>
        </div>
        <p v-if="loading" class="bi-state">{{ t('bi.loading') }}</p>
        <p v-else-if="datasourceList.length === 0" class="bi-state">{{ t('bi.emptyDatasource') }}</p>
        <ul v-else class="bi-list">
          <li v-for="item in datasourceList" :key="item.id" class="bi-item">
            <div class="bi-item__main">
              <div class="bi-item__title">{{ item.name }}</div>
              <div class="bi-item__meta">
                {{ item.dialect }} · {{ item.username }}@{{ item.host }}:{{ item.port }}/{{ item.db_name }}
              </div>
              <div class="bi-item__meta">{{ t('bi.schemas') }}: {{ item.allowed_schemas.join(', ') || '—' }}</div>
            </div>
            <div class="bi-item__actions">
              <t-button size="small" variant="text" :loading="testingId === item.id" @click="testDatasource(item)">
                {{ t('bi.test') }}
              </t-button>
              <t-button size="small" variant="text" :disabled="unavailable" @click="openEdit('datasource', item)">
                {{ t('bi.edit') }}
              </t-button>
              <t-popconfirm :content="t('bi.deleteConfirm')" @confirm="remove('datasource', item)">
                <t-button size="small" variant="text" theme="danger">{{ t('bi.delete') }}</t-button>
              </t-popconfirm>
            </div>
          </li>
        </ul>
      </t-tab-panel>

      <!-- Semantic models -->
      <t-tab-panel :value="datasets" :label="t('bi.tabs.datasets')">
        <div class="bi-toolbar">
          <t-button size="small" theme="primary" :disabled="unavailable" @click="openCreate('dataset')">
            {{ t('bi.addDataset') }}
          </t-button>
        </div>
        <p v-if="loading" class="bi-state">{{ t('bi.loading') }}</p>
        <p v-else-if="datasetList.length === 0" class="bi-state">{{ t('bi.emptyDataset') }}</p>
        <ul v-else class="bi-list">
          <li v-for="item in datasetList" :key="item.id" class="bi-item">
            <div class="bi-item__main">
              <div class="bi-item__title">{{ item.name }} <span class="bi-item__code">{{ item.biz_name }}</span></div>
              <div class="bi-item__meta">
                {{ item.schema_name }}.{{ item.table_name }} · {{ t('bi.rowLimit') }}: {{ item.row_limit }}
              </div>
              <div v-if="item.partition_time_field" class="bi-item__meta">
                {{ t('bi.partitionTimeField') }}: {{ item.partition_time_field }}
              </div>
            </div>
            <div class="bi-item__actions">
              <t-button size="small" variant="text" :loading="reindexingId === item.id" @click="reindex(item)">
                {{ t('bi.reindex') }}
              </t-button>
              <t-button size="small" variant="text" :disabled="unavailable" @click="openEdit('dataset', item)">
                {{ t('bi.edit') }}
              </t-button>
              <t-popconfirm :content="t('bi.deleteConfirm')" @confirm="remove('dataset', item)">
                <t-button size="small" variant="text" theme="danger">{{ t('bi.delete') }}</t-button>
              </t-popconfirm>
            </div>
          </li>
        </ul>
      </t-tab-panel>

      <!-- Metrics -->
      <t-tab-panel :value="metrics" :label="t('bi.tabs.metrics')">
        <div class="bi-toolbar">
          <t-select
            v-model="metricDatasetId"
            class="bi-dataset-picker"
            :placeholder="t('bi.pickDataset')"
            :options="datasetOptions"
            @change="loadMetrics"
          />
          <t-button
            size="small"
            theme="primary"
            :disabled="unavailable || !metricDatasetId"
            @click="openCreate('metric')"
          >
            {{ t('bi.addMetric') }}
          </t-button>
        </div>
        <p v-if="!metricDatasetId" class="bi-state">{{ t('bi.pickDatasetFirst') }}</p>
        <p v-else-if="metricList.length === 0" class="bi-state">{{ t('bi.emptyMetric') }}</p>
        <ul v-else class="bi-list">
          <li v-for="item in metricList" :key="item.id" class="bi-item">
            <div class="bi-item__main">
              <div class="bi-item__title">{{ item.name }} <span class="bi-item__code">{{ item.biz_name }}</span></div>
              <div class="bi-item__meta">
                {{ item.define_type }} · {{ item.agg }}({{ item.expr }})
                <template v-if="item.filter_sql"> · {{ t('bi.scope') }}: {{ item.filter_sql }}</template>
              </div>
              <div v-if="item.alias.length" class="bi-item__meta">
                {{ t('bi.alias') }}: {{ item.alias.join('、') }}
              </div>
            </div>
            <div class="bi-item__actions">
              <t-button size="small" variant="text" :disabled="unavailable" @click="openEdit('metric', item)">
                {{ t('bi.edit') }}
              </t-button>
              <t-popconfirm :content="t('bi.deleteConfirm')" @confirm="remove('metric', item)">
                <t-button size="small" variant="text" theme="danger">{{ t('bi.delete') }}</t-button>
              </t-popconfirm>
            </div>
          </li>
        </ul>
      </t-tab-panel>

      <!-- Dimensions -->
      <t-tab-panel :value="dimensions" :label="t('bi.tabs.dimensions')">
        <div class="bi-toolbar">
          <t-select
            v-model="dimensionDatasetId"
            class="bi-dataset-picker"
            :placeholder="t('bi.pickDataset')"
            :options="datasetOptions"
            @change="loadDimensions"
          />
          <t-button
            size="small"
            theme="primary"
            :disabled="unavailable || !dimensionDatasetId"
            @click="openCreate('dimension')"
          >
            {{ t('bi.addDimension') }}
          </t-button>
        </div>
        <p v-if="!dimensionDatasetId" class="bi-state">{{ t('bi.pickDatasetFirst') }}</p>
        <p v-else-if="dimensionList.length === 0" class="bi-state">{{ t('bi.emptyDimension') }}</p>
        <ul v-else class="bi-list">
          <li v-for="item in dimensionList" :key="item.id" class="bi-item">
            <div class="bi-item__main">
              <div class="bi-item__title">{{ item.name }} <span class="bi-item__code">{{ item.biz_name }}</span></div>
              <div class="bi-item__meta">{{ item.dim_type }} · {{ item.expr }}</div>
              <div v-if="Object.keys(item.value_map || {}).length" class="bi-item__meta">
                {{ t('bi.valueMap') }}: {{ Object.keys(item.value_map).join('、') }}
              </div>
            </div>
            <div class="bi-item__actions">
              <t-button size="small" variant="text" :disabled="unavailable" @click="openEdit('dimension', item)">
                {{ t('bi.edit') }}
              </t-button>
              <t-popconfirm :content="t('bi.deleteConfirm')" @confirm="remove('dimension', item)">
                <t-button size="small" variant="text" theme="danger">{{ t('bi.delete') }}</t-button>
              </t-popconfirm>
            </div>
          </li>
        </ul>
      </t-tab-panel>
    </t-tabs>

    <!-- One dialog for every entity; the fields decide what it shows. -->
    <t-dialog
      v-model:visible="dialogVisible"
      :header="dialogTitle"
      :confirm-btn="{ content: t('bi.save'), loading: saving }"
      @confirm="save"
      @close="resetForm"
    >
      <t-form label-align="top" @submit.prevent>
        <div class="bi-form-grid">
          <t-form-item
            v-for="field in activeFields"
            :key="field.key"
            :label="t(field.label)"
            :help="field.help ? t(field.help) : ''"
            :class="field.width === 2 ? 'bi-form-item--wide' : ''"
          >
            <t-select
              v-if="field.type === 'select'"
              v-model="form[field.key]"
              :options="selectOptions(field)"
            />
            <t-input-number
              v-else-if="field.type === 'number'"
              v-model="form[field.key]"
              :style="{ width: '100%' }"
            />
            <t-textarea
              v-else-if="field.type === 'textarea'"
              v-model="form[field.key]"
              :autosize="{ minRows: 2, maxRows: 5 }"
            />
            <t-tag-input
              v-else-if="field.type === 'tags'"
              v-model="form[field.key]"
              :placeholder="t('bi.tagsPlaceholder')"
            />
            <t-textarea
              v-else-if="field.type === 'json'"
              v-model="form[field.key]"
              :autosize="{ minRows: 2, maxRows: 6 }"
              :placeholder="t('bi.jsonPlaceholder')"
            />
            <t-input v-else v-model="form[field.key]" />
          </t-form-item>
        </div>
      </t-form>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import {
  createBiDatasource,
  createBiDataset,
  createBiDimension,
  createBiMetric,
  deleteBiDatasource,
  deleteBiDataset,
  deleteBiDimension,
  deleteBiMetric,
  listBiDatasources,
  listBiDatasets,
  listBiDimensions,
  listBiMetrics,
  reindexBiDataset,
  testBiDatasource,
  updateBiDatasource,
  updateBiDataset,
  updateBiDimension,
  updateBiMetric,
  type BiDataset,
  type BiDatasource,
  type BiDimension,
  type BiMetric
} from '@/api/bi'
import { getTenantDefaultSettings } from '@/api/default-settings'
import { biFields, type BiEntity, type BiField } from './fields'

const { t } = useI18n()

const datasources = 'datasources'
const datasets = 'datasets'
const metrics = 'metrics'
const dimensions = 'dimensions'

const tab = ref(datasources)
const loading = ref(true)
const unavailable = ref(false)
const embeddingModelReady = ref(true)

const datasourceList = ref<BiDatasource[]>([])
const datasetList = ref<BiDataset[]>([])
const metricList = ref<BiMetric[]>([])
const dimensionList = ref<BiDimension[]>([])

const metricDatasetId = ref('')
const dimensionDatasetId = ref('')

const dialogVisible = ref(false)
const saving = ref(false)
const editing = ref<{ entity: BiEntity; id: string } | null>(null)
const form = reactive<Record<string, any>>({})

const testingId = ref('')
const reindexingId = ref('')

const datasetOptions = computed(() =>
  datasetList.value.map((item) => ({ label: item.name, value: item.id }))
)

const activeFields = computed<BiField[]>(() => (editing.value ? biFields[editing.value.entity] : []))

// The entity of the form and the tab that lists it are named differently:
// the tabs are plural, the entities are singular.
const entityTabs: Record<BiEntity, string> = {
  datasource: 'datasources',
  dataset: 'datasets',
  metric: 'metrics',
  dimension: 'dimensions'
}

const dialogTitle = computed(() => {
  if (!editing.value) return t('bi.title')
  const name = t(`bi.tabs.${entityTabs[editing.value.entity]}`)
  return editing.value.id ? t('bi.editEntity', { name }) : t('bi.addEntity', { name })
})

// errorMessage reads the reason the API refused a request.
const errorMessage = (e: any, fallback: string) =>
  e?.response?.data?.error?.message || e?.error?.message || e?.message || fallback

const loadDatasources = async () => {
  try {
    const response: any = await listBiDatasources()
    datasourceList.value = response.data || []
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.loadFailed')))
  }
}

const loadDatasets = async () => {
  try {
    const response: any = await listBiDatasets()
    datasetList.value = response.data || []
    if (!metricDatasetId.value && datasetList.value.length > 0) {
      metricDatasetId.value = datasetList.value[0].id
      dimensionDatasetId.value = datasetList.value[0].id
      await loadMetrics()
      await loadDimensions()
    }
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.loadFailed')))
  }
}

const loadMetrics = async () => {
  if (!metricDatasetId.value) return
  try {
    const response: any = await listBiMetrics(metricDatasetId.value)
    metricList.value = response.data || []
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.loadFailed')))
  }
}

const loadDimensions = async () => {
  if (!dimensionDatasetId.value) return
  try {
    const response: any = await listBiDimensions(dimensionDatasetId.value)
    dimensionList.value = response.data || []
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.loadFailed')))
  }
}

// checkEmbeddingModel tells whether the workspace has an embedding model.
//
// Without one the semantic index cannot be built, and the recall falls back
// to exact names only. Saying so here saves an administrator the guesswork.
const checkEmbeddingModel = async () => {
  try {
    const response: any = await getTenantDefaultSettings()
    embeddingModelReady.value = Boolean(response?.data?.embedding_model_id)
  } catch {
    embeddingModelReady.value = true
  }
}

onMounted(async () => {
  loading.value = true
  await Promise.all([loadDatasources(), loadDatasets()])
  await checkEmbeddingModel()
  loading.value = false
})

// selectOptions resolves the choices of a field, filling in the datasources
// for the dataset form.
const selectOptions = (field: BiField) => {
  if (field.key === 'datasource_id') {
    return datasourceList.value.map((item) => ({ label: item.name, value: item.id }))
  }
  return field.options || []
}

const openCreate = (entity: BiEntity) => {
  editing.value = { entity, id: '' }
  resetForm()
  dialogVisible.value = true
}

const openEdit = (entity: BiEntity, item: any) => {
  editing.value = { entity, id: item.id }
  resetForm()
  const source: Record<string, any> = { ...item }
  if (entity === 'datasource') {
    // The password is write-only: it never comes back from the API.
    delete source.password
    source.password = ''
    source.allowed_schemas = (item.allowed_schemas || []).slice()
  }
  if (entity === 'dataset') {
    source.primary_keys = (item.primary_keys || []).slice()
    source.default_time_range = JSON.stringify(item.default_time_range || {}, null, 2)
  }
  if (entity === 'metric') {
    source.alias = (item.alias || []).slice()
  }
  if (entity === 'dimension') {
    source.alias = (item.alias || []).slice()
    source.value_map = JSON.stringify(item.value_map || {}, null, 2)
  }
  for (const field of biFields[entity]) {
    form[field.key] = source[field.key] ?? defaultFor(field)
  }
  dialogVisible.value = true
}

// defaultFor is the value a new field starts with.
const defaultFor = (field: BiField) => {
  if (field.type === 'tags') return []
  if (field.type === 'json') return '{}'
  if (field.type === 'number') return 0
  return ''
}

const resetForm = () => {
  for (const key of Object.keys(form)) delete form[key]
}

const save = async () => {
  if (!editing.value) return
  saving.value = true
  const { entity, id } = editing.value
  const payload = buildPayload(entity)
  try {
    if (entity === 'datasource') {
      if (id) await updateBiDatasource(id, payload)
      else await createBiDatasource(payload)
    } else if (entity === 'dataset') {
      if (id) await updateBiDataset(id, payload)
      else await createBiDataset(payload)
    } else if (entity === 'metric') {
      if (id) await updateBiMetric(id, payload)
      else await createBiMetric(metricDatasetId.value, payload)
    } else {
      if (id) await updateBiDimension(id, payload)
      else await createBiDimension(dimensionDatasetId.value, payload)
    }
    MessagePlugin.success(t('bi.saved'))
    dialogVisible.value = false
    await refresh(entity)
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.saveFailed')))
  } finally {
    saving.value = false
  }
}

// buildPayload turns the form into what the API expects.
const buildPayload = (entity: BiEntity) => {
  const payload: Record<string, any> = {}
  for (const field of biFields[entity]) {
    let value = form[field.key]
    if (field.type === 'json') {
      const text = String(value ?? '{}').trim()
      value = text ? JSON.parse(text) : {}
    }
    if (field.type === 'number' && value === '' ) value = 0
    payload[field.key] = value
  }
  if (entity === 'datasource') {
    // An empty password on an edit keeps the stored one.
    if (!payload.password) delete payload.password
  }
  return payload
}

const remove = async (entity: BiEntity, item: any) => {
  try {
    if (entity === 'datasource') await deleteBiDatasource(item.id)
    else if (entity === 'dataset') await deleteBiDataset(item.id)
    else if (entity === 'metric') await deleteBiMetric(item.id)
    else await deleteBiDimension(item.id)
    MessagePlugin.success(t('bi.deleted'))
    await refresh(entity)
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.deleteFailed')))
  }
}

const testDatasource = async (item: BiDatasource) => {
  testingId.value = item.id
  try {
    const response: any = await testBiDatasource(item.id)
    if (response?.success) MessagePlugin.success(t('bi.testSucceeded'))
    else MessagePlugin.warning(response?.message || t('bi.testFailed'))
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.testFailed')))
  } finally {
    testingId.value = ''
  }
}

const reindex = async (item: BiDataset) => {
  reindexingId.value = item.id
  try {
    const response: any = await reindexBiDataset(item.id)
    const result = response?.data
    MessagePlugin.success(
      t('bi.reindexSucceeded', { elements: result?.elements ?? 0, dimension: result?.dimension ?? 0 })
    )
  } catch (e) {
    MessagePlugin.error(errorMessage(e, t('bi.reindexFailed')))
  } finally {
    reindexingId.value = ''
  }
}

// refresh reloads the lists a change touches.
const refresh = async (entity: BiEntity) => {
  if (entity === 'datasource') await loadDatasources()
  else if (entity === 'dataset') await loadDatasets()
  else if (entity === 'metric') await loadMetrics()
  else await loadDimensions()
}

watch(metricDatasetId, () => {
  loadMetrics()
})
watch(dimensionDatasetId, () => {
  loadDimensions()
})
</script>

<style lang="less" scoped>
.bi-management {
  padding: 16px 24px 32px;
}

.section-header {
  margin-bottom: 16px;
}

.section-description {
  margin: 4px 0 0;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.bi-toolbar {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 12px;
}

.bi-dataset-picker {
  width: 220px;
}

.bi-list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.bi-item {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  padding: 12px;
  margin-bottom: 8px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
}

.bi-item__title {
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.bi-item__code {
  margin-left: 6px;
  font-family: var(--app-font-mono, monospace);
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.bi-item__meta {
  margin-top: 2px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.bi-item__actions {
  display: flex;
  gap: 4px;
  align-items: flex-start;
  flex-shrink: 0;
}

.bi-state {
  padding: 24px;
  text-align: center;
  color: var(--td-text-color-placeholder);
  font-style: italic;
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-sm);
}

.bi-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 16px;
}

.bi-form-item--wide {
  grid-column: span 2;
}
</style>
