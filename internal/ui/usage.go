package ui

import (
	"math/big"
	"strconv"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

// The token usage pages of DESIGN §5.5 (Token usage pages, M6.5 phase 8d) share these helpers:
// how a count and a cost are written, and the row of a usage table.

// noPrice is what a usage row says where its cost would be when none of its messages has a price.
// A cost that is left out is never read as free (CONTRACT §8.1).
const noPrice = "no price"

// groupDigits writes n with a comma between each three digits, so a large count reads at a glance.
func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

// formatCost writes a cost from usage_summary, US dollars as text with nine decimal places, to four
// decimal places, rounded half up. A cost that is not zero but rounds to zero is written "<0.0001", so
// a small cost is never shown as free. Text that is not a cost is returned as it came. The result has
// no currency sign: the page puts one in front.
func formatCost(cost string) string {
	whole, frac, ok := strings.Cut(cost, ".")
	if !ok || len(frac) != 9 {
		return cost
	}
	nano, ok := new(big.Int).SetString(whole+frac, 10)
	if !ok || nano.Sign() < 0 {
		return cost
	}
	// One ten-thousandth of a dollar is 100,000 nano-dollars.
	unit := big.NewInt(100_000)
	tenThousandths := new(big.Int).Add(nano, big.NewInt(50_000))
	tenThousandths.Quo(tenThousandths, unit)
	if tenThousandths.Sign() == 0 {
		if nano.Sign() == 0 {
			return "0.0000"
		}
		return "<0.0001"
	}
	dollars, cents := new(big.Int).QuoRem(tenThousandths, big.NewInt(10_000), new(big.Int))
	return dollars.String() + "." + leftPad4(cents.Int64())
}

// leftPad4 writes n, from 0 to 9999, with leading zeros to four digits.
func leftPad4(n int64) string {
	s := strconv.FormatInt(n, 10)
	return strings.Repeat("0", 4-len(s)) + s
}

// usageRow is one line of a usage table: a label (a model, a step, or "Total"), the message count, the
// five token counts and the cost, each written for the page. Cost is "" when none of the row's
// messages has a price, and the page then says noPrice. Unpriced is how many of its messages had
// none, which the page shows beside a cost that holds only the priced ones.
type usageRow struct {
	Label                             string
	Messages                          string
	Input, Output, CacheRead, Write5m string
	Write1h                           string
	Cost                              string
	Unpriced                          string
	NoPrice                           bool
}

// usageRowOf writes the figures of a set of messages as a table row labelled label.
func usageRowOf(label string, f core.UsageFigures) usageRow {
	row := usageRow{
		Label: label, Messages: groupDigits(f.Messages),
		Input: groupDigits(f.InputTokens), Output: groupDigits(f.OutputTokens),
		CacheRead: groupDigits(f.CacheReadTokens), Write5m: groupDigits(f.CacheWrite5mTokens),
		Write1h: groupDigits(f.CacheWrite1hTokens),
	}
	if f.Cost == "" {
		row.NoPrice = true
	} else {
		row.Cost = formatCost(f.Cost)
	}
	// A row with a cost and some messages without a price says how many, so a partial cost is not
	// read as a whole one.
	if f.UnpricedMessages > 0 && f.Cost != "" {
		row.Unpriced = groupDigits(f.UnpricedMessages)
	}
	return row
}
