package chatbi

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// The prompt of the semantic parsing step.
//
// The prompt shows the model exactly the elements it may use. Anything the
// model writes outside that set is refused by the grammar and the field
// whitelist, so the prompt is a convenience, not the safety mechanism.

// systemPrompt explains the restricted representation.
const systemPrompt = `你是一個 BI 問數助手。你要把使用者的問題轉換成「語意查詢語法」(S2SQL-Lite)。

規則：
1. 只輸出 SQL，不要解釋，不要 markdown 程式碼區塊。
2. 只能使用下面列出的欄位名稱（技術名），不要自己猜欄位名。
3. 只能寫 SELECT / WHERE / GROUP BY / HAVING / ORDER BY / LIMIT。
4. 不要寫 FROM、不要寫 JOIN、不要寫子查詢、不要寫 WITH、不要寫 SELECT *。
5. 不要寫任何聚合函式（例如 SUM、COUNT、AVG）。加總方式由語意模型決定。
6. 不要寫算術運算式，也不要猜測指標公式。
7. 相對時間請使用時間代號：@today、@yesterday、@last_7_days、@last_30_days、@last_week、@last_month、@last_quarter、@last_year、@ytd、@mtd。使用者明確說出的絕對日期則直接寫日期字面值。
8. 每個欄位最多出現一次，不要取別名。

範例：
問題：上個月華北區各渠道的 GMV
SELECT region, channel, gmv
WHERE region = '華北' AND created_at = '@last_month'
GROUP BY region, channel
ORDER BY gmv DESC
LIMIT 10

問題：這個月的訂單總數
SELECT order_count
WHERE created_at = '@mtd'
`

// BuildPrompt assembles the prompt of one question.
func BuildPrompt(candidates *Candidates, question string, filters map[string]any) string {
	var builder strings.Builder
	builder.WriteString(systemPrompt)
	builder.WriteString("\n可用的語意模型：")
	builder.WriteString(candidates.Dataset.Name)
	builder.WriteString("\n")

	if len(candidates.Metrics) > 0 {
		builder.WriteString("\n指標：\n")
		for _, metric := range sortedMetrics(candidates.Metrics) {
			builder.WriteString("- ")
			builder.WriteString(metric.BizName)
			builder.WriteString("（")
			builder.WriteString(metric.Name)
			builder.WriteString("）")
			if aliases := decodeStringList(metric.Alias); len(aliases) > 0 {
				builder.WriteString(" 別名：" + strings.Join(aliases, "、"))
			}
			if metric.Unit != "" {
				builder.WriteString(" 單位：" + metric.Unit)
			}
			builder.WriteString("\n")
		}
	}

	if len(candidates.Dimensions) > 0 {
		builder.WriteString("\n維度：\n")
		for _, dimension := range sortedDimensions(candidates.Dimensions) {
			builder.WriteString("- ")
			builder.WriteString(dimension.BizName)
			builder.WriteString("（")
			builder.WriteString(dimension.Name)
			builder.WriteString("）")
			if aliases := decodeStringList(dimension.Alias); len(aliases) > 0 {
				builder.WriteString(" 別名：" + strings.Join(aliases, "、"))
			}
			if dimension.DimType == types.BiDimTypeTime || dimension.DimType == types.BiDimTypePartitionTime {
				builder.WriteString(" [時間欄位]")
			}
			builder.WriteString("\n")
		}
	}

	builder.WriteString("\n使用者問題：")
	builder.WriteString(strings.TrimSpace(question))
	builder.WriteString("\n")

	if len(filters) > 0 {
		builder.WriteString("\n使用者另外指定的篩選條件：\n")
		for _, key := range sortedFilterKeys(filters) {
			builder.WriteString(fmt.Sprintf("- %s = %v\n", key, filters[key]))
		}
	}

	return builder.String()
}

// sortedMetrics returns the metrics in a stable order.
func sortedMetrics(metrics []*types.BiMetric) []*types.BiMetric {
	sorted := append([]*types.BiMetric(nil), metrics...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].BizName < sorted[j].BizName
	})
	return sorted
}

// sortedDimensions returns the dimensions in a stable order.
func sortedDimensions(dimensions []*types.BiDimension) []*types.BiDimension {
	sorted := append([]*types.BiDimension(nil), dimensions...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].BizName < sorted[j].BizName
	})
	return sorted
}

// sortedFilterKeys returns the filter keys in a stable order.
func sortedFilterKeys(filters map[string]any) []string {
	keys := make([]string, 0, len(filters))
	for key := range filters {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
