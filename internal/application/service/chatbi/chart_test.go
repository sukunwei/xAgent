package chatbi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The chart recommendation tells the front end what each column is.
//
// The front end cannot work out from a column name whether it holds a time
// or a category, and a chart of the wrong kind is worse than no chart.
func TestTheChartRecommendationNamesTheRoleOfEachAxis(t *testing.T) {
	candidates := testCandidates()

	// A time dimension in the group list: a line, with a time axis.
	plan, err := ParseS2SQL("SELECT created_at, gmv GROUP BY created_at")
	require.NoError(t, err)
	spec := RecommendChart(plan, candidates)
	require.Equal(t, ChartTypeLine, spec.Type)
	require.Equal(t, ChartRoleTime, spec.XRole)
	require.Equal(t, ChartRoleMetric, spec.YRole)
	require.Equal(t, "created_at", spec.X)
	require.Equal(t, "gmv", spec.Y)

	// A category dimension: a bar, with a category axis.
	plan, err = ParseS2SQL("SELECT region, gmv GROUP BY region")
	require.NoError(t, err)
	spec = RecommendChart(plan, candidates)
	require.Equal(t, ChartTypeBar, spec.Type)
	require.Equal(t, ChartRoleCategory, spec.XRole)

	// One metric and no dimension: a number, with no horizontal axis.
	plan, err = ParseS2SQL("SELECT gmv")
	require.NoError(t, err)
	spec = RecommendChart(plan, candidates)
	require.Equal(t, ChartTypeKPI, spec.Type)
	require.Equal(t, ChartRoleMetric, spec.YRole)
	require.Empty(t, spec.XRole)
}

// The number format of the metric travels with the recommendation, so the
// front end can show the number the way the metric meant it.
func TestTheChartRecommendationCarriesTheNumberFormat(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT region, gmv GROUP BY region")
	require.NoError(t, err)

	spec := RecommendChart(plan, candidates)
	require.Equal(t, candidates.MetricByName("gmv").DataFormat, spec.ValueFormat)
	require.Equal(t, candidates.MetricByName("gmv").Unit, spec.ValueUnit)
}

// The card says which conditions the query looked at.
//
// The front end has no semantic model: it cannot know that the metric was
// scoped to paid orders, nor that the question was about one region.
func TestTheChartFiltersListTheConditionsOfTheQuery(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT region, gmv WHERE region = '華北' GROUP BY region")
	require.NoError(t, err)
	corrected, _, err := CorrectPlan(plan, candidates, "SELECT region, gmv WHERE region = '華北' GROUP BY region")
	require.NoError(t, err)

	filters := ChartFilters(corrected, candidates, "status = 'PAID'")
	require.Len(t, filters, 2)

	dimension := filters[0]
	require.Equal(t, "dimension", dimension.Kind)
	require.Equal(t, "region", dimension.Dimension)
	require.Equal(t, "銷售地區", dimension.Label)
	require.Equal(t, "north", dimension.Value, "the value is the one the query used")

	scope := filters[1]
	require.Equal(t, "scope", scope.Kind)
	require.Equal(t, "status = 'PAID'", scope.Value)
}

// A query without conditions has nothing to show.
func TestTheChartFiltersAreEmptyWithoutConditions(t *testing.T) {
	candidates := testCandidates()
	plan, err := ParseS2SQL("SELECT region, gmv GROUP BY region")
	require.NoError(t, err)
	corrected, _, err := CorrectPlan(plan, candidates, "SELECT region, gmv GROUP BY region")
	require.NoError(t, err)

	require.Empty(t, ChartFilters(corrected, candidates, ""))
}

// The recommendation is a default, not a promise: the front end may draw a
// pie where a bar was recommended.
func TestThePieTypeIsKnownToTheRecommendation(t *testing.T) {
	// The type the front end may refine towards has to exist in the shared
	// vocabulary, or the two sides disagree about what a pie is.
	require.NotEmpty(t, ChartTypePie)
}
