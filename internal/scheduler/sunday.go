package scheduler

import (
	"strconv"
	"strings"

	"github.com/robfig/cron/v3"
)

// expressionParser reads cron expressions in which Sunday may be 7 as well as 0,
// as in crontab and in the expressions people bring from elsewhere. The library
// stops at 6.
type expressionParser struct{ fields cron.Parser }

func (parser expressionParser) Parse(expression string) (cron.Schedule, error) {
	at := strings.LastIndexAny(strings.TrimRight(expression, " \t"), " \t") + 1
	weekdays := strings.Split(strings.TrimSpace(expression[at:]), ",")
	for index, days := range weekdays {
		weekdays[index] = sundayAsZero(days)
	}
	return parser.fields.Parse(expression[:at] + strings.Join(weekdays, ","))
}

// sundayAsZero rewrites one entry of the weekday field that ends on 7: 7 is 0,
// and 5-7 is 5,6,0. Anything else stays as written.
func sundayAsZero(days string) string {
	span, step, stepped := strings.Cut(days, "/")
	first, last, ranged := strings.Cut(span, "-")
	if !ranged {
		if span == "7" && !stepped {
			return "0"
		}
		return days
	}
	from, err := strconv.Atoi(first)
	if err != nil || last != "7" || from < 0 || from > 7 {
		return days
	}
	every := 1
	if stepped {
		if every, err = strconv.Atoi(step); err != nil || every < 1 {
			return days
		}
	}
	var listed []string
	for day := from; day <= 7; day += every {
		listed = append(listed, strconv.Itoa(day%7))
	}
	return strings.Join(listed, ",")
}
