import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const read = (relative: string) => readFileSync(new URL(relative, import.meta.url), 'utf8')

const page = read('./BiManagement.vue')
const fields = read('./fields.ts')
const api = read('../../../api/bi.ts')
const router = read('../../../router/index.ts')
const menu = read('../../../stores/menu.ts')
const locales = ['zh-CN', 'zh-TW', 'en-US', 'ja-JP', 'ko-KR', 'ru-RU']

// The management page is the only way for a person to build a semantic
// model. Without it the module is reachable through the API alone.
test('the semantic layer has a management page', () => {
  assert.ok(page.includes('bi-management'))
  for (const tab of ['datasources', 'datasets', 'metrics', 'dimensions']) {
    assert.ok(page.includes(`bi.tabs.${tab}`), `the page has no ${tab} tab`)
  }
})

// Every entity of the semantic layer is editable on the page.
test('every entity can be created, edited and deleted', () => {
  for (const action of ['createBiDatasource', 'updateBiDatasource', 'deleteBiDatasource',
    'createBiDataset', 'updateBiDataset', 'deleteBiDataset',
    'createBiMetric', 'updateBiMetric', 'deleteBiMetric',
    'createBiDimension', 'updateBiDimension', 'deleteBiDimension']) {
    assert.ok(api.includes(action), `the API client has no ${action}`)
    assert.ok(page.includes(action), `the page never calls ${action}`)
  }
})

// The index is rebuilt from the page: without it the recall has nothing to
// search but the exact names.
test('the page can rebuild the index and test a connection', () => {
  assert.ok(api.includes('/reindex'))
  assert.ok(page.includes('reindexBiDataset'))
  assert.ok(api.includes('/test'))
  assert.ok(page.includes('testBiDatasource'))
})

// The password is write-only. The page must not send back what it received.
test('the datasource password is never read back into the form', () => {
  assert.ok(page.includes("delete source.password"))
})

// The dialog names the entity it edits.
//
// The form edits one entity at a time, and the tabs are plural while the
// entities are singular: a mismatch shows the raw key in the title.
test('the dialog names the entity it edits', () => {
  assert.ok(page.includes('entityTabs'))
  assert.ok(page.includes('bi.editEntity'))
  assert.ok(page.includes('bi.addEntity'))
})

// The page tells the administrator when the workspace has no embedding
// model, because without one the semantic index cannot be built.
test('the page reports a missing embedding model', () => {
  assert.ok(page.includes('embeddingModelReady'))
  assert.ok(page.includes('getTenantDefaultSettings'))
})

// The fields of every entity are declared once, so a new field is a line
// rather than a block of template.
test('the forms are data-driven', () => {
  for (const entity of ['datasource', 'dataset', 'metric', 'dimension']) {
    assert.ok(fields.includes(`${entity}: [`), `the ${entity} has no fields`)
  }
  assert.ok(page.includes('activeFields'))
})

// The route and the menu entry put the page where a person looks for it.
test('the page is reachable', () => {
  assert.ok(router.includes('views/platform/bi/BiManagement.vue'))
  assert.ok(menu.includes("path: 'bi'"))
})

// Every locale has the strings of the page.
test('every locale carries the page strings', () => {
  for (const locale of locales) {
    const content = read(`../../../i18n/locales/${locale}/bi.ts`)
    assert.ok(content.includes('bi: {'), `${locale} has no BI strings`)
    for (const key of ['title', 'description', 'tabs', 'fields', 'reindex']) {
      assert.ok(content.includes(key), `${locale} is missing ${key}`)
    }
  }
})
