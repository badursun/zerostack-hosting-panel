package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type robotsRule struct {
	allow   bool
	pattern string
	re      *regexp.Regexp
}

type robotsRules struct {
	rules      []robotsRule
	crawlDelay time.Duration
	disallow   bool
}

// parseRobots reads the groups that apply to userAgent. Rules of every matching group are
// combined; a longer matching pattern wins, and Allow wins a tie.
func parseRobots(r io.Reader, userAgent string) robotsRules {
	ua := strings.ToLower(userAgent)
	type group struct {
		agents []string
		rules  []robotsRule
		delay  time.Duration
	}
	var groups []group
	var cur *group
	inRules := false
	sc := bufio.NewScanner(io.LimitReader(r, 512<<10))
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(value)
		if name == "user-agent" {
			if cur == nil || inRules {
				groups = append(groups, group{})
				cur = &groups[len(groups)-1]
				inRules = false
			}
			cur.agents = append(cur.agents, strings.ToLower(value))
			continue
		}
		if cur == nil {
			continue
		}
		inRules = true
		switch name {
		case "disallow":
			if value != "" {
				cur.rules = append(cur.rules, robotsRule{pattern: value})
			}
		case "allow":
			if value != "" {
				cur.rules = append(cur.rules, robotsRule{allow: true, pattern: value})
			}
		case "crawl-delay":
			if d, err := parseSeconds(value); err == nil {
				cur.delay = d
			}
		}
	}
	out := robotsRules{}
	for _, g := range groups {
		matches := false
		for _, a := range g.agents {
			if a == "*" || (a != "" && strings.Contains(ua, a)) {
				matches = true
				break
			}
		}
		if !matches {
			continue
		}
		out.rules = append(out.rules, g.rules...)
		if g.delay > out.crawlDelay {
			out.crawlDelay = g.delay
		}
	}
	for i := range out.rules {
		out.rules[i].re = robotsPattern(out.rules[i].pattern)
	}
	return out
}

func parseSeconds(s string) (time.Duration, error) {
	secs, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(secs) || math.IsInf(secs, 0) {
		return 0, fmt.Errorf("invalid crawl-delay %q", s)
	}
	if secs < 0 {
		secs = 0
	}
	if secs > 1e6 {
		secs = 1e6
	}
	return time.Duration(secs * float64(time.Second)), nil
}

func robotsPattern(pattern string) *regexp.Regexp {
	anchored := strings.HasSuffix(pattern, "$")
	if anchored {
		pattern = strings.TrimSuffix(pattern, "$")
	}
	parts := strings.Split(pattern, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	expr := strings.Join(parts, ".*")
	if anchored {
		expr += "$"
	}
	re, err := regexp.Compile("^" + expr)
	if err != nil {
		return regexp.MustCompile("^$")
	}
	return re
}

func (r robotsRules) allows(pathAndQuery string) bool {
	if r.disallow {
		return false
	}
	if len(r.rules) == 0 {
		return true
	}
	bestLen := -1
	allowed := true
	for _, rule := range r.rules {
		if rule.re == nil || !rule.re.MatchString(pathAndQuery) {
			continue
		}
		n := len(rule.pattern)
		if n > bestLen || (n == bestLen && rule.allow) {
			bestLen, allowed = n, rule.allow
		}
	}
	return allowed
}

func fetchRobots(client *http.Client, start *url.URL, userAgent string) robotsRules {
	origin := &url.URL{Scheme: start.Scheme, Host: start.Host}
	robotsURL := origin.ResolveReference(&url.URL{Path: "/robots.txt"})
	req, err := http.NewRequest(http.MethodGet, robotsURL.String(), nil)
	if err != nil {
		return robotsRules{}
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := client.Do(req)
	if err != nil {
		return robotsRules{}
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return robotsRules{disallow: true}
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return robotsRules{}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxRobotsBytes+1))
	if err != nil {
		return robotsRules{}
	}
	if len(body) > maxRobotsBytes {
		// An enormous robots.txt is treated as forbidding the crawl; -ignore-robots
		// remains the explicit override.
		return robotsRules{disallow: true}
	}
	return parseRobots(bytes.NewReader(body), userAgent)
}
