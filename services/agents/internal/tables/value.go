package tables

import (
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"legalai.local/legalai/services/agents/internal/dates"
)

// The kinds of answer a column can ask for.
const (
	Text   = "text"
	YesNo  = "yes_no"
	Date   = "date"
	Amount = "amount"
	Choice = "choice"
)

var money = regexp.MustCompile(`(?i)(₹|\brs\b\.?|\binr\b|\brupees\b|\busd\b|us\$|\$|\beur\b|€|\bgbp\b|£)?\s*(\d{1,3}(?:,\d{2,3})+|\d+)(\.\d+)?\s*(/-)?\s*(lakhs?|lacs?|crores?|thousand|million|billion)?\s*(/-|rupees\b)?`)

var (
	currencies = map[string]string{"₹": "INR", "rs": "INR", "inr": "INR", "rupees": "INR", "usd": "USD", "us$": "USD", "$": "USD", "eur": "EUR", "€": "EUR", "gbp": "GBP", "£": "GBP"}
	times      = map[string]int64{"lakh": 1e5, "lac": 1e5, "crore": 1e7, "thousand": 1e3, "million": 1e6, "billion": 1e9}
)

// Amounts reads the sums of money written in a text, such as "Rs. 2,50,000/-" or
// "₹ 1.5 crore", as "INR 250000". A number without a sign of money is left out.
func Amounts(text string) (out []string) {
	for _, m := range money.FindAllStringSubmatch(text, -1) {
		currency := currencies[strings.TrimSuffix(strings.ToLower(m[1]), ".")]
		if currency == "" && (m[4] != "" || m[6] != "" || strings.HasPrefix(strings.ToLower(m[5]), "la") || strings.HasPrefix(strings.ToLower(m[5]), "cr")) {
			currency = "INR" // these are written for rupees only
		}
		if currency == "" {
			continue
		}
		n, ok := new(big.Rat).SetString(strings.ReplaceAll(m[2], ",", "") + m[3])
		if !ok {
			continue
		}
		if unit := times[strings.TrimSuffix(strings.ToLower(m[5]), "s")]; unit > 0 {
			n.Mul(n, new(big.Rat).SetInt64(unit))
		}
		v := currency + " " + strings.TrimSuffix(strings.TrimRight(n.FloatString(2), "0"), ".")
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func days(text string) (out []string) {
	for _, d := range dates.Find(text) {
		if v := d.Day.Format(time.DateOnly); !d.NoYear && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// settle turns a model's answer into the value of a cell. For a date or an amount
// our own code reads the quoted words, so a model cannot change a figure. It
// returns what to show and what to sort by, or false when the answer does not fit.
func settle(kind string, choices []string, answer, quote string) (shown, value string, ok bool) {
	answer = strings.TrimSpace(answer)
	plain := strings.ToLower(strings.Trim(answer, " ."))
	switch kind {
	case YesNo:
		for _, v := range []string{"yes", "no"} {
			if plain == v || strings.HasPrefix(plain, v+",") || strings.HasPrefix(plain, v+".") || strings.HasPrefix(plain, v+" ") {
				return strings.ToUpper(v[:1]) + v[1:], v, true
			}
		}
		return "", "", false
	case Choice:
		for _, c := range choices {
			if strings.EqualFold(plain, strings.Trim(c, " .")) {
				return c, c, true
			}
		}
		return "", "", false
	case Date, Amount:
		read := days
		if kind == Amount {
			read = Amounts
		}
		there := read(quote)
		if len(there) == 1 {
			return there[0], there[0], true
		}
		for _, v := range read(answer) { // several are quoted, so the answer has to say which
			if slices.Contains(there, v) {
				return v, v, true
			}
		}
		return "", "", false
	}
	return answer, "", answer != ""
}
