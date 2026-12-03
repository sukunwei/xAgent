import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

import {
  chartAxes,
  chartSeries,
  formatCompactCN,
  formatValueByFormat,
  kpiValue,
  parseValueFormat,
  resolveChartType
} from './biChart'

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
})

// The chart type follows the shape of the data, within the family the
// recommendation allows.
test('the chart type follows the shape of the data', () => {
  const columns = ['region', 'gmv']
  const rows = [['north', 3000], ['central', 500], ['south', 1500]]

  // A bar of a few shares reads better as a pie.
  assert.equal(
    resolveChartType({ x: 'region', y: 'gmv', type: 'bar' }, columns, rows),
    'pie'
  )

  // A bar with too many categories is a table.
  const many = Array.from({ length: 51 }, (_, index) => [`c${index}`, index])
  assert.equal(
    resolveChartType({ x: 'region', y: 'gmv', type: 'bar' }, ['region', 'gmv'], many),
    'table'
  )

  // A negative share cannot be a pie.
  assert.equal(
    resolveChartType(
      { x: 'region', y: 'gmv', type: 'bar' },
      columns,
      [['north', -10], ['central', 500]]
    ),
    'bar'
  )

  // A number with one row is a number.
  assert.equal(
    resolveChartType({ y: 'gmv', type: 'kpi' }, ['gmv'], [['gmv', 500]]),
    'kpi'
  )
  assert.equal(
    resolveChartType({ y: 'gmv', type: 'kpi' }, ['gmv'], [['gmv', 500], ['gmv', 700]]),
    'table'
  )

  // A trend stays a trend: the shape of the data does not turn it into a
  // distribution.
  assert.equal(
    resolveChartType(
      { x: 'created_at', y: 'gmv', type: 'line', x_role: 'time' },
      ['created_at', 'gmv'],
      [['2026-11-01', 100], ['2026-12-01', 200]]
    ),
    'line'
  )

  // A time axis that does not move has no trend to draw.
  assert.equal(
    resolveChartType(
      { x: 'created_at', y: 'gmv', type: 'line', x_role: 'time' },
      ['created_at', 'gmv'],
      [['2026-12-01', 100], ['2026-12-01', 200]]
    ),
    'table'
  )

  // A table stays a table.
  assert.equal(resolveChartType({ type: 'table' }, columns, rows), 'table')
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

// The number format of the metric decides how the numbers read.
test('the number format decides how a number reads', () => {
  const format = parseValueFormat('#,##0.00')
  assert.deepEqual(format, { decimals: 2, thousands: true, percent: false })
  assert.equal(formatValueByFormat(1234.5, format), '1,234.50')
  assert.equal(formatValueByFormat(1234.5, format, '元'), '1,234.50 元')

  const percent = parseValueFormat('0.0%')
  assert.deepEqual(percent, { decimals: 1, thousands: false, percent: true })
  assert.equal(formatValueByFormat(25.5, percent), '25.5%')

  // A format that cannot be read falls back to the raw value.
  assert.equal(parseValueFormat('abc'), null)
  assert.equal(formatValueByFormat(1234.5, null), '1234.5')
  assert.equal(formatValueByFormat(1234.5, null, '元'), '1234.5 元')
})

// The number card shows a large number the way a Chinese reader expects.
test('the number card compacts a large number', () => {
  assert.equal(formatCompactCN(12345), '1.2 萬')
  assert.equal(formatCompactCN(123456789), '1.2 億')
  assert.equal(formatCompactCN(999), '999')
})

// The card itself has to use it: a helper nobody calls compacts nothing.
test('the number card really shows the compact number', () => {
  const card = component.slice(
    component.indexOf('const kpiText'),
    component.indexOf('const kpiText') + 900
  )
  assert.ok(card.includes('formatCompactCN'), 'the card compacts a large number')
  assert.ok(
    card.includes('>= 10000'),
    'the card switches to the compact form at one wan'
  )
  // The raw value is the untouched one, so the toggle still shows it.
  assert.ok(card.includes('formatValue(value)'), 'the raw value is untouched')
})

// The number of a single-value result is the named metric.
test('the number of a single-value result is the named metric', () => {
  assert.equal(kpiValue({ y: 'gmv', type: 'kpi' }, ['gmv', 'created_at'], [[500, '2026-12-01']]), 500)
  assert.equal(kpiValue(undefined, ['gmv'], []), undefined)
})

// The chart is drawn by the front end; the server sends the shape.
test('the component draws the chart itself', () => {
  assert.ok(component.includes("from 'echarts/core'"))
  assert.ok(component.includes('echarts.init'))
  assert.ok(component.includes('echarts.use'))
  assert.ok(component.includes('PieChart'), 'the pie chart is registered')
})

// The interactions live in the chart options and in the card.
test('the chart can be toggled, read and saved', () => {
  // The legend toggles a series.
  assert.ok(component.includes('selectedMode'))
  // The legend lists the series, not the values of the horizontal axis: a
  // category is not a series, so a legend of categories has nothing to
  // switch off and never appears.
  assert.ok(
    component.includes('series.name ? [series.name] : []'),
    'the legend of a line or a bar lists the metric, not the axis values'
  )
  // The tooltip writes the number in the metric's format.
  assert.ok(component.includes('formatter'))
  assert.ok(component.includes('formatValueByFormat'))
  // The chart can be saved as a picture.
  assert.ok(component.includes('getConnectedDataURL'))
  // The number card switches between the formatted number and the raw one.
  assert.ok(component.includes('toggleRawValue'))
  // The card says which conditions the query used.
  assert.ok(component.includes('bi-filters'))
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
  assert.ok(types.includes('x_role'), 'the chart carries the role of each axis')
  assert.ok(types.includes('value_format'), 'the chart carries the number format')
  assert.ok(types.includes('filters'), 'the chart carries the conditions of the query')
})
