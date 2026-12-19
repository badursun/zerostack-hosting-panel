package origin

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"sync/atomic"
)

// traffic counts what one site was asked for. Only sums: no address, page or visitor.
type traffic struct {
	requests, bytes, s2xx, s3xx, s4xx, s5xx atomic.Uint64
}

func (t *traffic) add(status int, bytes int64) {
	t.requests.Add(1)
	t.bytes.Add(uint64(bytes))
	switch {
	case status >= 500:
		t.s5xx.Add(1)
	case status >= 400:
		t.s4xx.Add(1)
	case status >= 300:
		t.s3xx.Add(1)
	default:
		t.s2xx.Add(1)
	}
}

// Traffic is the answer of GET /traffic on the internal listener: everything since this process
// started. Run changes with every start, so that the reader knows when counting began anew.
type Traffic struct {
	Run   string                 `json:"run"`
	Sites map[string]SiteTraffic `json:"sites"`
}

// SiteTraffic are the sums of one site.
type SiteTraffic struct {
	Requests int64 `json:"requests"`
	Bytes    int64 `json:"bytes"`
	S2xx     int64 `json:"2xx"`
	S3xx     int64 `json:"3xx"`
	S4xx     int64 `json:"4xx"`
	S5xx     int64 `json:"5xx"`
}

func newRun() string { return rand.Text() }

// keepTraffic gives every site of a new snapshot the counter it had before.
func keepTraffic(prev, next *snapshot) {
	for id, s := range next.siteByID {
		if prev != nil && prev.siteByID[id] != nil {
			s.traffic = prev.siteByID[id].traffic
		} else {
			s.traffic = new(traffic)
		}
	}
}

func (s *Server) serveTraffic(w http.ResponseWriter, _ *http.Request) {
	out := Traffic{Run: s.run, Sites: map[string]SiteTraffic{}}
	if snap := s.h.snap.Load(); snap != nil {
		for id, st := range snap.siteByID {
			if t := st.traffic; t != nil && t.requests.Load() > 0 {
				out.Sites[id] = SiteTraffic{
					Requests: int64(t.requests.Load()), Bytes: int64(t.bytes.Load()),
					S2xx: int64(t.s2xx.Load()), S3xx: int64(t.s3xx.Load()), S4xx: int64(t.s4xx.Load()), S5xx: int64(t.s5xx.Load()),
				}
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
