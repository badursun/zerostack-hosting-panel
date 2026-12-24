package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/textenc"
	"github.com/badursun/zerostack-hosting-panel/internal/workerproc"
)

// The analysis's time limits: per worker run and for the whole analysis. Variables only so
// that tests about size limits are not decided by a slow machine's clock.
var (
	analyzeWorkerTimeout = 30 * time.Second
	analyzeTotalBudget   = 90 * time.Second
)

const (
	analyzeWorkerInputLimit  = 9 << 20
	analyzeWorkerOutputLimit = 8 << 20
	analyzeWorkerMemory      = 256 << 20
	analyzeTextBatchBytes    = 3 << 20
	analyzeTextBatchItems    = 512
	analyzeImageBatchBytes   = 6 << 20
	analyzeImageBatchItems   = 256
	analyzeImageOutputLimit  = 1 << 20
)

func init() {
	workerproc.Configure("analyze", 1)
	workerproc.Main("analyze", analyzeWorkerInputLimit, analyzeWorkerMemory, func(arg string, input []byte) ([]byte, error) {
		switch arg {
		case "text":
			return analyzeTextWorker(input)
		case "image":
			return analyzeImagesWorker(input)
		}
		return nil, fmt.Errorf("analyze worker: unknown mode %q", arg)
	})
}

type analyzeTextWorkerHeader struct {
	KnownNames []string                `json:"known_names,omitempty"`
	Items      []analyzeTextWorkerItem `json:"items"`
}

type analyzeTextWorkerItem struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	IsHTML bool   `json:"html,omitempty"`
	IsCSS  bool   `json:"css,omitempty"`
}

type analyzeTextBatchResult struct {
	Items []analyzeTextItemResult `json:"items"`
}

type analyzeTextItemResult struct {
	Charset        string   `json:"charset,omitempty"`
	Declared       string   `json:"declared,omitempty"`
	ValidUTF8      bool     `json:"valid_utf8,omitempty"`
	MissingCharset bool     `json:"missing_charset,omitempty"`
	Refs           []string `json:"refs,omitempty"`
	RefsLimited    bool     `json:"refs_limited,omitempty"`
	Names          []string `json:"names,omitempty"`
	Analyzed       bool     `json:"-"`
	SkipReason     string   `json:"-"`
}

type analyzeTextItem struct {
	Path          string
	Text          []byte
	IsHTML, IsCSS bool
}

// analyzeTextWorker handles one batch of site texts in the child process. matched names are
// limited to the site's own file names, so output does not grow with page content.
func analyzeTextWorker(input []byte) ([]byte, error) {
	split := bytes.IndexByte(input, '\n')
	if split < 0 {
		return nil, errors.New("analyze worker: missing header")
	}
	var hdr analyzeTextWorkerHeader
	if err := json.Unmarshal(input[:split], &hdr); err != nil {
		return nil, err
	}
	rest := input[split+1:]
	known := make(map[string]bool, len(hdr.KnownNames))
	for _, name := range hdr.KnownNames {
		known[name] = true
	}
	out := analyzeTextBatchResult{Items: make([]analyzeTextItemResult, 0, len(hdr.Items))}
	for _, it := range hdr.Items {
		if it.Size < 0 || it.Size > len(rest) {
			return nil, errors.New("analyze worker: bad item size")
		}
		text := rest[:it.Size]
		rest = rest[it.Size:]
		info := textenc.InspectBytes(it.Path, text)
		res := analyzeTextItemResult{
			Charset:        info.Charset,
			Declared:       info.Declared,
			ValidUTF8:      info.ValidUTF8,
			MissingCharset: it.IsHTML && !metaCharset.Match(text),
			Names:          scanKnownNames(text, known),
		}
		if it.IsHTML || it.IsCSS {
			res.Refs, res.RefsLimited = scanReferences(text, it.IsHTML, it.IsCSS)
		}
		out.Items = append(out.Items, res)
	}
	if len(rest) != 0 {
		return nil, errors.New("analyze worker: trailing bytes")
	}
	return json.Marshal(out)
}

// scanKnownNames returns the site file names that occur in a text, each once.
func scanKnownNames(text []byte, known map[string]bool) []string {
	if len(known) == 0 {
		return nil
	}
	var seen map[string]bool
	var out []string
	for _, m := range fileNameRe.FindAll(text, -1) {
		name := strings.ToLower(string(m))
		if !known[name] || seen[name] {
			continue
		}
		if seen == nil {
			seen = map[string]bool{}
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

type analyzeImageWorkerHeader struct {
	Items []analyzeImageWorkerItem `json:"items"`
}

type analyzeImageWorkerItem struct {
	Size int `json:"size"`
}

type analyzeImageBatchResult struct {
	Items []analyzeImageResult `json:"items"`
}

type analyzeImageResult struct {
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	OK         bool   `json:"ok,omitempty"`
	Processed  bool   `json:"-"`
	SkipReason string `json:"-"`
}

func analyzeImageData(data []byte) analyzeImageResult {
	res := analyzeImageResult{}
	if len(data) == 0 {
		return res
	}
	if w, h, ok := webpDimensions(data); ok {
		res.Width, res.Height, res.OK = w, h, true
	} else if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		res.Width, res.Height, res.OK = cfg.Width, cfg.Height, true
	}
	return res
}

func analyzeImagesWorker(input []byte) ([]byte, error) {
	split := bytes.IndexByte(input, '\n')
	if split < 0 {
		return nil, errors.New("analyze worker: missing header")
	}
	var hdr analyzeImageWorkerHeader
	if err := json.Unmarshal(input[:split], &hdr); err != nil {
		return nil, err
	}
	rest := input[split+1:]
	out := analyzeImageBatchResult{Items: make([]analyzeImageResult, 0, len(hdr.Items))}
	for _, it := range hdr.Items {
		if it.Size < 0 || it.Size > len(rest) {
			return nil, errors.New("analyze worker: bad item size")
		}
		out.Items = append(out.Items, analyzeImageData(rest[:it.Size]))
		rest = rest[it.Size:]
	}
	if len(rest) != 0 {
		return nil, errors.New("analyze worker: trailing bytes")
	}
	return json.Marshal(out)
}

func encodeAnalyzeTextWorkerInput(knownNames []string, items []analyzeTextItem) ([]byte, error) {
	hdr := analyzeTextWorkerHeader{KnownNames: knownNames, Items: make([]analyzeTextWorkerItem, len(items))}
	total := 0
	for i, it := range items {
		hdr.Items[i] = analyzeTextWorkerItem{
			Path: it.Path, Size: len(it.Text), IsHTML: it.IsHTML, IsCSS: it.IsCSS,
		}
		total += len(it.Text)
	}
	hb, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	total += len(hb) + 1
	if total > analyzeWorkerInputLimit {
		return nil, workerproc.ErrInputTooLarge
	}
	buf := bytes.NewBuffer(make([]byte, 0, total))
	buf.Write(hb)
	buf.WriteByte('\n')
	for _, it := range items {
		buf.Write(it.Text)
	}
	return buf.Bytes(), nil
}

func encodeAnalyzeImagesInput(images [][]byte) ([]byte, error) {
	hdr := analyzeImageWorkerHeader{Items: make([]analyzeImageWorkerItem, len(images))}
	total := 0
	for i, data := range images {
		hdr.Items[i] = analyzeImageWorkerItem{Size: len(data)}
		total += len(data)
	}
	hb, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	total += len(hb) + 1
	if total > analyzeWorkerInputLimit {
		return nil, workerproc.ErrInputTooLarge
	}
	buf := bytes.NewBuffer(make([]byte, 0, total))
	buf.Write(hb)
	buf.WriteByte('\n')
	for _, data := range images {
		buf.Write(data)
	}
	return buf.Bytes(), nil
}

func analyzeTimeout(deadline time.Time) time.Duration {
	d := time.Until(deadline)
	if d <= 0 {
		return 0
	}
	if d > analyzeWorkerTimeout {
		return analyzeWorkerTimeout
	}
	return d
}

func analyzeTextBatch(ctx context.Context, knownNames []string, items []analyzeTextItem, timeout time.Duration) ([]analyzeTextItemResult, error) {
	if timeout <= 0 {
		return nil, workerproc.ErrTimeout
	}
	input, err := encodeAnalyzeTextWorkerInput(knownNames, items)
	if err != nil {
		return nil, err
	}
	out, err := workerproc.Run(ctx, workerproc.Request{
		Mode: "analyze", Arg: "text", Timeout: timeout,
		InputLimit: analyzeWorkerInputLimit, OutputLimit: analyzeWorkerOutputLimit, MemoryBytes: analyzeWorkerMemory,
	}, input)
	if err != nil {
		return nil, err
	}
	var res analyzeTextBatchResult
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	if len(res.Items) != len(items) {
		return nil, errors.New("analyze worker: wrong result count")
	}
	for i := range res.Items {
		res.Items[i].Analyzed = true
	}
	return res.Items, nil
}

// analyzeTexts parses a batch in the child process. If the batch fails, items are retried one
// at a time so only the file that failed is skipped. deadline bounds the whole analysis.
func analyzeTexts(ctx context.Context, knownNames []string, items []analyzeTextItem, deadline time.Time) ([]analyzeTextItemResult, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	res, err := analyzeTextBatch(ctx, knownNames, items, analyzeTimeout(deadline))
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(items) > 1 && errors.Is(err, workerproc.ErrInputTooLarge) {
		mid := len(items) / 2
		left, lerr := analyzeTexts(ctx, knownNames, items[:mid], deadline)
		if lerr != nil {
			return nil, lerr
		}
		right, rerr := analyzeTexts(ctx, knownNames, items[mid:], deadline)
		if rerr != nil {
			return nil, rerr
		}
		return append(left, right...), nil
	}
	if len(items) == 1 {
		return []analyzeTextItemResult{{SkipReason: analyzeSkipReason(err)}}, nil
	}
	out := make([]analyzeTextItemResult, len(items))
	for i := range items {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		r, ierr := analyzeTextBatch(ctx, knownNames, items[i:i+1], analyzeTimeout(deadline))
		if ierr == nil {
			out[i] = r[0]
			continue
		}
		out[i].SkipReason = analyzeSkipReason(ierr)
	}
	return out, nil
}

func analyzeImageBatch(ctx context.Context, images [][]byte, timeout time.Duration) ([]analyzeImageResult, error) {
	if timeout <= 0 {
		return nil, workerproc.ErrTimeout
	}
	input, err := encodeAnalyzeImagesInput(images)
	if err != nil {
		return nil, err
	}
	out, err := workerproc.Run(ctx, workerproc.Request{
		Mode: "analyze", Arg: "image", Timeout: timeout,
		InputLimit: analyzeWorkerInputLimit, OutputLimit: analyzeImageOutputLimit, MemoryBytes: analyzeWorkerMemory,
	}, input)
	if err != nil {
		return nil, err
	}
	var res analyzeImageBatchResult
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	if len(res.Items) != len(images) {
		return nil, errors.New("analyze worker: wrong result count")
	}
	for i := range res.Items {
		res.Items[i].Processed = true
	}
	return res.Items, nil
}

// analyzeImages reads image headers in the child process, retrying one at a time after a
// failed batch so only the image that failed is skipped.
func analyzeImages(ctx context.Context, images [][]byte, deadline time.Time) ([]analyzeImageResult, error) {
	if len(images) == 0 {
		return nil, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	res, err := analyzeImageBatch(ctx, images, analyzeTimeout(deadline))
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(images) > 1 && errors.Is(err, workerproc.ErrInputTooLarge) {
		mid := len(images) / 2
		left, lerr := analyzeImages(ctx, images[:mid], deadline)
		if lerr != nil {
			return nil, lerr
		}
		right, rerr := analyzeImages(ctx, images[mid:], deadline)
		if rerr != nil {
			return nil, rerr
		}
		return append(left, right...), nil
	}
	if len(images) == 1 {
		return []analyzeImageResult{{SkipReason: analyzeSkipReason(err)}}, nil
	}
	out := make([]analyzeImageResult, len(images))
	for i := range images {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		r, ierr := analyzeImageBatch(ctx, images[i:i+1], analyzeTimeout(deadline))
		if ierr == nil {
			out[i] = r[0]
			continue
		}
		out[i].SkipReason = analyzeSkipReason(ierr)
	}
	return out, nil
}

func analyzeSkipReason(err error) string {
	if errors.Is(err, workerproc.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
		return "parse_timeout"
	}
	if errors.Is(err, workerproc.ErrInputTooLarge) || errors.Is(err, workerproc.ErrOutputTooLarge) {
		return "parse_too_large"
	}
	return "parse_failed"
}
