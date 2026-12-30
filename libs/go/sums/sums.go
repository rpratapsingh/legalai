// Package sums does the arithmetic of an answer. A model may say which figures to
// use and what to do with them. It never does the sum: every figure is found again
// in its source, and the result and its working come from here.
package sums

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"legalai.local/legalai/libs/go/dates"
)

// What may be worked out.
const (
	Sum        = "sum"        // two or more amounts
	Difference = "difference" // the first amount less the second
	Days       = "days"       // from the first date to the second
	DateAfter  = "date_after" // a date and a length of time
	Interest   = "interest"   // an amount, a yearly rate, and two dates
)

// Kinds lists them for a schema and for the contract.
var Kinds = []string{Sum, Difference, Days, DateAfter, Interest}

// Today may stand in place of a second date. It is the only figure without a source.
const Today = "today"

type is int

const (
	amount is = iota + 1
	day
	rate
	length
)

// Figure is one figure as we read it, not as the model did.
type Figure struct {
	Written string
	Today   bool
	is      is
	paise   int64
	day     time.Time
	rate    *big.Rat // percent a year
	length  dates.Length
}

// Result is what came out, how, and what the lawyer should know about the method.
type Result struct {
	Answer  string
	Working string
	Notes   []string
}

var (
	money = regexp.MustCompile(`(?i)(?:₹|\brs\.?|\binr\b|\brupees\b)\s*(\d[\d,]*(?:\.\d+)?)(\s*(?:lakhs?|lacs?|crores?|cr|thousand|million|billion)\b)?`)
	// "Rs. 5 lakh 20 thousand" and "Rs. 5 to 6 lakh" are not one amount we can read.
	goesOn = regexp.MustCompile(`(?i)^\s*(?:and\s+)?(?:(?:-|–|to|or)\s*)?\d[\d,.]*\s*(?:lakhs?|lacs?|crores?|cr|thousand|hundred)\b`)
	// A bare figure counts only when it is written as an amount is, "5,00,000" or "50000".
	bare     = regexp.MustCompile(`(?:^|[^\d.,/\-])(\d{1,3}(?:,\d{2,3})+(?:\.\d{1,2})?|\d{4,}(?:\.\d{1,2})?)(?:[^\d,/\-]|/-|[,\-]\D|,?$)`)
	rupees   = regexp.MustCompile(`(?i)₹|\brs\b|\binr\b|\brupees?\b`)
	foreign  = regexp.MustCompile(`(?i)(?:\$|€|£|\busd|\beur|\bgbp|\baed)\s*$`)
	percent  = regexp.MustCompile(`(?i)(\d{1,3}(?:\.\d{1,4})?)\s*(?:%|per\s?cent\b)(\s*(?:simple\s+interest\s+)?(?:p\.?\s?a\b\.?|p\.?\s?m\b\.?|per\s+(?:annum|year|month|mensem|day|week|quarter)|a\s+(?:year|month)|yearly|annually|monthly|quarterly|every\s+month))?`)
	yearly   = regexp.MustCompile(`(?i)p\.?\s?a|annum|year|annually`)
	manifold = map[string]int64{"": 1, "thousand": 1e3, "lakh": 1e5, "lac": 1e5, "crore": 1e7, "cr": 1e7}
)

// paise reads "2,50,000.50" times lakh or crore. Too many digits are refused.
func paise(digits, unit string) (int64, bool) {
	unit = strings.TrimSpace(strings.ToLower(unit))
	if unit != "cr" {
		unit = strings.TrimSuffix(unit, "s")
	}
	times, ok := manifold[unit]
	digits = strings.TrimRight(strings.ReplaceAll(digits, ",", ""), ".")
	if !ok || len(digits) > 14 {
		return 0, false
	}
	n, ok := new(big.Rat).SetString(digits)
	if !ok {
		return 0, false
	}
	n.Mul(n, big.NewRat(times*100, 1))
	return n.Num().Int64(), n.IsInt() && n.Num().IsInt64() && n.Num().Int64() < 1e16
}

// amounts lists the sums of money a text gives in rupees.
func amounts(text string) (out []int64) {
	for _, m := range money.FindAllStringSubmatchIndex(text, -1) {
		if goesOn.MatchString(text[m[1]:]) {
			continue
		}
		unit := ""
		if m[4] >= 0 {
			unit = text[m[4]:m[5]]
		}
		if n, ok := paise(text[m[2]:m[3]], unit); ok {
			out = append(out, n)
		}
	}
	return out
}

// plain lists figures without a sign beside them, as in the column of an invoice.
func plain(text string) (out []int64) {
	for from := 0; from < len(text); {
		m := bare.FindStringSubmatchIndex(text[from:])
		if m == nil {
			break
		}
		if !foreign.MatchString(text[:from+m[2]]) {
			if n, ok := paise(text[from+m[2]:from+m[3]], ""); ok {
				out = append(out, n)
			}
		}
		from += m[3]
	}
	return out
}

type share struct {
	rate   *big.Rat
	yearly bool
	said   bool // the file says for how long
}

func rates(text string) (out []share) {
	for _, m := range percent.FindAllStringSubmatch(text, -1) {
		if n, ok := new(big.Rat).SetString(m[1]); ok && n.Sign() > 0 {
			out = append(out, share{n, m[2] != "" && yearly.MatchString(m[2]), m[2] != ""})
		}
	}
	return out
}

func days(text string) (out []time.Time) {
	for _, d := range dates.Find(text) {
		if !d.NoYear {
			out = append(out, d.Day)
		}
	}
	return out
}

// limits reads lengths of time. A bare "30 days" counts only after "within".
func limits(text string) []dates.Limit { return dates.FindLimits(text) }

// Read finds a figure the model pointed at in its source. The figure must stand
// there as a whole: "Rs. 5" is not a reading of "Rs. 5 lakh".
func Read(value, source string, now time.Time) (Figure, bool) {
	value = strings.Join(strings.Fields(value), " ")
	figure := Figure{Written: value}
	if strings.EqualFold(value, Today) {
		figure.is, figure.Today, figure.day = day, true, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		figure.Written = "today, " + words(figure.day)
		return figure, true
	}
	if len(value) > 80 {
		return figure, false
	}
	if said := rates(value); len(said) == 1 {
		// The file's own words say whether the rate is yearly, not the model's.
		found := slices.DeleteFunc(rates(source), func(s share) bool { return s.rate.Cmp(said[0].rate) != 0 })
		if len(found) == 0 || slices.ContainsFunc(found, func(s share) bool { return !s.yearly }) {
			return figure, false
		}
		figure.is, figure.rate = rate, said[0].rate
		return figure, true
	}
	if said := days(value); len(said) == 1 {
		if !slices.ContainsFunc(days(source), said[0].Equal) {
			return figure, false
		}
		figure.is, figure.day = day, said[0]
		return figure, true
	}
	if said := amounts(value); len(said) == 1 {
		if !slices.Contains(amounts(source), said[0]) && !(rupees.MatchString(source) && slices.Contains(plain(source), said[0])) {
			return figure, false
		}
		figure.is, figure.paise = amount, said[0]
		return figure, true
	}
	if said := plain(value); len(said) == 1 && rupees.MatchString(source) {
		if !slices.Contains(plain(source), said[0]) {
			return figure, false
		}
		figure.is, figure.paise = amount, said[0]
		return figure, true
	}
	if said := limits("within " + value + " of receipt"); len(said) == 1 && said[0].Cannot == "" {
		same := slices.DeleteFunc(limits(source), func(l dates.Limit) bool { return l.Count != said[0].Count || l.Unit != said[0].Unit })
		if len(same) == 0 || slices.ContainsFunc(same, func(l dates.Limit) bool { return l.Cannot != "" || l.Before }) {
			return figure, false
		}
		figure.is, figure.length = length, same[0].Length
		return figure, true
	}
	return figure, false
}

// Work does the sum. It refuses figures that do not fit the kind, so a wrong
// request ends in no answer and not in a wrong one.
func Work(kind string, figures []Figure) (Result, bool) {
	byKind := map[is][]Figure{}
	for _, f := range figures {
		byKind[f.is] = append(byKind[f.is], f)
	}
	only := func(kind is, n int) bool { return len(byKind[kind]) == n && len(figures) == n }
	switch kind {
	case Sum:
		if len(figures) < 2 || !only(amount, len(figures)) {
			return Result{}, false
		}
		total, parts := int64(0), []string{}
		for _, f := range figures {
			total += f.paise
			parts = append(parts, Rupees(f.paise))
		}
		return Result{Answer: Rupees(total), Working: strings.Join(parts, " + ") + " = " + Rupees(total)}, true
	case Difference:
		if !only(amount, 2) {
			return Result{}, false
		}
		a, b := figures[0].paise, figures[1].paise
		return Result{Answer: Rupees(a - b), Working: Rupees(a) + " − " + Rupees(b) + " = " + Rupees(a-b)}, true
	case Days:
		if !only(day, 2) || figures[1].day.Before(figures[0].day) {
			return Result{}, false
		}
		n := between(figures[0].day, figures[1].day)
		return Result{Answer: counted(n), Working: words(figures[0].day) + " to " + words(figures[1].day) + " = " + counted(n), Notes: []string{firstDay}}, true
	case DateAfter:
		if len(figures) != 2 || len(byKind[day]) != 1 || len(byKind[length]) != 1 {
			return Result{}, false
		}
		start, long := byKind[day][0].day, byKind[length][0].length
		end, ok := long.End(start)
		if !ok {
			return Result{}, false
		}
		return Result{Answer: words(end), Working: words(start) + " + " + spell(long) + " = " + words(end), Notes: []string{long.Counted(start)}}, true
	case Interest:
		if len(figures) != 4 || len(byKind[amount]) != 1 || len(byKind[rate]) != 1 || len(byKind[day]) != 2 || byKind[day][1].day.Before(byKind[day][0].day) {
			return Result{}, false
		}
		sum, percent, from, to := byKind[amount][0].paise, byKind[rate][0].rate, byKind[day][0].day, byKind[day][1].day
		n := between(from, to)
		due := new(big.Rat).Mul(big.NewRat(sum, 100*365), percent)
		due.Mul(due, big.NewRat(int64(n), 1))
		out := round(due)
		return Result{
			Answer:  Rupees(out),
			Working: fmt.Sprintf("%s × %s%% a year × %s ÷ 365 = %s", Rupees(sum), trim(percent), counted(n), Rupees(out)),
			Notes:   []string{fmt.Sprintf("Simple interest from %s to %s, on a year of 365 days.", words(from), words(to)), firstDay},
		}, true
	}
	return Result{}, false
}

const firstDay = "The first day is not counted."

func between(a, b time.Time) int { return int(b.Sub(a).Hours() / 24) }

func words(d time.Time) string { return d.Format("2 January 2006") }

func counted(n int) string {
	if n == 1 {
		return "1 day"
	}
	return group(strconv.Itoa(n)) + " days"
}

func spell(l dates.Length) string {
	if l.Count == 1 {
		return "1 " + l.Unit
	}
	return fmt.Sprintf("%d %ss", l.Count, l.Unit)
}

func trim(r *big.Rat) string {
	return strings.TrimRight(strings.TrimRight(r.FloatString(4), "0"), ".")
}

// round gives whole paise; half a paisa goes up.
func round(r *big.Rat) int64 {
	twice := new(big.Int).Mul(r.Num(), big.NewInt(2))
	twice.Add(twice, r.Denom())
	return twice.Quo(twice, new(big.Int).Mul(r.Denom(), big.NewInt(2))).Int64()
}

// Rupees writes 25000000 paise as ₹2,50,000.
func Rupees(n int64) string {
	sign := ""
	if n < 0 {
		sign, n = "−", -n
	}
	out := sign + "₹" + group(strconv.FormatInt(n/100, 10))
	if n%100 > 0 {
		out += fmt.Sprintf(".%02d", n%100)
	}
	return out
}

func group(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
	for len(head) > 2 {
		tail = head[len(head)-2:] + "," + tail
		head = head[:len(head)-2]
	}
	return head + "," + tail
}
