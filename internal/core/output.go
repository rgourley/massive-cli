package core

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

// OutputFormats are the values of -o/--output.
var OutputFormats = []string{"json", "table", "ndjson", "csv"}

const maxTableColumns = 8

// maxCellWidth is the widest table cell. A longer value, such as a URL, ends
// in "…". JSON and CSV keep the full value.
const maxCellWidth = 50

// clip returns s cut to width characters, with "…" as the last one when it was cut.
func clip(s string, width int) string {
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	return string(r[:width-1]) + "…"
}

// metadata keys are scalar keys of a response envelope. They are not record data.
var metadata = map[string]bool{"status": true, "request_id": true, "count": true, "next_url": true,
	"message": true, "queryCount": true, "resultsCount": true, "adjusted": true, "truncated": true}

// timeFields are epoch timestamp fields. The table format shows them as UTC times.
var timeFields = map[string]bool{"t": true, "y": true, "timestamp": true, "sip_timestamp": true,
	"participant_timestamp": true, "trf_timestamp": true, "last_updated": true, "window_start": true,
	"updated": true}

// StdoutIsTerminal reports whether stdout is a terminal, so a person reads the output.
func StdoutIsTerminal() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

// DefaultOutput returns MASSIVE_OUTPUT, else table on a terminal, else json.
func DefaultOutput() string {
	if v := os.Getenv("MASSIVE_OUTPUT"); v != "" {
		return strings.ToLower(v)
	}
	if StdoutIsTerminal() {
		return "table"
	}
	return "json"
}

// CheckOutput exits with a usage error when format is not an output format.
func CheckOutput(format string) string {
	f := strings.ToLower(format)
	if !slices.Contains(OutputFormats, f) {
		Dief(ExitUsage, "error: --output %q is not one of %s.", format, strings.Join(OutputFormats, ", "))
	}
	return f
}

// NoColor reports whether output must have no ANSI styles: NO_COLOR is set or stdout is not a terminal.
func NoColor() bool { return os.Getenv("NO_COLOR") != "" || !StdoutIsTerminal() }

// Bold returns text in bold, unless NoColor.
func Bold(text string) string {
	if NoColor() {
		return text
	}
	return "\x1b[1m" + text + "\x1b[0m"
}

// Dim returns text dimmed, unless NoColor.
func Dim(text string) string {
	if NoColor() {
		return text
	}
	return "\x1b[2m" + text + "\x1b[0m"
}

// RecordsPath returns the key path to the records of a response.
// It returns nil when the response is one record.
//
// listKey is the records key that the spec gives for the endpoint. When the
// response has no such key (an empty result), the path is still returned.
func RecordsPath(data any, listKey string) []string {
	obj, ok := data.(*jsonx.Object)
	if !ok {
		return nil
	}
	if results, ok := obj.Get("results"); ok {
		switch r := results.(type) {
		case *jsonx.Object:
			// An indicator response has values. An empty one has only underlying.
			if _, ok := r.Value("values").([]any); ok || r.Has("underlying") {
				return []string{"results", "values"} // indicator responses
			}
			return []string{"results"}
		case []any, nil:
			return []string{"results"}
		}
		return nil
	}
	if listKey != "" && !obj.Has(listKey) {
		return []string{listKey}
	}
	var lists, dicts []string
	for _, k := range obj.Keys() {
		switch obj.Value(k).(type) {
		case []any:
			lists = append(lists, k)
		case *jsonx.Object:
			dicts = append(dicts, k)
		default:
			if !metadata[k] {
				return nil // the top level holds record data
			}
		}
	}
	if len(lists) == 1 && len(dicts) == 0 {
		return lists
	}
	if len(dicts) == 1 && len(lists) == 0 {
		return dicts
	}
	return nil
}

// GetRecords returns the value at path, or nil when a key is absent.
func GetRecords(data any, path []string) any {
	node := data
	for _, key := range path {
		obj, ok := node.(*jsonx.Object)
		if !ok {
			return nil
		}
		node = obj.Value(key)
	}
	return node
}

// WithRecords returns a copy of data with value at path. It returns data when the path is absent.
func WithRecords(data *jsonx.Object, path []string, value any) *jsonx.Object {
	parent, ok := GetRecords(data, path[:len(path)-1]).(*jsonx.Object)
	if !ok || !parent.Has(path[len(path)-1]) {
		return data
	}
	out := data.Copy()
	node := out
	for _, key := range path[:len(path)-1] {
		child := node.Value(key).(*jsonx.Object).Copy()
		node.Set(key, child)
		node = child
	}
	node.Set(path[len(path)-1], value)
	return out
}

// RecordsOf returns the records of a response and whether the response is one record.
func RecordsOf(data any, listKey string) ([]any, bool) {
	if path := RecordsPath(data, listKey); path != nil {
		switch node := GetRecords(data, path).(type) {
		case nil:
			return []any{}, false
		case []any:
			return node, false
		default:
			return []any{node}, true
		}
	}
	if arr, ok := data.([]any); ok {
		return arr, false
	}
	return []any{data}, true
}

// Project returns a record with only the keep fields. A dotted field reads a nested value.
func Project(record any, keep []string) any {
	obj, ok := record.(*jsonx.Object)
	if !ok {
		return record
	}
	out := jsonx.NewObject()
	for _, k := range keep {
		out.Set(k, jsonx.Path(obj, k))
	}
	return out
}

// ParseFields splits a --fields value. It returns nil for "".
func ParseFields(fields string) []string {
	if fields == "" {
		return nil
	}
	var out []string
	for _, f := range strings.Split(fields, ",") {
		out = append(out, strings.TrimSpace(f))
	}
	return out
}

// Sanitize replaces control characters with their escaped form, e.g. ESC -> \x1b.
// Text from the API goes through it before it reaches a terminal, so a value
// cannot move the cursor, change colors, or set the window title. Tab stays.
func Sanitize(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, isControl) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1: // a byte that is not UTF-8, e.g. a raw 0x9b
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case isControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

func isControl(r rune) bool {
	return (r < 0x20 && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

// cell returns the table text of a value. It is for a terminal, so control characters are escaped.
func cell(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return Sanitize(v)
	case bool:
		if v {
			return "True"
		}
		return "False"
	case json.Number:
		return jsonx.PythonNumber(v)
	}
	return jsonx.MustMarshal(value, 0)
}

// csvCell returns the CSV text of a value. CSV is data, so the text stays as the API sent it.
func csvCell(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return cell(value)
}

// Display returns the table text of a value. An epoch timestamp field shows as
// a date when it is midnight in UTC or in New York, else as a UTC time. A
// decimal number is rounded (see tableCell). JSON and CSV keep the exact values.
func Display(name string, value any) string {
	if moment, ok := timeValue(name, value); ok {
		if isMidnight(moment) {
			return moment.UTC().Format(time.DateOnly)
		}
		return moment.UTC().Format(time.DateTime) + " UTC"
	}
	return tableCell(value)
}

// timeValue returns the time of an epoch timestamp field, in seconds, milliseconds, or nanoseconds.
func timeValue(name string, value any) (time.Time, bool) {
	leaf := name[strings.LastIndex(name, ".")+1:]
	n, ok := jsonx.Int(value)
	isTime := timeFields[leaf] || strings.HasSuffix(leaf, "_updated") || strings.HasSuffix(leaf, "_timestamp")
	if !ok || !isTime || n <= 1_000_000_000 {
		return time.Time{}, false
	}
	switch {
	case n > 100_000_000_000_000_000:
		return time.Unix(0, n), true
	case n > 100_000_000_000:
		return time.UnixMilli(n), true
	}
	return time.Unix(n, 0), true
}

// isMidnight reports whether t is midnight in UTC (a crypto or forex day bar)
// or in New York (a US stock day bar).
func isMidnight(t time.Time) bool {
	u := t.UTC()
	if u.Hour() == 0 && u.Minute() == 0 && u.Second() == 0 && u.Nanosecond() == 0 {
		return true
	}
	for _, offset := range []int{4, 5} {
		local := u.Add(-time.Duration(offset) * time.Hour)
		if local.Hour() == 0 && local.Minute() == 0 && local.Second() == 0 && local.Nanosecond() == 0 &&
			newYorkOffset(local) == offset {
			return true
		}
	}
	return false
}

// newYorkOffset returns the hours that New York is behind UTC at midnight of the
// date of t: 4 in daylight time, else 5. Daylight time starts on the second
// Sunday of March and ends on the first Sunday of November, at 2:00.
func newYorkOffset(t time.Time) int {
	sunday := func(month time.Month, n int) time.Time {
		first := time.Date(t.Year(), month, 1, 0, 0, 0, 0, time.UTC)
		return first.AddDate(0, 0, (7-int(first.Weekday()))%7+7*(n-1))
	}
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	if day.After(sunday(time.March, 2)) && !day.After(sunday(time.November, 1)) {
		return 4
	}
	return 5
}

// tableCell returns the table text of a value: like cell, but a decimal number is rounded to
// 6 significant digits, with at least 2 decimals when it is 1 or more.
func tableCell(value any) string {
	var f float64
	switch v := value.(type) {
	case json.Number:
		if !strings.ContainsAny(string(v), ".eE") {
			return string(v)
		}
		parsed, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return string(v)
		}
		f = parsed
	case float64:
		f = v
	default:
		return cell(value)
	}
	a := math.Abs(f)
	switch {
	case a >= 100_000 && f == math.Trunc(f):
		return strconv.FormatFloat(f, 'f', 0, 64) // a volume sent as a decimal
	case a >= 1:
		// 6 significant digits, and at least 2 decimals: 344.698, 60481.23, 1.08127.
		// Zeros past the second decimal go, so 345.87 does not show as 345.870.
		whole := len(strconv.FormatFloat(math.Trunc(a), 'f', 0, 64))
		text := strconv.FormatFloat(f, 'f', max(2, 6-whole), 64)
		for strings.HasSuffix(text, "0") && len(text)-strings.IndexByte(text, '.') > 3 {
			text = text[:len(text)-1]
		}
		return text
	}
	text := strconv.FormatFloat(f, 'g', 6, 64)
	if strings.ContainsAny(text, "eE") {
		// A very small number, such as a crypto trade size, shows in plain decimals: 0.00000892.
		rounded, _ := strconv.ParseFloat(text, 64)
		text = strconv.FormatFloat(rounded, 'f', -1, 64)
	}
	return text
}

func width(s string) int { return utf8.RuneCountInString(s) }

func pad(s string, w int) string {
	if n := width(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// PrintRecord prints one record as `field  value` lines.
// A nested object spreads into dotted fields, and an empty field is left out.
// A field that holds a list of objects, such as a list of trades, prints after
// the other fields as its own table.
func PrintRecord(record *jsonx.Object) {
	flat := flattenRows([]*jsonx.Object{record})
	var keys, lists []string
	for _, k := range tableColumns(flat) {
		if objectList(flat[0].Value(k)) != nil {
			lists = append(lists, k)
		} else {
			keys = append(keys, k)
		}
	}
	w := 0
	for _, k := range keys {
		w = max(w, width(Sanitize(k)))
	}
	for _, k := range keys {
		fmt.Printf("%s  %s\n", Bold(pad(Sanitize(k), w)), Display(k, flat[0].Value(k)))
	}
	for _, k := range lists {
		fmt.Printf("\n%s\n", Bold(Sanitize(k)))
		PrintTable(objectList(flat[0].Value(k)), nil)
	}
}

// objectList returns v as objects when v is a list whose items are all objects, else nil.
func objectList(v any) []*jsonx.Object {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	objects := jsonx.Objects(list)
	if len(objects) != len(list) {
		return nil
	}
	return objects
}

// flattenRows returns rows with each nested object spread into dotted keys,
// e.g. {"details": {"strike_price": 550}} becomes {"details.strike_price": 550}.
// A list stays one value.
func flattenRows(rows []*jsonx.Object) []*jsonx.Object {
	out := make([]*jsonx.Object, len(rows))
	for i, r := range rows {
		flat := jsonx.NewObject()
		flattenInto(flat, "", r)
		out[i] = flat
	}
	return out
}

func flattenInto(flat *jsonx.Object, prefix string, obj *jsonx.Object) {
	for _, k := range obj.Keys() {
		v := obj.Value(k)
		if nested, ok := v.(*jsonx.Object); ok {
			flattenInto(flat, prefix+k+".", nested)
			continue
		}
		flat.Set(prefix+k, v)
	}
}

// idFields are the field names that say what a row is. A table shows them
// first: the first ticker field, then the others in this list.
var idFields = map[string]bool{"ticker": true, "T": true, "symbol": true, "name": true,
	"contract_type": true, "strike_price": true, "expiration_date": true}

// tickerFields are the fields that hold a ticker. Only the first one is an id column.
var tickerFields = map[string]bool{"ticker": true, "T": true, "symbol": true}

// tableColumns returns the columns of a table: the columns that have a value in
// some row, the id fields first, then the top-level fields, then the nested ones.
func tableColumns(rows []*jsonx.Object) []string {
	var ids, top, nested []string
	haveTicker := false
	for _, c := range Columns(rows) {
		if !hasValue(rows, c) {
			continue
		}
		leaf := c[strings.LastIndex(c, ".")+1:]
		isID := idFields[leaf] && !(tickerFields[leaf] && haveTicker)
		switch {
		case isID && tickerFields[leaf]:
			haveTicker = true
			ids = append([]string{c}, ids...) // the ticker leads the row
		case isID:
			ids = append(ids, c)
		case !strings.Contains(c, "."):
			top = append(top, c)
		default:
			nested = append(nested, c)
		}
	}
	return append(append(ids, top...), nested...)
}

// hasValue reports whether a row has a value in column col that is not null, "", [], or {}.
func hasValue(rows []*jsonx.Object, col string) bool {
	for _, r := range rows {
		switch v := r.Value(col).(type) {
		case nil:
		case string:
			if v != "" {
				return true
			}
		case []any:
			if len(v) > 0 {
				return true
			}
		case *jsonx.Object:
			if len(v.Keys()) > 0 {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// Columns returns the keys of rows in first-seen order.
func Columns(rows []*jsonx.Object) []string {
	var cols []string
	seen := map[string]bool{}
	for _, r := range rows {
		for _, k := range r.Keys() {
			if !seen[k] {
				seen[k] = true
				cols = append(cols, k)
			}
		}
	}
	return cols
}

// PrintTable prints rows as an aligned table. Without keep, it shows the first 8 columns.
func PrintTable(rows []*jsonx.Object, keep []string) {
	cols := keep
	if cols == nil {
		rows = flattenRows(rows)
		cols = tableColumns(rows)
		if len(cols) > maxTableColumns {
			Note("showing %d of %d columns; use --fields to choose", maxTableColumns, len(cols))
			cols = cols[:maxTableColumns]
		}
	}
	cells := make([][]string, len(rows))
	widths := make([]int, len(cols))
	headers := make([]string, len(cols))
	for i, c := range cols {
		headers[i] = Sanitize(c)
		if hasClockTime(rows, c) {
			headers[i] += " (UTC)"
		}
		widths[i] = width(headers[i])
	}
	for r, row := range rows {
		cells[r] = make([]string, len(cols))
		for i, c := range cols {
			cells[r][i] = clip(strings.TrimSuffix(Display(c, row.Value(c)), " UTC"), maxCellWidth) // the header names the zone
			widths[i] = max(widths[i], width(cells[r][i]))
		}
	}
	head, rule := make([]string, len(cols)), make([]string, len(cols))
	for i := range cols {
		head[i], rule[i] = pad(headers[i], widths[i]), strings.Repeat("-", widths[i])
	}
	fmt.Println(Bold(strings.Join(head, "  ")))
	fmt.Println(strings.Join(rule, "  "))
	for _, line := range cells {
		out := make([]string, len(line))
		for i, v := range line {
			out[i] = pad(v, widths[i])
		}
		fmt.Println(strings.Join(out, "  "))
	}
}

// hasClockTime reports whether a timestamp in column col of rows is not midnight, so it shows a clock time.
func hasClockTime(rows []*jsonx.Object, col string) bool {
	for _, r := range rows {
		if moment, ok := timeValue(col, r.Value(col)); ok && !isMidnight(moment) {
			return true
		}
	}
	return false
}

// ToCSV returns rows as CSV text. A nested value becomes a JSON string.
func ToCSV(rows []*jsonx.Object, keep []string) string {
	cols := keep
	if cols == nil {
		cols = Columns(rows)
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write(cols)
	for _, r := range rows {
		line := make([]string, len(cols))
		for i, c := range cols {
			line[i] = csvCell(r.Value(c))
		}
		_ = w.Write(line)
	}
	w.Flush()
	return buf.String()
}

// Emit prints a response in format: json, table, or csv.
func Emit(data any, format, fields, listKey string) {
	keep := ParseFields(fields)
	rows, single := RecordsOf(data, listKey)
	if keep != nil {
		projected := make([]any, len(rows))
		for i, r := range rows {
			projected[i] = Project(r, keep)
		}
		rows = projected
		path := RecordsPath(data, listKey)
		switch {
		case path != nil:
			if single {
				data = WithRecords(data.(*jsonx.Object), path, rows[0])
			} else {
				data = WithRecords(data.(*jsonx.Object), path, rows)
			}
		case isArray(data):
			data = rows
		default:
			data = rows[0]
		}
	}
	if (format == "table" || format == "csv") && len(rows) == 0 {
		fmt.Fprintln(os.Stderr, "no records")
		if format == "csv" && keep != nil {
			fmt.Print(ToCSV(nil, keep))
		}
		return
	}
	objects := jsonx.Objects(rows)
	if (format == "table" || format == "csv") && len(objects) != len(rows) {
		Dief(ExitError, "error: the response records are not objects, so they cannot print as %s. Use -o json.", format)
	}
	switch format {
	case "table":
		if single {
			PrintRecord(objects[0])
		} else {
			PrintTable(objects, keep)
		}
	case "csv":
		fmt.Print(ToCSV(objects, keep))
	default:
		fmt.Println(jsonx.MustMarshal(data, 2))
	}
}

func isArray(v any) bool {
	_, ok := v.([]any)
	return ok
}

// NDJSON prints one record per line as each page arrives, up to limit records (0: no limit).
// With firstPageWhole, the limit does not cut the first page: it limits extra pages only.
type NDJSON struct {
	Limit          int
	Keep           []string
	ListKey        string
	FirstPageWhole bool
	sent           int
	pages          int
}

// Page prints the records of one page. It returns false when the limit is reached.
func (n *NDJSON) Page(payload any) bool {
	records, _ := RecordsOf(payload, n.ListKey)
	if n.pages == 0 && n.FirstPageWhole && n.Limit > 0 {
		n.Limit = max(n.Limit, len(records))
	}
	n.pages++
	for _, rec := range records {
		if n.Limit > 0 && n.sent >= n.Limit {
			return false
		}
		if n.Keep != nil {
			rec = Project(rec, n.Keep)
		}
		fmt.Println(jsonx.MustMarshal(rec, 0))
		n.sent++
	}
	return n.Limit == 0 || n.sent < n.Limit
}
