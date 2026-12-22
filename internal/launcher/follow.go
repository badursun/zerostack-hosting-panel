package launcher

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// SelfTestFlag makes `zerostack origin` check itself and exit. It must stay for good: older versions
// call it on newer ones.
const SelfTestFlag = "--selftest"

// SelfTest runs the chosen binary once to see whether it can serve what is published. Origin only
// ever starts one that passed: a container that restarts into a broken version would do so for ever.
func (d Decision) SelfTest(ctx context.Context, args, env []string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.Exec, append(append([]string{}, args[1:]...), SelfTestFlag)...)
	cmd.Env = append(append([]string{}, env...), LaunchedEnv+"="+d.Version)
	if out, err := cmd.CombinedOutput(); err != nil {
		text := strings.TrimSpace(string(out))
		return fmt.Errorf("%w: %s", err, text[max(0, len(text)-500):])
	}
	return nil
}

// Follow reports every release that becomes the one to run, until ctx ends. It only looks at the
// state when control wrote a new one.
func Follow(ctx context.Context, o Options, every time.Duration) <-chan Decision {
	found := make(chan Decision)
	go func() {
		defer close(found)
		path := filepath.Join(Releases(o.DataDir), stateFile)
		seen, _ := os.Stat(path)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			st, err := os.Stat(path)
			if err != nil || seen != nil && os.SameFile(st, seen) && st.ModTime().Equal(seen.ModTime()) {
				continue
			}
			seen = st
			if d := Select(o); d.Exec != "" {
				select {
				case found <- d:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return found
}
