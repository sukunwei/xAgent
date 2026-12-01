package chatbi

import (
	"fmt"
	"strconv"
	"strings"
)

// Relative time is expressed as a closed set of tokens. The language model
// picks a token; the renderer turns it into a range. The model never turns
// "last month" into a date itself: when it guesses wrong it produces a
// plausible but wrong number, which is exactly the failure this module
// exists to remove.
//
// Every range is computed in the database from current_date, never from the
// application clock and never as `now() - INTERVAL`.
var timeTokenRanges = map[string][2]string{
	"@today": {
		"current_date",
		"current_date + INTERVAL '1 day'",
	},
	"@yesterday": {
		"current_date - INTERVAL '1 day'",
		"current_date",
	},
	"@last_7_days": {
		"current_date - INTERVAL '7 days'",
		"current_date + INTERVAL '1 day'",
	},
	"@last_30_days": {
		"current_date - INTERVAL '30 days'",
		"current_date + INTERVAL '1 day'",
	},
	"@last_week": {
		"date_trunc('week', current_date) - INTERVAL '1 week'",
		"date_trunc('week', current_date)",
	},
	"@last_month": {
		"date_trunc('month', current_date) - INTERVAL '1 month'",
		"date_trunc('month', current_date)",
	},
	"@last_quarter": {
		"date_trunc('quarter', current_date) - INTERVAL '3 months'",
		"date_trunc('quarter', current_date)",
	},
	"@last_year": {
		"date_trunc('year', current_date) - INTERVAL '1 year'",
		"date_trunc('year', current_date)",
	},
	"@ytd": {
		"date_trunc('year', current_date)",
		"current_date + INTERVAL '1 day'",
	},
	"@mtd": {
		"date_trunc('month', current_date)",
		"current_date + INTERVAL '1 day'",
	},
}

// TimeTokenNames returns the supported tokens, sorted, for error messages and
// prompt text.
func TimeTokenNames() []string {
	names := make([]string, 0, len(timeTokenRanges))
	for name := range timeTokenRanges {
		names = append(names, name)
	}
	sortStrings(names)
	return names
}

// IsTimeToken reports whether the value is one of the supported tokens.
func IsTimeToken(value string) bool {
	_, ok := timeTokenRanges[value]
	return ok
}

// TimeTokenRange returns the SQL expressions bounding a token.
func TimeTokenRange(token string) (start string, end string, ok bool) {
	bounds, ok := timeTokenRanges[token]
	if !ok {
		return "", "", false
	}
	return bounds[0], bounds[1], true
}

// RenderOffset turns a relative offset such as "-30d" or "now" into the SQL
// expression that bounds it.
//
// The dataset's default time range uses these offsets; they are the same
// idea as the tokens, written for configuration instead of for a question.
func RenderOffset(offset string) (string, error) {
	trimmed := strings.TrimSpace(strings.ToLower(offset))
	switch trimmed {
	case "", "now", "today":
		return "current_date + INTERVAL '1 day'", nil
	case "current_date":
		return "current_date", nil
	}
	if !strings.HasPrefix(trimmed, "-") {
		return "", fmt.Errorf("unsupported time offset %q", offset)
	}
	amountText := trimmed[1:]
	unit, amount, err := splitOffset(amountText)
	if err != nil {
		return "", fmt.Errorf("unsupported time offset %q", offset)
	}
	interval := intervalLiteral(amount, unit)
	return fmt.Sprintf("current_date - INTERVAL '%s'", interval), nil
}

// splitOffset reads the amount and the unit of an offset such as "30d".
func splitOffset(text string) (string, int, error) {
	if text == "" {
		return "", 0, fmt.Errorf("empty offset")
	}
	digits := text
	unit := ""
	for i, char := range text {
		if char >= '0' && char <= '9' {
			continue
		}
		digits = text[:i]
		unit = text[i:]
		break
	}
	amount, err := strconv.Atoi(digits)
	if err != nil || amount < 0 {
		return "", 0, fmt.Errorf("invalid offset amount")
	}
	switch unit {
	case "d", "day", "days":
		return "day", amount, nil
	case "w", "week", "weeks":
		return "week", amount, nil
	case "m", "month", "months":
		return "month", amount, nil
	case "y", "year", "years":
		return "year", amount, nil
	default:
		return "", 0, fmt.Errorf("invalid offset unit")
	}
}

// intervalLiteral renders the amount and the unit as an interval literal.
func intervalLiteral(amount int, unit string) string {
	if amount == 1 {
		return fmt.Sprintf("1 %s", unit)
	}
	return fmt.Sprintf("%d %ss", amount, unit)
}

// sortStrings sorts a small string slice in place. It exists so this package
// does not need to import sort for one call.
func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
