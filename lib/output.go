package lib

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/fatih/color"
	"gopkg.in/yaml.v3"
)

// Format is an output shape.
type Format string

const (
	// FormatPretty is the human-readable block, and the default for one answer.
	FormatPretty Format = "pretty"
	// FormatJSON is one object keyed by address, and the default for many.
	FormatJSON Format = "json"
	// FormatJSONL is one object per line, for pipelines.
	FormatJSONL Format = "jsonl"
	FormatCSV   Format = "csv"
	FormatYAML  Format = "yaml"
)

// ParseFormat resolves a --format value.
func ParseFormat(s string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "pretty":
		return FormatPretty, nil
	case "json":
		return FormatJSON, nil
	case "jsonl", "ndjson":
		return FormatJSONL, nil
	case "csv":
		return FormatCSV, nil
	case "yaml", "yml":
		return FormatYAML, nil
	}
	return "", fmt.Errorf("unknown format %q; want pretty, json, jsonl, csv or yaml", s)
}

// Opts tunes how answers are rendered.
type Opts struct {
	// Fields selects specific dotted fields. Empty means all of them.
	Fields []string
	// ShowAbsent renders the fields this plan does not include, rather than
	// omitting them.
	ShowAbsent bool
	// AgentSent says the lookup sent a visitor's agent, so ShowAbsent renders
	// user_agent too, which no answer carries otherwise.
	AgentSent bool
	// Color enables ANSI color in the pretty format.
	Color bool
	// Terminal says a person reads the output in one, so CSV spells control characters out too, as the
	// pretty format always does. A file or a pipe gets each cell as it was answered.
	Terminal bool
	// Errors receives each address's failure where the format has no place for it: CSV, whose
	// columns hold none. Nil drops it.
	Errors io.Writer
}

// Writer streams answers in one format.
//
// Streaming rather than collecting, because bulk output is unbounded: a run
// over a /16 must start printing immediately and must never hold every answer
// to serialize them at the end.
type Writer interface {
	// Write emits one answer.
	Write(ip string, v any) error
	// WriteError emits one address's failure, so a bad entry appears in the
	// output next to the good ones instead of vanishing.
	WriteError(ip string, err error) error
	// Close finishes the stream: the closing brace, the final flush.
	Close() error
}

// NewWriter builds a writer for a format.
func NewWriter(w io.Writer, f Format, opts Opts) Writer {
	switch f {
	case FormatCSV:
		return &csvWriter{w: csv.NewWriter(w), opts: opts}
	case FormatJSONL:
		return &jsonlWriter{w: w, fields: opts.Fields}
	case FormatYAML:
		return &yamlWriter{w: w, fields: opts.Fields, answers: map[string]any{}}
	case FormatPretty:
		return &prettyWriter{w: w, opts: opts}
	default:
		return &jsonWriter{w: w, fields: opts.Fields}
	}
}

// selected is what a --field selection keeps of an answer, or the answer as it
// came when nothing was selected, so that output stays what it always was.
func selected(v any, fields []string) (any, error) {
	if len(fields) == 0 {
		return v, nil
	}
	tree, err := asTree(v)
	if err != nil {
		return nil, err
	}
	return selectFields(tree, fields), nil
}

// jsonWriter emits one object keyed by address, written incrementally.
//
// The shape matches what the reference CLI produces, but the bytes go out as
// each answer arrives rather than from a map built in memory first.
type jsonWriter struct {
	w      io.Writer
	fields []string
	count  int
	err    error
}

func (j *jsonWriter) Write(ip string, v any) error {
	v, err := selected(v, j.fields)
	if err != nil {
		return err
	}
	return j.emit(ip, v)
}

func (j *jsonWriter) WriteError(ip string, err error) error {
	return j.emit(ip, map[string]string{"error": err.Error()})
}

func (j *jsonWriter) emit(ip string, v any) error {
	if j.err != nil {
		return j.err
	}
	sep := ",\n"
	if j.count == 0 {
		sep = "{\n"
	}
	key, err := json.Marshal(ip)
	if err != nil {
		return err
	}
	body, err := json.MarshalIndent(v, "  ", "  ")
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(j.w, "%s  %s: %s", sep, key, printableJSON(body)); err != nil {
		j.err = err
		return err
	}
	j.count++
	return nil
}

func (j *jsonWriter) Close() error {
	if j.err != nil {
		return j.err
	}
	if j.count == 0 {
		_, err := fmt.Fprintln(j.w, "{}")
		return err
	}
	_, err := fmt.Fprint(j.w, "\n}\n")
	return err
}

// jsonlWriter emits one compact object per line.
type jsonlWriter struct {
	w      io.Writer
	fields []string
}

func (j *jsonlWriter) Write(_ string, v any) error {
	v, err := selected(v, j.fields)
	if err != nil {
		return err
	}
	return j.emit(v)
}

// WriteError is never narrowed by a selection: an error is not an answer, and
// its line has to say which address it belongs to whatever was selected.
func (j *jsonlWriter) WriteError(ip string, err error) error {
	return j.emit(map[string]string{"ip": ip, "error": err.Error()})
}

func (j *jsonlWriter) emit(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(j.w, "%s\n", printableJSON(body))
	return err
}

func (j *jsonlWriter) Close() error { return nil }

// csvWriter emits a fixed header and one row per answer.
type csvWriter struct {
	w      *csv.Writer
	opts   Opts
	cols   []string
	header bool
}

func (c *csvWriter) columns() []string {
	if c.cols != nil {
		return c.cols
	}
	if len(c.opts.Fields) > 0 {
		c.cols = ExpandFields(c.opts.Fields)
	} else {
		c.cols = Columns
	}
	return c.cols
}

func (c *csvWriter) Write(_ string, v any) error {
	rec, err := Flatten(v)
	if err != nil {
		return err
	}
	if err := c.writeHeader(); err != nil {
		return err
	}
	cols := c.columns()
	row := make([]string, len(cols))
	for i, col := range cols {
		// An absent field is an EMPTY cell and a present false one is "false".
		// That distinction is the only way CSV can carry "not in your plan"
		// apart from "checked, and no".
		row[i] = rec[col].Text
		if c.opts.Terminal {
			row[i] = printable(row[i])
		}
	}
	return c.w.Write(row)
}

func (c *csvWriter) WriteError(ip string, err error) error {
	if hErr := c.writeHeader(); hErr != nil {
		return hErr
	}
	cols := c.columns()
	row := make([]string, len(cols))
	for i, col := range cols {
		if col == "ip" {
			row[i] = ip
		}
	}
	if wErr := c.w.Write(row); wErr != nil || c.opts.Errors == nil {
		return wErr
	}
	_, wErr := fmt.Fprintf(c.opts.Errors, "err: %s: %v\n", ip, err)
	return wErr
}

func (c *csvWriter) writeHeader() error {
	if c.header {
		return nil
	}
	c.header = true
	return c.w.Write(c.columns())
}

func (c *csvWriter) Close() error {
	if err := c.writeHeader(); err != nil {
		return err
	}
	c.w.Flush()
	return c.w.Error()
}

// yamlWriter collects and emits once.
//
// YAML has no streamable mapping form that stays valid mid-write, so this one
// format genuinely holds its answers. It is documented as the wrong choice for
// a large run rather than silently made to look like the others.
type yamlWriter struct {
	w       io.Writer
	fields  []string
	answers map[string]any
}

// Write keeps the answer as its JSON decodes, never as the SDK's Go type,
// whose encoding nests every field under `lookupresponse:`, names it in Go's
// spelling (`iscdn`), prints null for what the plan leaves out and a map of
// nulls for an empty detail object. YAML says what JSON says.
func (y *yamlWriter) Write(ip string, v any) error {
	tree, err := asTree(v)
	if err != nil {
		return err
	}
	if len(y.fields) > 0 {
		tree = selectFields(tree, y.fields)
	}
	y.answers[ip] = tree
	return nil
}

func (y *yamlWriter) WriteError(ip string, err error) error {
	y.answers[ip] = map[string]string{"error": err.Error()}
	return nil
}

func (y *yamlWriter) Close() error {
	enc := yaml.NewEncoder(y.w)
	enc.SetIndent(2)
	if err := enc.Encode(y.answers); err != nil {
		return err
	}
	return enc.Close()
}

// prettyWriter emits the human block, one per answer.
type prettyWriter struct {
	w     io.Writer
	opts  Opts
	count int
}

func (p *prettyWriter) Write(ip string, v any) error {
	rec, err := Flatten(v)
	if err != nil {
		return err
	}
	if p.count > 0 {
		fmt.Fprintln(p.w)
	}
	p.count++
	return WritePretty(p.w, rec, p.opts)
}

func (p *prettyWriter) WriteError(ip string, err error) error {
	if p.count > 0 {
		fmt.Fprintln(p.w)
	}
	p.count++
	bad := color.New(color.FgRed)
	if !p.opts.Color {
		bad.DisableColor()
	}
	_, wErr := fmt.Fprintf(p.w, "%s\n  %s\n", ip, bad.Sprint(err.Error()))
	return wErr
}

func (p *prettyWriter) Close() error { return nil }

// WritePretty renders one answer as a readable block: the fields this plan
// carries, or what a selection or --show-absent names, with '-' for each field
// the answer does not carry.
//
// A detail object that arrived empty prints as {} in all three, never as a '-'
// for each of its fields, which would say the plan leaves them out rather than
// that the flag above it is false.
func WritePretty(w io.Writer, rec Record, opts Opts) error {
	name := color.New(color.FgCyan)
	value := color.New(color.FgGreen)
	yes := color.New(color.FgYellow, color.Bold)
	faint := color.New(color.Faint)
	if !opts.Color {
		for _, c := range []*color.Color{name, value, yes, faint} {
			c.DisableColor()
		}
	}

	fields := rec.Present()
	switch {
	case len(opts.Fields) > 0:
		fields = rec.Selected(opts.Fields)
	case opts.ShowAbsent:
		fields = rec.All(opts.AgentSent)
	}

	rows := rowsOf(rec, fields)
	width := 0
	for _, r := range rows {
		width = max(width, len(r.name))
	}

	for _, r := range rows {
		cell := r.cell
		text := cell.Text
		if !cell.Present {
			if !opts.ShowAbsent && len(opts.Fields) == 0 {
				continue
			}
			text = "-"
		}
		rendered := value.Sprint(text)
		switch {
		case text == "true":
			rendered = yes.Sprint(text)
		case cell.EmptyObject:
			// A present-but-empty detail object says its flag is false.
			rendered = faint.Sprint("{}")
		case text != printable(text):
			rendered = value.Sprint(printable(text))
		case text == "":
			// A present empty string, as the provider of a range the dataset
			// attributes to nobody, is not an empty object.
			rendered = faint.Sprint(`""`)
		case !cell.Present:
			rendered = faint.Sprint(text)
		}
		if _, err := fmt.Fprintf(w, "%s  %s\n", name.Sprintf("%-*s", width, r.name), rendered); err != nil {
			return err
		}
	}

	// Nothing is printed about the fields this plan does not include. It was a
	// summary line here, and on a lookup without a key, where all but a few
	// fields are absent, it was longer than the answer and appeared under every
	// single lookup. --show-absent renders them as rows for anyone who wants them, and
	// the absent-versus-false rule is stated once in the README rather than on
	// every line of output.
	return nil
}

// printable is text with every control character spelled out, as \n or \x1b. A
// banner, a page's title and a certificate's names are whatever the looked-up
// server sends, so raw they could drive the terminal, or forge a row.
func printable(text string) string {
	if !strings.ContainsFunc(text, hidden) {
		return text
	}
	var b strings.Builder
	for _, r := range text {
		if hidden(r) {
			b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hidden reports whether r acts on a terminal or on the text around it instead
// of printing.
func hidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}

// printableJSON is body with the control characters encoding/json leaves raw
// written as \u escapes, which any reader of JSON takes for the same text. The
// ones below DEL it has escaped itself, bar the newlines it indents with.
func printableJSON(body []byte) []byte {
	raw := func(r rune) bool { return r >= unicode.MaxASCII && hidden(r) }
	if !bytes.ContainsFunc(body, raw) {
		return body
	}
	var b bytes.Buffer
	for _, r := range string(body) {
		if raw(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.Bytes()
}

// row is one line of the readable block.
type row struct {
	name string
	cell Cell
}

// rowsOf is the readable block's lines for fields: one each, but web, a list,
// gets one for each field of each server. The first server's are named web.port
// and the second's web.2.port, so a lone one reads as every other service does.
func rowsOf(rec Record, fields []string) []row {
	rows := make([]row, 0, len(fields))
	for _, f := range fields {
		if f != "web" || len(rec[f].Entries) == 0 {
			rows = append(rows, row{f, rec[f]})
			continue
		}
		for i, entry := range rec[f].Entries {
			prefix := f + "."
			if i > 0 {
				prefix = fmt.Sprintf("%s.%d.", f, i+1)
			}
			cells := make(Record, len(entry))
			walk(cells, "", entry)
			for _, name := range entryFields(WebFields, cells) {
				rows = append(rows, row{prefix + name, cells[name]})
			}
		}
	}
	return rows
}

// entryFields is what one entry carries, in order, then any field the API grew
// since this build.
func entryFields(order []string, entry Record) []string {
	var known, extra []string
	for _, name := range order {
		if entry[name].Present {
			known = append(known, name)
		}
	}
	for name := range entry {
		if !slices.Contains(order, name) {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	return append(known, extra...)
}
