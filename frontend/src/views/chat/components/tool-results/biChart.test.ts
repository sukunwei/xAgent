import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

import { chartAxes, chartSeries, kpiValue, resolveChartType } from './biChart'

const component = readFileSync(new URL('./BiQueryResult.vue', import.meta.url), 'utf8')
const renderer = readFileSync(
  new URL('../ToolResultRenderer.vue', import.meta.url),
  'utf8'
)
const types = readFileSync(new URL('../../../../types/tool-results.ts', import.meta.url), 'utf8')

// The payload the backend actually sends.
//
// The columns come back in the order the language model wrote them, and the
// chart names its axes after the columns it reads. This payload has the
// metric first, so a chart that reads the axes by position draws the
// numbers as labels.
const realPayload = {
  chart: { x: 'created_at', y: 'gmv', type: 'line', x_label: '下單時間', y_label: '成交總額' },
  columns: ['gmv', 'created_at'],
  rows: [
    [500, '2026-12-01T07:49:51.902141Z'],
    [1000, '2026-11-29T07:49:51.902141Z']
  ]
}

// The axes are found by name, not by position.
test('the axes come from the columns the chart names', () => {
  const axes = chartAxes(realPayload.chart, realPayload.columns)
  assert.deepEqual(axes, { x: 1, y: 0 })

  const series = chartSeries(realPayload.chart, realPayload.columns, realPayload.rows)
  assert.ok(series)
  assert.equal(series.type, 'line')
  assert.deepEqual(series.labels, [
    '2026-12-01T07:49:51.902141Z',
    '2026-11-29T07:49:51.902141Z'
  ])
  assert.deepEqual(series.data, [500, 1000])
  assert.equal(series.name, '成交總額')
})

// The order of the columns does not matter.
test('the axes are the same whatever the order of the columns', () => {
  const swapped = {
    ...realPayload,
    columns: ['created_at', 'gmv'],
    rows: realPayload.rows.map((row) => [row[1], row[0]])
  }
  const series = chartSeries(swapped.chart, swapped.columns, swapped.rows)
  assert.ok(series)
  assert.deepEqual(series.data, [500, 1000])
  assert.deepEqual(series.labels, [
    '2026-12-01T07:49:51.902141Z',
    '2026-11-29T07:49:51.902141Z'
  ])
})

// A bar chart reads the same way: the dimension is the horizontal axis and
// the metric the vertical one.
test('a bar chart reads the dimension and the metric by name', () => {
  const payload = {
    chart: { x: 'region', y: 'gmv', type: 'bar', x_label: '銷售地區', y_label: '成交總額' },
    columns: ['gmv', 'region'],
    rows: [
      [3000, 'north'],
      [500, 'central']
    ]
  }
  const series = chartSeries(payload.chart, payload.columns, payload.rows)
  assert.ok(series)
  assert.equal(series.type, 'bar')
  assert.deepEqual(series.labels, ['north', 'central'])
  assert.deepEqual(series.data, [3000, 500])
  assert.equal(series.name, '成交總額')
})

// A chart that names a column the result does not have cannot be drawn.
test('a chart whose column is missing is not drawn', () => {
  const missing = {
    chart: { x: 'region', y: 'gmv', type: 'bar' },
    columns: ['gmv', 'created_at'],
    rows: [[500, '2026-12-01']]
  }
  assert.equal(chartAxes(missing.chart, missing.columns), null)
  assert.equal(chartSeries(missing.chart, missing.columns, missing.rows), null)
})

// The card shows the table alone when the chart cannot be drawn.
test('the card draws no canvas when the chart cannot be drawn', () => {
  assert.ok(component.includes('v-else-if="chartData"'))
  assert.ok(component.includes('chart?.dispose()'))
})

// The number of a single-value result is the metric the chart names.
test('the number of a single-value result is the named metric', () => {
  assert.equal(kpiValue({ y: 'gmv', type: 'kpi' }, ['gmv', 'created_at'], [[500, '2026-12-01']]), 500)
  assert.equal(kpiValue(undefined, ['gmv'], []), undefined)
})

// The chart type comes from the backend, but the front end decides what to do
// with an unknown one: the rows are the result, so they are drawn as a table.
test('an unknown chart type is drawn as a table', () => {
  assert.equal(resolveChartType({ type: 'pie' }), 'table')
  assert.equal(resolveChartType(undefined), 'table')
  assert.equal(resolveChartType({ type: 'line' }), 'line')
  assert.equal(resolveChartType({ type: 'bar' }), 'bar')
  assert.equal(resolveChartType({ type: 'kpi' }), 'kpi')
})

// The card draws the chart the backend recommended.
test('the component draws the four chart kinds', () => {
  assert.ok(component.includes("chartType === 'kpi'"), 'the card shows a number')
  assert.ok(component.includes('chart-canvas'), 'the card draws a chart')
  assert.ok(component.includes('results-table'), 'the card shows the rows')
  assert.ok(component.includes('bi-warnings'), 'the card shows the warnings')
  assert.ok(component.includes('bi-details'), 'the card shows the statements')
})

// The chart is drawn by the front end; the server sends the shape.
test('the component draws the chart itself', () => {
  assert.ok(component.includes("from 'echarts/core'"))
  assert.ok(component.includes('echarts.init'))
  assert.ok(component.includes('echarts.use'))
})

// The renderer sends the result to the card.
test('the renderer dispatches the question-answering result', () => {
  assert.ok(renderer.includes("displayType === 'bi_query'"))
  assert.ok(renderer.includes('BiQueryResult'))
  assert.ok(renderer.includes('BiQueryData'))
})

// The fallback stays: a result the renderer does not know is still shown as
// text, so a change upstream cannot make a result disappear.
test('an unknown display type still falls back to the raw output', () => {
  assert.ok(renderer.includes('fallback-output'), 'the raw output fallback has to stay')
  const fallbackIndex = renderer.indexOf('fallback-output')
  const biIndex = renderer.indexOf("displayType === 'bi_query'")
  assert.ok(biIndex > 0 && fallbackIndex > biIndex, 'the BI branch comes before the fallback')
})

// The result type is part of the display type union.
test('the display type union knows the question-answering result', () => {
  assert.ok(types.includes("| 'bi_query'"))
  assert.ok(types.includes('export interface BiQueryData'))
})
