package chatbi

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// ClarifyError is a question for the user instead of a guess.
//
// Whenever the pipeline cannot be sure what a question means, it returns
// this error rather than a number. It never drops a condition or a column to
// make a query fit: a query that answers a slightly different question is
// worse than no answer.
type ClarifyError struct {
	// Question is the sentence the agent asks the user.
	Question string
	// Options are the choices the user can pick from, when there are any.
	Options []string
	// Reason explains, in one line, what was unclear.
	Reason string
}

// Error implements the error interface.
func (e *ClarifyError) Error() string {
	if e.Reason == "" {
		return e.Question
	}
	return e.Reason + ": " + e.Question
}

// NewClarifyError builds a clarification.
func NewClarifyError(question string, options []string, reason string) *ClarifyError {
	return &ClarifyError{Question: question, Options: options, Reason: reason}
}

// Candidates is the set of semantic elements one question may use.
//
// It holds exactly one dataset. A question that needs elements from two
// datasets is refused before it reaches this point, because the MVP renders
// a single table and never invents a JOIN.
type Candidates struct {
	Dataset    *types.BiDataset
	Metrics    []*types.BiMetric
	Dimensions []*types.BiDimension
}

// MetricByName returns the metric with the given technical name.
func (c *Candidates) MetricByName(name string) *types.BiMetric {
	for _, metric := range c.Metrics {
		if metric.BizName == name {
			return metric
		}
	}
	return nil
}

// DimensionByName returns the dimension with the given technical name.
func (c *Candidates) DimensionByName(name string) *types.BiDimension {
	for _, dimension := range c.Dimensions {
		if dimension.BizName == name {
			return dimension
		}
	}
	return nil
}

// ElementNames returns every technical name a question may use.
func (c *Candidates) ElementNames() []string {
	names := make([]string, 0, len(c.Metrics)+len(c.Dimensions))
	for _, metric := range c.Metrics {
		names = append(names, metric.BizName)
	}
	for _, dimension := range c.Dimensions {
		names = append(names, dimension.BizName)
	}
	return names
}

// aggregatePattern catches an aggregation written into the semantic
// representation. The grammar already rejects function calls; this is the
// belt to that pair of braces, and it names the offence in the error.
var aggregatePattern = regexp.MustCompile(`(?i)\b(sum|avg|count|min|max|count_distinct|stddev|variance)\s*\(`)

// CorrectPlan checks the plan against the candidates and rewrites what it
// can.
//
// It returns the corrected plan, the warnings to show the user, and an error
// when the question cannot be answered without guessing.
func CorrectPlan(plan *SemanticPlan, candidates *Candidates, rawSQL string) (*SemanticPlan, []string, error) {
	if plan == nil {
		return nil, nil, NewClarifyError("我沒有看懂這個問題，可以換個說法嗎？", nil, "空的查詢")
	}
	if candidates == nil || candidates.Dataset == nil {
		return nil, nil, NewClarifyError(
			"目前沒有可用的語意模型，請先建立一個再問數。", nil, "沒有語意模型")
	}

	// C3: the semantic representation never carries an aggregation. The
	// metric definition is the only place an aggregation may live.
	if match := aggregatePattern.FindString(rawSQL); match != "" {
		return nil, nil, NewClarifyError(
			"請不要在問題裡指定加總方式，指标的統計口徑由語意模型決定。",
			nil, "S2SQL 出現聚合函式 "+strings.TrimSpace(match))
	}

	corrected := plan.Clone()
	warnings := []string{}
	aliasIndex := buildAliasIndex(candidates)

	// C1: every name in the plan has to be a semantic element of the
	// candidate set. A name that only matches an alias is replaced by the
	// technical name; a name that matches nothing fails the whole question.
	if err := applyFieldWhitelist(corrected, candidates, aliasIndex); err != nil {
		return nil, nil, err
	}

	// C2: values have to exist in the dimension's value map.
	if err := applyValueMap(corrected, candidates); err != nil {
		return nil, nil, err
	}

	// A relative time becomes a resolved range; the renderer never sees a
	// token.
	if err := extractTimeRanges(corrected, candidates); err != nil {
		return nil, nil, err
	}

	// C4: a dimension that is selected but not grouped would make the
	// aggregation ill-defined.
	added := ensureGroupBy(corrected, candidates)
	if added {
		warnings = append(warnings, "已把未分組的維度補進 GROUP BY。")
	}

	// C5: a question without a time condition gets the dataset's default
	// range, and the user is told about it.
	if err := injectDefaultTimeRange(corrected, candidates, &warnings); err != nil {
		return nil, nil, err
	}

	// C6: a metric definition that would produce a wrong number is refused.
	if err := checkMetricDefinitions(corrected, candidates); err != nil {
		return nil, nil, err
	}

	return corrected, warnings, nil
}

// aliasIndex maps every way of naming an element to its technical name.
type aliasIndex map[string]string

// buildAliasIndex collects the technical name, the display name and every
// alias of every element, normalized.
func buildAliasIndex(candidates *Candidates) aliasIndex {
	index := aliasIndex{}
	add := func(elementName string, names []string) {
		if elementName == "" {
			return
		}
		index[normalizeTerm(elementName)] = elementName
		for _, name := range names {
			if strings.TrimSpace(name) == "" {
				continue
			}
			key := normalizeTerm(name)
			if _, exists := index[key]; !exists {
				index[key] = elementName
			}
		}
	}
	for _, metric := range candidates.Metrics {
		add(metric.BizName, append([]string{metric.Name}, decodeStringList(metric.Alias)...))
	}
	for _, dimension := range candidates.Dimensions {
		add(dimension.BizName, append([]string{dimension.Name}, decodeStringList(dimension.Alias)...))
	}
	return index
}

// normalizeTerm makes a name comparable: trimmed, lower case and with full
// width characters folded to half width.
func normalizeTerm(value string) string {
	return strings.ToLower(strings.TrimSpace(foldWidth(value)))
}

// foldWidth converts full width ASCII characters to their half width form.
func foldWidth(value string) string {
	converted := []rune(value)
	for i, char := range converted {
		if char >= '！' && char <= '～' {
			converted[i] = char - '！' + '!'
		} else if char == '　' {
			converted[i] = ' '
		}
	}
	return string(converted)
}

// applyFieldWhitelist checks every name in the plan and replaces the ones
// that only match an alias.
func applyFieldWhitelist(plan *SemanticPlan, candidates *Candidates, index aliasIndex) error {
	resolve := func(name string, kind string) (string, error) {
		if name == "" {
			return "", NewClarifyError("查詢裡有一個空的欄位名稱。", nil, "空欄位名稱")
		}
		if candidates.MetricByName(name) != nil || candidates.DimensionByName(name) != nil {
			return name, nil
		}
		if resolved, ok := index[normalizeTerm(name)]; ok {
			return resolved, nil
		}
		options := candidates.ElementNames()
		return "", NewClarifyError(
			fmt.Sprintf("「%s」不是目前語意模型裡的欄位，請問你想問的是哪一個？", name),
			options,
			"欄位 "+name+" 不在候選集合內",
		)
	}

	for i := range plan.SelectItems {
		resolved, err := resolve(plan.SelectItems[i].Name, "")
		if err != nil {
			return err
		}
		plan.SelectItems[i].Name = resolved
		plan.SelectItems[i].Kind = elementKind(candidates, resolved)
	}

	for i := range plan.GroupBy {
		resolved, err := resolve(plan.GroupBy[i], "")
		if err != nil {
			return err
		}
		plan.GroupBy[i] = resolved
	}

	for i := range plan.OrderBy {
		resolved, err := resolve(plan.OrderBy[i].Name, "")
		if err != nil {
			return err
		}
		plan.OrderBy[i].Name = resolved
	}

	for _, condition := range plan.Where {
		if err := resolveCondition(condition, resolve); err != nil {
			return err
		}
	}
	for _, condition := range plan.Having {
		if err := resolveCondition(condition, resolve); err != nil {
			return err
		}
	}
	return nil
}

// resolveCondition rewrites the dimension of one condition.
func resolveCondition(condition *PlanCondition, resolve func(string, string) (string, error)) error {
	if condition == nil {
		return nil
	}
	if condition.Dimension != "" {
		resolved, err := resolve(condition.Dimension, "")
		if err != nil {
			return err
		}
		condition.Dimension = resolved
	}
	for _, child := range condition.Children {
		if err := resolveCondition(child, resolve); err != nil {
			return err
		}
	}
	return nil
}

// elementKind reports whether a technical name belongs to a metric or a
// dimension.
func elementKind(candidates *Candidates, name string) string {
	if candidates.MetricByName(name) != nil {
		return PlanItemMetric
	}
	return PlanItemDimension
}

// applyValueMap checks the values of every condition against the dimension's
// value map and rewrites them to the physical value.
func applyValueMap(plan *SemanticPlan, candidates *Candidates) error {
	for _, condition := range plan.Where {
		if err := applyValueMapToCondition(condition, candidates); err != nil {
			return err
		}
	}
	return nil
}

// applyValueMapToCondition rewrites the values of one condition.
func applyValueMapToCondition(condition *PlanCondition, candidates *Candidates) error {
	if condition == nil {
		return nil
	}
	if condition.Dimension != "" {
		dimension := candidates.DimensionByName(condition.Dimension)
		if dimension != nil && !isTimeDimension(dimension) {
			mapping := decodeValueMap(dimension.ValueMap)
			if len(mapping) > 0 {
				for i := range condition.Values {
					physical, ok := lookupValue(mapping, condition.Values[i].Value)
					if !ok {
						return NewClarifyError(
							fmt.Sprintf("「%s」不是%s的有效值，請問你要哪一個？",
								condition.Values[i].Value, dimension.Name),
							nil,
							"值 "+condition.Values[i].Value+" 不在值域映射內",
						)
					}
					condition.Values[i].Value = physical
				}
			}
		}
		// A relative time the model invented is refused rather than guessed.
		for _, value := range condition.Values {
			if value.Kind == LiteralTimeToken && !IsTimeToken(value.Value) {
				return NewClarifyError(
					fmt.Sprintf("我不支援「%s」這種時間說法，可以換成上個月、近 30 天這類寫法嗎？",
						value.Value),
					TimeTokenNames(),
					"未知的時間 token "+value.Value,
				)
			}
		}
	}
	for _, child := range condition.Children {
		if err := applyValueMapToCondition(child, candidates); err != nil {
			return err
		}
	}
	return nil
}

// lookupValue finds the physical value of what the user said.
func lookupValue(mapping map[string]any, spoken string) (string, bool) {
	for key, value := range mapping {
		if normalizeTerm(key) != normalizeTerm(spoken) {
			continue
		}
		switch typed := value.(type) {
		case []any:
			if len(typed) == 0 {
				return "", false
			}
			if first, ok := typed[0].(string); ok {
				return first, true
			}
			return fmt.Sprintf("%v", typed[0]), true
		case string:
			return typed, true
		default:
			return fmt.Sprintf("%v", typed), true
		}
	}
	return "", false
}

// extractTimeRanges turns the relative times of the plan into resolved
// ranges.
//
// A token is a question about a period, not a comparison with a value, so it
// becomes a range over the time dimension instead of an equality. A token on
// something that is not a time dimension is a mistake and is refused.
//
// The tree is rewritten rather than rebuilt: only the leaves that became a
// range are removed, so the other conditions of the same group stay.
func extractTimeRanges(plan *SemanticPlan, candidates *Candidates) error {
	ranges := []TimeRange{}
	kept, err := rewriteTimeConditions(plan.Where, candidates, &ranges)
	if err != nil {
		return err
	}
	plan.Where = kept
	plan.TimeRanges = append(plan.TimeRanges, ranges...)
	return nil
}

// rewriteTimeConditions rewrites a condition list, dropping the leaves that
// became a time range.
func rewriteTimeConditions(
	conditions []*PlanCondition, candidates *Candidates, ranges *[]TimeRange,
) ([]*PlanCondition, error) {
	kept := make([]*PlanCondition, 0, len(conditions))
	for _, condition := range conditions {
		if condition == nil {
			continue
		}
		if len(condition.Children) == 0 && condition.Dimension != "" {
			timeRange, isTime, err := timeRangeOfCondition(condition, candidates)
			if err != nil {
				return nil, err
			}
			if isTime {
				*ranges = append(*ranges, timeRange)
				continue
			}
			kept = append(kept, condition)
			continue
		}
		children, err := rewriteTimeConditions(condition.Children, candidates, ranges)
		if err != nil {
			return nil, err
		}
		if len(children) == 0 && len(condition.Values) == 0 {
			// The group held nothing but ranges.
			continue
		}
		condition.Children = children
		kept = append(kept, condition)
	}
	return kept, nil
}

// timeRangeOfCondition reads a comparison whose value is a relative time.
//
// It reports whether the condition became a range. A time token on something
// that is not a time dimension is refused.
func timeRangeOfCondition(
	condition *PlanCondition, candidates *Candidates,
) (TimeRange, bool, error) {
	dimension := candidates.DimensionByName(condition.Dimension)
	for _, value := range condition.Values {
		if value.Kind != LiteralTimeToken {
			continue
		}
		if !isTimeDimension(dimension) {
			return TimeRange{}, false, NewClarifyError(
				fmt.Sprintf("「%s」不是時間欄位，不能用時間說法篩選。", condition.Dimension),
				nil,
				"時間 token 用在非時間維度上",
			)
		}
		start, end, ok := TimeTokenRange(value.Value)
		if !ok {
			return TimeRange{}, false, NewClarifyError(
				fmt.Sprintf("我不支援「%s」這種時間說法，可以換成上個月、近 30 天這類寫法嗎？",
					value.Value),
				TimeTokenNames(),
				"未知的時間 token "+value.Value,
			)
		}
		return TimeRange{
			Dimension: condition.Dimension,
			Start:     start,
			End:       end,
			Source:    "token",
		}, true, nil
	}
	return TimeRange{}, false, nil
}

// mergeFilters adds the conditions the caller stated outside the question.
//
// The filters arrive as a map of "what the user said" to a value. The name is
// resolved against the candidate set the same way a field in the query is, so
// a filter may name a dimension by its display name. The condition joins the
// plan before the checks run, so the value goes through the value map like
// every other value.
func mergeFilters(plan *SemanticPlan, candidates *Candidates, filters map[string]any) error {
	if len(filters) == 0 {
		return nil
	}
	index := buildAliasIndex(candidates)
	for _, key := range sortedFilterKeys(filters) {
		resolved, ok := index[normalizeTerm(key)]
		if !ok || candidates.DimensionByName(resolved) == nil {
			return NewClarifyError(
				fmt.Sprintf("篩選條件「%s」不是可用的維度，請確認名稱或改用維度的正式名稱。", key),
				candidates.ElementNames(),
				"篩選條件 "+key+" 不是維度",
			)
		}
		literal, err := literalOf(filters[key])
		if err != nil {
			return NewClarifyError(
				fmt.Sprintf("篩選條件「%s」的值我讀不懂，請換一個值。", key),
				nil,
				"篩選條件 "+key+" 的值不合法",
			)
		}
		plan.Where = append(plan.Where, &PlanCondition{
			Op:        OpAnd,
			Dimension: resolved,
			Values:    []PlanLiteral{literal},
		})
	}
	return nil
}

// literalOf turns a filter value into a literal.
func literalOf(value any) (PlanLiteral, error) {
	switch typed := value.(type) {
	case nil:
		return PlanLiteral{}, fmt.Errorf("value is empty")
	case string:
		if typed == "" {
			return PlanLiteral{}, fmt.Errorf("value is empty")
		}
		return PlanLiteral{Kind: LiteralString, Value: typed}, nil
	case bool:
		return PlanLiteral{Kind: LiteralBool, Value: strconv.FormatBool(typed)}, nil
	case float64:
		return PlanLiteral{Kind: LiteralNumber, Value: strconv.FormatFloat(typed, 'f', -1, 64)}, nil
	case float32:
		return PlanLiteral{Kind: LiteralNumber, Value: strconv.FormatFloat(float64(typed), 'f', -1, 32)}, nil
	case int:
		return PlanLiteral{Kind: LiteralNumber, Value: strconv.Itoa(typed)}, nil
	case int64:
		return PlanLiteral{Kind: LiteralNumber, Value: strconv.FormatInt(typed, 10)}, nil
	case json.Number:
		return PlanLiteral{Kind: LiteralNumber, Value: typed.String()}, nil
	default:
		return PlanLiteral{}, fmt.Errorf("unsupported value")
	}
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

// ensureGroupBy adds the selected dimensions that are missing from the group
// list. It reports whether it changed the plan.
func ensureGroupBy(plan *SemanticPlan, candidates *Candidates) bool {
	grouped := map[string]bool{}
	for _, name := range plan.GroupBy {
		grouped[name] = true
	}
	changed := false
	for _, item := range plan.SelectItems {
		if item.Kind != PlanItemDimension {
			continue
		}
		if grouped[item.Name] {
			continue
		}
		grouped[item.Name] = true
		plan.GroupBy = append(plan.GroupBy, item.Name)
		changed = true
	}
	return changed
}

// injectDefaultTimeRange adds the dataset's default time range when the
// question carries no time condition.
func injectDefaultTimeRange(plan *SemanticPlan, candidates *Candidates, warnings *[]string) error {
	dataset := candidates.Dataset
	if dataset == nil || dataset.PartitionTimeField == "" {
		return nil
	}
	if plan.HasConditionOn(dataset.PartitionTimeField) {
		return nil
	}

	defaults := decodeObject(dataset.DefaultTimeRange)
	if len(defaults) == 0 {
		return nil
	}
	key := defaultTimeRangeKey(plan, candidates, defaults)
	entry, ok := defaults[key].(map[string]any)
	if !ok {
		return nil
	}
	startText, _ := entry["start"].(string)
	endText, _ := entry["end"].(string)
	if startText == "" && endText == "" {
		return nil
	}
	start, err := RenderOffset(startText)
	if err != nil {
		return NewClarifyError(
			"語意模型的預設時間區間設定有問題，請聯絡管理員。", nil,
			"預設時間區間無效: "+err.Error())
	}
	end, err := RenderOffset(endText)
	if err != nil {
		return NewClarifyError(
			"語意模型的預設時間區間設定有問題，請聯絡管理員。", nil,
			"預設時間區間無效: "+err.Error())
	}

	plan.TimeRanges = append(plan.TimeRanges, TimeRange{
		Dimension: dataset.PartitionTimeField,
		Start:     start,
		End:       end,
		Source:    "default",
	})
	*warnings = append(*warnings, fmt.Sprintf(
		"問題沒有指定時間範圍，已套用語意模型的預設區間（%s ~ %s）。", startText, endText))
	return nil
}

// defaultTimeRangeKey picks the entry of the default time range that fits
// the question: the granularity of the time dimension it uses, otherwise the
// aggregate entry, otherwise the detail entry.
func defaultTimeRangeKey(
	plan *SemanticPlan, candidates *Candidates, defaults map[string]any,
) string {
	granularity := ""
	for _, dimension := range candidates.Dimensions {
		if !isTimeDimension(dimension) {
			continue
		}
		if plan.HasConditionOn(dimension.BizName) || containsString(plan.GroupBy, dimension.BizName) {
			granularity = dimension.TimeGranularity
			break
		}
	}
	if granularity != "" {
		if _, ok := defaults[granularity]; ok {
			return granularity
		}
	}
	if _, ok := defaults["agg"]; ok {
		return "agg"
	}
	if _, ok := defaults["detail"]; ok {
		return "detail"
	}
	return ""
}

// checkMetricDefinitions refuses a metric whose definition would produce a
// wrong number: an aggregation inside a metric expression, or a reference to
// a metric that does not exist.
func checkMetricDefinitions(plan *SemanticPlan, candidates *Candidates) error {
	used := map[string]bool{}
	for _, name := range plan.MetricNames() {
		used[name] = true
	}
	for _, order := range plan.OrderBy {
		if candidates.MetricByName(order.Name) != nil {
			used[order.Name] = true
		}
	}
	for _, condition := range plan.Having {
		if condition != nil && condition.Dimension != "" {
			used[condition.Dimension] = true
		}
	}

	for name := range used {
		metric := candidates.MetricByName(name)
		if metric == nil {
			continue
		}
		if metric.DefineType == types.BiDefineTypeMetric {
			if aggregatePattern.MatchString(metric.Expr) {
				return NewClarifyError(
					fmt.Sprintf("指標「%s」的定義裡有加總函式，請聯絡管理員修正。", metric.Name),
					nil,
					"指標 "+name+" 的定義含聚合函式")
			}
			for _, referenced := range ReferencedMetrics(metric.Expr) {
				if candidates.MetricByName(referenced) == nil {
					return NewClarifyError(
						fmt.Sprintf("指標「%s」引用了不存在的指標「%s」，請聯絡管理員修正。",
							metric.Name, referenced),
						nil,
						"指標 "+name+" 引用不存在的指標 "+referenced)
				}
			}
		}
	}
	return nil
}

// isTimeDimension reports whether a dimension holds time values.
func isTimeDimension(dimension *types.BiDimension) bool {
	if dimension == nil {
		return false
	}
	if dimension.DimType == types.BiDimTypeTime || dimension.DimType == types.BiDimTypePartitionTime {
		return true
	}
	return dimension.SemanticType == types.BiSemanticTypeDate
}

// containsString reports whether a slice holds a value.
func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// decodeStringList reads a JSON array of strings.
func decodeStringList(raw types.JSON) []string {
	if len(raw) == 0 {
		return nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil
	}
	return values
}

// decodeValueMap reads the dimension's value map.
func decodeValueMap(raw types.JSON) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	values := map[string]any{}
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil
	}
	return values
}

// decodeObject reads a JSON object.
func decodeObject(raw types.JSON) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	values := map[string]any{}
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil
	}
	return values
}
