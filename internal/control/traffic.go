package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"time"

	originserver "github.com/badursun/zerostack-hosting-panel/internal/origin"
)

const (
	trafficEvery  = time.Minute
	loadEvery     = 5 * time.Minute
	sizeEvery     = 6 * time.Hour
	keepHours     = 7 * 24
	keepDays      = 400
	keepLoad      = 24 * time.Hour
	trafficAnswer = 8 << 20
)

// countTraffic asks origin for its counters once a minute and looks at the machine every five, until ctx
// ends. Missing a turn loses nothing: origin keeps counting.
func (s *Server) countTraffic(ctx context.Context) {
	var cpu cpuTimes
	_, cpu = readHostLoad(s.cfg.DataDir, cpu)
	tick := time.NewTicker(trafficEvery)
	defer tick.Stop()
	failing := false
	// The first look at the machine waits a full turn, so that its processor share covers five
	// minutes and not the moment the panel itself was starting.
	lastLoad, lastSize := time.Now(), time.Time{}
	for {
		now := time.Now()
		err := s.collectTraffic(ctx, now)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !failing {
			s.log.Warn("traffic could not be read from origin", "error", err)
		}
		failing = err != nil
		if now.Sub(lastLoad) >= loadEvery {
			var l hostLoad
			l, cpu = readHostLoad(s.cfg.DataDir, cpu)
			if err := s.storeLoad(ctx, now, l); err != nil && ctx.Err() == nil {
				s.log.Warn("server load could not be stored", "error", err)
			}
			lastLoad = now
		}
		if now.Sub(lastSize) >= sizeEvery {
			if n, err := dirBytes(ctx, filepath.Join(s.cfg.DataDir, "content", "sites")); err == nil {
				s.sitesBytes.Store(n)
			}
			lastSize = now
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// dirBytes adds up the files below dir. Files that go away meanwhile do not matter.
func dirBytes(ctx context.Context, dir string) (int64, error) {
	var sum int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			sum += info.Size()
		}
		return nil
	})
	return sum, err
}

func (s *Server) collectTraffic(ctx context.Context, now time.Time) error {
	admin := s.originAdmin()
	if admin == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, admin.BaseURL+"/traffic", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("origin answered %d", res.StatusCode) // an older origin during an update
	}
	var t originserver.Traffic
	if err := json.NewDecoder(io.LimitReader(res.Body, trafficAnswer)).Decode(&t); err != nil {
		return err
	}
	return s.addTraffic(ctx, now, t)
}

// addTraffic adds what is new since the last answer. The last answer is stored in the same transaction:
// neither a stop between the two nor an update that is taken back counts anything twice.
func (s *Server) addTraffic(ctx context.Context, now time.Time, t originserver.Traffic) error {
	type last struct {
		run string
		originserver.SiteTraffic
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		seen := map[string]last{}
		rows, err := tx.QueryContext(ctx, `SELECT site_id, run, requests, bytes, s2xx, s3xx, s4xx, s5xx FROM traffic_seen`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var l last
			if err := rows.Scan(&id, &l.run, &l.Requests, &l.Bytes, &l.S2xx, &l.S3xx, &l.S4xx, &l.S5xx); err != nil {
				rows.Close()
				return err
			}
			seen[id] = l
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		hour, day := now.Unix()/3600, now.In(s.cfg.Location).Format(time.DateOnly)
		for id, c := range t.Sites {
			d := c
			if l, ok := seen[id]; ok && l.run == t.Run && c.Requests >= l.Requests {
				d = originserver.SiteTraffic{Requests: c.Requests - l.Requests, Bytes: max(0, c.Bytes-l.Bytes), S2xx: max(0, c.S2xx-l.S2xx),
					S3xx: max(0, c.S3xx-l.S3xx), S4xx: max(0, c.S4xx-l.S4xx), S5xx: max(0, c.S5xx-l.S5xx)}
			}
			if d.Requests == 0 && d.Bytes == 0 {
				continue
			}
			const add = ` ON CONFLICT DO UPDATE SET requests = requests + excluded.requests, bytes = bytes + excluded.bytes,
				s2xx = s2xx + excluded.s2xx, s3xx = s3xx + excluded.s3xx, s4xx = s4xx + excluded.s4xx, s5xx = s5xx + excluded.s5xx`
			if _, err := tx.ExecContext(ctx, `INSERT INTO traffic_hours VALUES (?, ?, ?, ?, ?, ?, ?, ?)`+add,
				hour, id, d.Requests, d.Bytes, d.S2xx, d.S3xx, d.S4xx, d.S5xx); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO traffic_days VALUES (?, ?, ?, ?, ?, ?, ?, ?)`+add,
				day, id, d.Requests, d.Bytes, d.S2xx, d.S3xx, d.S4xx, d.S5xx); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO traffic_seen VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				id, t.Run, c.Requests, c.Bytes, c.S2xx, c.S3xx, c.S4xx, c.S5xx); err != nil {
				return err
			}
		}
		return nil
	})
}

// storeLoad also drops what has become too old.
func (s *Server) storeLoad(ctx context.Context, now time.Time, l hostLoad) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO server_load VALUES (?, ?, ?, ?, ?, ?)`,
			now.UnixMilli(), l.CPU, l.MemUsed, l.MemTotal, l.DiskUsed, l.DiskTotal); err != nil {
			return err
		}
		for _, q := range []struct {
			sql string
			arg any
		}{
			{`DELETE FROM server_load WHERE at < ?`, now.Add(-keepLoad).UnixMilli()},
			{`DELETE FROM traffic_hours WHERE hour < ?`, now.Unix()/3600 - keepHours},
			{`DELETE FROM traffic_days WHERE day < ?`, now.In(s.cfg.Location).AddDate(0, 0, -keepDays).Format(time.DateOnly)},
		} {
			if _, err := tx.ExecContext(ctx, q.sql, q.arg); err != nil {
				return err
			}
		}
		return nil
	})
}
