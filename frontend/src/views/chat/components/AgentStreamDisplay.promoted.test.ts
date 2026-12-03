import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const component = readFileSync(
  new URL('./AgentStreamDisplay.vue', import.meta.url),
  'utf8'
)

// A question-answering result is the picture of the answer.
//
// It used to live inside the collapsed "thinking steps" tree, so the user
// saw the model's own drawing (Mermaid, ASCII bars) and concluded there was
// no chart. The result is lifted into the conversation instead.
test('the question-answering result is lifted into the conversation', () => {
  assert.ok(
    component.includes('promotedResults'),
    'the component knows which results are lifted'
  )
  assert.ok(
    component.includes("resolveToolDisplayType(event) === 'bi_query'"),
    'only a question-answering result is lifted'
  )
  // The lifted result is rendered outside the tree.
  const treeEnd = component.indexOf('class="tree-children"')
  const promoted = component.indexOf('class="promoted-result"')
  assert.ok(treeEnd > 0 && promoted > treeEnd, 'the lifted result comes after the steps tree')
  assert.ok(
    component.includes('v-for="event in promotedResults"'),
    'the lifted results are rendered'
  )
})

// It is rendered once: the tree must not show it a second time.
test('the lifted result is not shown twice', () => {
  const suppressions = component.match(/!isPromotedResult\(event\)/g) || []
  assert.ok(
    suppressions.length >= 2,
    'both places that render a tool result skip the lifted one'
  )
})
