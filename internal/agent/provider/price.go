package provider

import "regexp"

// Anthropic and OpenAI publish no prices in their APIs, so a cost from this table is always an
// estimate, shown with the date of its prices; the user can correct a model's price in the
// settings. Check the table before each release.
const (
	anthropicPriceDate = "2026-12-10" // Anthropic's model documentation
	openAIPriceDate    = "2026-12-24" // https://developers.openai.com/api/docs/pricing, Standard tier
)

// priceTable holds list prices per million tokens. Anthropic: 5-minute cache writes. OpenAI:
// cached input, and the 30-minute cache write where the page lists one (else writes cost nothing
// extra); the -pro models list no cached price, so cached tokens count at the input price. A
// model that is not here has no known price.
var priceTable = map[string]Price{
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10, Date: anthropicPriceDate},
	"claude-mythos-5-2": {Input: 8, Output: 40, CacheRead: 0.20, CacheWrite: 10, Date: anthropicPriceDate},
	"claude-fable-5-1":  {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5, Date: anthropicPriceDate},
	"claude-mythos-5-1": {Input: 10, Output: 50, CacheRead: 0.25, CacheWrite: 12.5, Date: anthropicPriceDate},
	"claude-fable-5":    {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5, Date: anthropicPriceDate},
	"claude-mythos-5":   {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5, Date: anthropicPriceDate},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5, Date: anthropicPriceDate},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheWrite: 5, Date: anthropicPriceDate},
	"claude-opus-5":     {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25, Date: anthropicPriceDate},
	"claude-opus-4-8":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25, Date: anthropicPriceDate},
	"claude-opus-4-7":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25, Date: anthropicPriceDate},
	"claude-opus-4-6":   {Input: 5, Output: 25, CacheRead: 0.50, CacheWrite: 6.25, Date: anthropicPriceDate},
	"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5, Date: anthropicPriceDate},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5, Date: anthropicPriceDate},
	"claude-sonnet-5":   {Input: 2, Output: 10, CacheRead: 0.20, CacheWrite: 2.5, Date: anthropicPriceDate},
	"claude-sonnet-4-6": {Input: 3, Output: 15, CacheRead: 0.30, CacheWrite: 3.75, Date: anthropicPriceDate},
	// Haiku 5.5's price rises above 100k input tokens; such a call gets no estimate (longInput).
	"claude-haiku-5-5": {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125, Date: anthropicPriceDate},
	"claude-haiku-4-5": {Input: 1, Output: 5, CacheRead: 0.10, CacheWrite: 1.25, Date: anthropicPriceDate},

	"gpt-6.3-astra": {Input: 8, Output: 40, CacheRead: 0.40, CacheWrite: 10, Date: openAIPriceDate},
	"gpt-6.2-astra": {Input: 8, Output: 40, CacheRead: 0.40, CacheWrite: 10, Date: openAIPriceDate},
	"gpt-6-astra":   {Input: 10, Output: 50, CacheRead: 1, CacheWrite: 12.5, Date: openAIPriceDate},
	"gpt-6.2-sol":   {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5, Date: openAIPriceDate},
	"gpt-6.1-sol":   {Input: 2, Output: 10, CacheRead: 0.10, CacheWrite: 2.5, Date: openAIPriceDate},
	"gpt-6-sol":     {Input: 2, Output: 10, CacheRead: 0.20, CacheWrite: 2.5, Date: openAIPriceDate},
	"gpt-6.1-terra": {Input: 1, Output: 5, CacheRead: 0.05, CacheWrite: 1.25, Date: openAIPriceDate},
	"gpt-6-luna":    {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheWrite: 0.125, Date: openAIPriceDate},
	"gpt-5.6-sol":   {Input: 5, Output: 30, CacheRead: 0.50, CacheWrite: 6.25, Date: openAIPriceDate},
	"gpt-5.6-terra": {Input: 2, Output: 12, CacheRead: 0.20, CacheWrite: 2.5, Date: openAIPriceDate},
	"gpt-5.6-luna":  {Input: 0.20, Output: 1.20, CacheRead: 0.02, CacheWrite: 0.25, Date: openAIPriceDate},
	"gpt-5.5":       {Input: 5, Output: 30, CacheRead: 0.50, Date: openAIPriceDate},
	"gpt-5.5-pro":   {Input: 30, Output: 180, CacheRead: 30, Date: openAIPriceDate},
	"gpt-5.4":       {Input: 2.50, Output: 15, CacheRead: 0.25, Date: openAIPriceDate},
	"gpt-5.4-pro":   {Input: 30, Output: 180, CacheRead: 30, Date: openAIPriceDate},
	"gpt-5.4-mini":  {Input: 0.75, Output: 4.50, CacheRead: 0.075, Date: openAIPriceDate},
	"gpt-5.4-nano":  {Input: 0.20, Output: 1.25, CacheRead: 0.02, Date: openAIPriceDate},
	"gpt-5.2":       {Input: 1.75, Output: 14, CacheRead: 0.175, Date: openAIPriceDate},
	"gpt-5.2-pro":   {Input: 21, Output: 168, CacheRead: 21, Date: openAIPriceDate},
	"gpt-5.1":       {Input: 1.25, Output: 10, CacheRead: 0.125, Date: openAIPriceDate},
	"gpt-4.1":       {Input: 2, Output: 8, CacheRead: 0.50, Date: openAIPriceDate},
	"gpt-4.1-mini":  {Input: 0.40, Output: 1.60, CacheRead: 0.10, Date: openAIPriceDate},
	"gpt-4o":        {Input: 2.50, Output: 10, CacheRead: 1.25, Date: openAIPriceDate},
	"gpt-4o-mini":   {Input: 0.15, Output: 0.60, CacheRead: 0.075, Date: openAIPriceDate},
}

// longInput names models whose table price holds only up to this many input tokens per call;
// above it the vendor charges more, and such a call gets no estimate.
var longInput = map[string]int{
	"claude-haiku-5-5": 100_000,
	"gpt-6.3-astra":    272_000, "gpt-6.2-astra": 272_000, "gpt-6-astra": 272_000, "gpt-6.2-sol": 272_000,
	"gpt-6.1-sol": 272_000, "gpt-6-sol": 272_000, "gpt-6.1-terra": 272_000, "gpt-6-luna": 272_000,
	"gpt-5.6-sol": 272_000, "gpt-5.6-terra": 272_000, "gpt-5.6-luna": 272_000,
	"gpt-5.5": 272_000, "gpt-5.5-pro": 272_000, "gpt-5.4": 272_000, "gpt-5.4-pro": 272_000,
}

// datedSnapshot is a model id's date suffix (gpt-5.4-mini-2026-03-17): the snapshot of an alias.
var datedSnapshot = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)

// priceKey is the table key of a model: a dated snapshot has its alias's price.
func priceKey(model string) string {
	if _, ok := priceTable[model]; ok {
		return model
	}
	return datedSnapshot.ReplaceAllString(model, "")
}

// TablePrice is the dated table's price for a model, or nil.
func TablePrice(model string) *Price {
	p, ok := priceTable[priceKey(model)]
	if !ok {
		return nil
	}
	p.Source = PriceTable
	return &p
}

// Estimate fills u.Cost from a price (the user's or the table's) when the vendor did not report
// a cost. The result is an estimate and carries the price's source and date.
func Estimate(u *Usage, model string, p *Price) {
	if u.Cost != nil || p == nil || u.Input+u.Output+u.CacheRead+u.CacheWrite == 0 {
		return
	}
	if limit, ok := longInput[priceKey(model)]; ok && p.Source == PriceTable && u.Input+u.CacheRead+u.CacheWrite > limit {
		return
	}
	c := (float64(u.Input)*p.Input + float64(u.Output)*p.Output +
		float64(u.CacheRead)*p.CacheRead + float64(u.CacheWrite)*p.CacheWrite) / 1e6
	u.Cost, u.CostSource, u.CostDate = &c, p.Source, p.Date
}
