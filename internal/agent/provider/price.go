package provider

// priceTableDate is the date of the prices below. Anthropic and OpenAI publish no prices in their
// APIs, so a cost from this table is always an estimate, shown with this date; the user can
// correct a model's price in the settings. Check the table before each release.
const priceTableDate = "2026-12-10"

// priceTable holds Anthropic's list prices per million tokens (5-minute cache writes). A model
// that is not here has no known price. OpenAI prices are not in the table: the models its API
// lists now were not on a price page this table could be checked against.
var priceTable = map[string]Price{
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	"claude-mythos-5-2": {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10},
	"claude-fable-5-1":  {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
	"claude-mythos-5-1": {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5},
	"claude-fable-5":    {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5},
	"claude-mythos-5":   {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5},
	"claude-opus-5":     {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-8":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-7":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-opus-4-6":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25},
	"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5},
	"claude-sonnet-5":   {Input: 2, Output: 10, CacheRead: 0.20, CacheWrite: 2.5},
	"claude-sonnet-4-6": {Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75},
	// Haiku 5.5's price rises above 100k input tokens; such a call gets no estimate (longInput).
	"claude-haiku-5-5": {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125},
	"claude-haiku-4-5": {Input: 1, Output: 5, CacheRead: 0.10, CacheWrite: 1.25},
}

// longInput names models whose table price holds only up to this many input tokens per call.
var longInput = map[string]int{"claude-haiku-5-5": 100_000}

// TablePrice is the dated table's price for a model, or nil.
func TablePrice(model string) *Price {
	p, ok := priceTable[model]
	if !ok {
		return nil
	}
	p.Source, p.Date = PriceTable, priceTableDate
	return &p
}

// Estimate fills u.Cost from a price (the user's or the table's) when the vendor did not report
// a cost. The result is an estimate and carries the price's source and date.
func Estimate(u *Usage, model string, p *Price) {
	if u.Cost != nil || p == nil || u.Input+u.Output+u.CacheRead+u.CacheWrite == 0 {
		return
	}
	if limit, ok := longInput[model]; ok && p.Source == PriceTable && u.Input+u.CacheRead+u.CacheWrite > limit {
		return
	}
	c := (float64(u.Input)*p.Input + float64(u.Output)*p.Output +
		float64(u.CacheRead)*p.CacheRead + float64(u.CacheWrite)*p.CacheWrite) / 1e6
	u.Cost, u.CostSource, u.CostDate = &c, p.Source, p.Date
}
