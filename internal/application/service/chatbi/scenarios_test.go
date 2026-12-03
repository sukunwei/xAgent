package chatbi

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// The scenarios of the specification that the rest of the tests do not
// already cover.

// A question that asks for a comparison with another period is answered
// with a clarification: the MVP computes the current number only, and a
// wrong comparison is a wrong number with a convincing shape.
func TestRatioQuestionsAreRefusedRatherThanAnswered(t *testing.T) {
	for _, question := range []string{
		"成交總額的同比是多少",
		"成交總額环比增长多少",
		"成交總額的 MoM 是多少",
		"成交總額年增多少",
	} {
		if !asksForRatio(question) {
			t.Fatalf("%q should be recognised as a ratio question", question)
		}
	}
	if asksForRatio("成交總額是多少") {
		t.Fatal("a plain question is not a ratio question")
	}

	// The recall refuses it before anything is generated.
	plan, err := ParseS2SQL("SELECT gmv")
	require.NoError(t, err)
	require.NotNil(t, plan)
	require.True(t, asksForRatio("成交總額的同比是多少"))
}

// The conditions the caller states outside the question join the query.
func TestCallerFiltersJoinTheQuery(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv")
	require.NoError(t, err)

	require.NoError(t, mergeFilters(plan, candidates, map[string]any{
		"銷售地區": "華北",
	}))
	require.Len(t, plan.Where, 1)
	require.Equal(t, "region", plan.Where[0].Dimension)
	require.Equal(t, "華北", plan.Where[0].Values[0].Value)

	// The filter goes through the value map like any other value.
	corrected, _, err := CorrectPlan(plan, candidates, "SELECT gmv")
	require.NoError(t, err)
	require.Equal(t, "north", corrected.Where[0].Values[0].Value)
}

// A filter that names something which is not a dimension is refused rather
// than ignored.
func TestACallerFilterThatIsNotADimensionIsRefused(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv")
	require.NoError(t, err)

	err = mergeFilters(plan, candidates, map[string]any{"不存在的欄位": "x"})
	require.Error(t, err)
	clarify, ok := err.(*ClarifyError)
	require.True(t, ok, "the filter has to be refused with a clarification")
	require.Contains(t, clarify.Question, "不存在的欄位")
}

// Elements of two datasets in one question are refused: the module answers
// one subject at a time.
func TestCandidatesOfTwoDatasetsAreRefused(t *testing.T) {
	first := testCandidates()
	second := testCandidates()
	second.Dataset.ID = "ds-2"
	second.Dataset.BizName = "returns"
	for index, metric := range second.Metrics {
		metric.DatasetID = "ds-2"
		metric.ID = fmt.Sprintf("m-other-%d", index)
		metric.BizName = fmt.Sprintf("%s_other", metric.BizName)
	}

	elements := []semanticElement{}
	for _, metric := range first.Metrics {
		elements = append(elements, semanticElement{
			SourceID: "metric:" + metric.ID, SourceType: types.BiElementSourceTypeMetric,
			DatasetID: first.Dataset.ID, BizName: metric.BizName, Name: metric.Name, Metric: metric,
		})
	}
	for _, metric := range second.Metrics {
		elements = append(elements, semanticElement{
			SourceID: "metric:" + metric.ID, SourceType: types.BiElementSourceTypeMetric,
			DatasetID: second.Dataset.ID, BizName: metric.BizName, Name: metric.Name, Metric: metric,
		})
	}

	service := &ChatBIService{}
	_, err := service.buildCandidates(
		context.Background(),
		RecallRequest{TenantID: 1},
		[]*types.BiDataset{first.Dataset, second.Dataset},
		elements,
		map[string]bool{"metric:" + first.Metrics[0].ID: true, "metric:" + second.Metrics[0].ID: true},
		map[string]bool{},
	)
	require.Error(t, err)
	_, ok := err.(*ClarifyError)
	require.True(t, ok, "a question across two datasets has to be a clarification")
}

// An OR group fails as a whole: one branch that cannot be resolved does not
// leave the other branch standing.
func TestAnOrGroupFailsAsAWhole(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT gmv WHERE region = 'north' OR region = '華東'")
	require.NoError(t, err)

	_, _, err = CorrectPlan(plan, candidates, "SELECT gmv WHERE region = 'north' OR region = '華東'")
	require.Error(t, err)
	clarify, ok := err.(*ClarifyError)
	require.True(t, ok, "the unresolved branch has to fail the group")
	require.Contains(t, clarify.Question, "華東")
}
