// Command samplesite writes the deterministic sample content store used by tests into a
// data directory, for local runs and benchmarks of `zerostack origin`:
//
//	go run ./tools/samplesite -data ./data
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

func main() {
	data := flag.String("data", "./data", "data directory to write (content/ is created inside)")
	big := flag.Bool("big", false, "include a 20 MiB download")
	flag.Parse()
	st, err := testsite.Build(*data, testsite.Options{BigFile: *big})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("sample store written to %s\nhosts: %s %s %s %s\n", st.Dir,
		testsite.AlphaHost, testsite.AlphaWWW, testsite.BetaHost, testsite.OffHost)
}
