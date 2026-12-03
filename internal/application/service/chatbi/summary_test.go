package chatbi

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// The model never sees the chart: it only sees this text.
//
// Without the note it concludes the tool returned plain rows, draws a chart
// of its own (Mermaid or ASCII bars) and tells the user it cannot produce an
// image — while the interface is showing exactly that image.
func TestTheSummaryTellsTheModelTheChartIsAlreadyShown(t *testing.T) {
	outcome := &Outcome{
		Status: "ok",
		Rows:   [][]any{{"north", 6000}},
	}
	candidates := &Candidates{
		Metrics: []*types.BiMetric{{BizName: "gmv", Name: "成交總額"}},
	}

	message := summarize(outcome, candidates)
	require.Contains(t, message, "介面已把這次結果畫成圖表與表格")
	require.Contains(t, message, "不要自行用 Mermaid")
	require.Contains(t, message, "成交總額")
}

// A result with no rows says so, and still says the picture is there.
func TestTheSummaryOfAnEmptyResultStillPointsAtTheChart(t *testing.T) {
	message := summarize(&Outcome{Status: "ok"}, &Candidates{})
	require.Contains(t, message, "沒有符合的資料")
	require.Contains(t, message, "介面已把這次結果畫成圖表與表格")
}
