package origin

import (
	"slices"
	"strconv"
	"strings"
)

// qvalues parses a header like "br;q=1.0, gzip;q=0.5, *;q=0" into token → q (lowercased).
func qvalues(header string) map[string]float64 {
	out := map[string]float64{}
	for part := range strings.SplitSeq(header, ",") {
		token, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		token = strings.ToLower(strings.TrimSpace(token))
		if token == "" {
			continue
		}
		q := 1.0
		for p := range strings.SplitSeq(params, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= 0 && f <= 1 {
					q = f
				} else {
					q = 0
				}
			}
		}
		if prev, seen := out[token]; !seen || q > prev {
			out[token] = q
		}
	}
	return out
}

// serverEncodingPreference breaks ties between equally acceptable encodings.
var serverEncodingPreference = []string{"br", "gzip", ""}

// chooseEncoding picks the best representation among those available, following the
// client's q-values (RFC 9110 §12.5.3). "" means identity, which is chosen only when no
// listed coding is acceptable. A request without
// Accept-Encoding gets identity. When nothing is acceptable identity is still sent.
func chooseEncoding(header string, available map[string]int64) string {
	if header == "" || len(available) == 0 {
		return ""
	}
	q := qvalues(header)
	star, hasStar := q["*"]
	weight := func(enc string) float64 {
		tokens := map[string][]string{"": {"identity"}, "gzip": {"gzip", "x-gzip"}, "br": {"br"}}[enc]
		for _, t := range tokens {
			if v, ok := q[t]; ok {
				return v
			}
		}
		if hasStar {
			return star
		}
		if enc == "" {
			// Identity is acceptable unless excluded, but a client that lists codings
			// prefers them: give it the lowest positive weight.
			return 0.001
		}
		return 0
	}
	best, bestQ := "", -1.0
	for _, enc := range serverEncodingPreference {
		if enc != "" {
			if _, ok := available[enc]; !ok {
				continue
			}
		}
		if w := weight(enc); w > 0 && w > bestQ {
			best, bestQ = enc, w
		}
	}
	return best
}

// chooseLanguage picks the best of langs for an Accept-Language header, or def.
func chooseLanguage(header string, langs []string, def string) string {
	type pref struct {
		tag string
		q   float64
	}
	var prefs []pref
	for tag, q := range qvalues(header) {
		if q > 0 {
			prefs = append(prefs, pref{tag, q})
		}
	}
	slices.SortStableFunc(prefs, func(a, b pref) int {
		switch {
		case a.q > b.q:
			return -1
		case a.q < b.q:
			return 1
		}
		return strings.Compare(a.tag, b.tag)
	})
	for _, p := range prefs {
		base, _, _ := strings.Cut(p.tag, "-")
		if slices.Contains(langs, p.tag) {
			return p.tag
		}
		if slices.Contains(langs, base) {
			return base
		}
	}
	return def
}
