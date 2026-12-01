import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

import { chartSeries, kpiValue, resolveChartType } from './biChart'

const component = readFileSync(new URL('./BiQueryResult.vue', import.meta.url), 'utf8')
const renderer = readFileSync(
  new URL('../ToolResultRenderer.vue', import.meta.url),
  'utf8'
)
const types = readFileSync(new URL('../../../../types/tool-results.ts', import.meta.url), 'utf8')

// The chart type comes from the backend, but the front end decides what to do
// with an unknown one: the rows are the result, so they are drawn as a table.
test('an unknown chart type is drawn as a table', () => {
  assert.equal(resolveChartType({ type: 'pie' }), 'table')
  assert.equal(resolveChartType(undefined), 'table')
  assert.equal(resolveChartType({ type: 'line' }), 'line')
  assert.equal(resolveChartType({ type: 'bar' }), 'bar')
  assert.equal(resolveChartType({ type: 'kpi' }), 'kpi')
})

// A number result is the last cell of the first row.
test('the value of a number result is the last cell', () => {
  assert.equal(kpiValue([['north', 1820000]]), 1820000)
  assert.equal(kpiValue([[]]), undefined)
  assert.equal(kpiValue([]), undefined)
})

// A value that is not a number is drawn as zero rather than as "NaN".
test('the chart series holds numbers only', () => {
  const series = chartSeries('bar', [['north', '12'], ['south', 7]], ['north', 'south'])
  assert.ok(series)
  assert.equal(series.type, 'bar')
  assert.deepEqual(series.data, [12, 7])

  assert.equal(chartSeries('table', [['north', 1]], []), null)
  assert.equal(chartSeries('kpi', [['north', 1]], []), null)
})

// The card draws the chart the backend recommended.
test('the component draws the four chart kinds', () => {
  assert.ok(component.includes("chartType === 'kpi'"), 'the card shows a number')
  assert.ok(component.includes('chart-canvas'), 'the card draws a chart')
  assert.ok(component.includes('results-table'), 'the card shows the rows')
  assert.ok(component.includes('bi-warnings'), 'the card shows the warnings')
  assert.ok(component.includes('bi-details'), 'the card shows the statements')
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
