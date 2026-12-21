package data

// `massive files query`: SQL over flat files with the duckdb command.
//
//	massive files query "select ticker, volume from stocks_day_aggregates
//	                     order by volume desc limit 5" --date 2026-11-02
//
// Each flat-file dataset is a table named <market>_<dataset>, for example
// stocks_day_aggregates. The command downloads the files of the date range to
// a cache directory, then runs the SQL with the duckdb command on PATH. Each
// table has a file_date column.
//
// SQL that names no dataset table runs as is, so DuckDB can read local files:
//
//	massive files query "select count(*) from read_json('trades.ndjson')"

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// duckdbHint tells how to install the duckdb command.
const duckdbHint = "Install the duckdb command and put it on PATH: " +
	"https://duckdb.org/docs/installation (for example `brew install duckdb`)."

// findDuckDB returns the path of the duckdb command, or "" when it is not on PATH.
func findDuckDB() string {
	p, err := exec.LookPath("duckdb")
	if err != nil {
		return ""
	}
	return p
}

// runDuckDB runs sql in an in-memory database and returns the JSON output of the duckdb command.
func runDuckDB(bin, sql string) ([]byte, error) {
	cmd := exec.Command(bin, "-json", "-c", sql)
	// duckdb 2.0 changes its output format when AI_AGENT is set. The CLI reads
	// the plain -json output, so the child process does not get AI_AGENT.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "AI_AGENT=") })
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(stderr.String())
		if text == "" {
			text = strings.TrimSpace(stdout.String())
		}
		if text == "" {
			text = err.Error()
		}
		return nil, errors.New(strings.TrimPrefix(text, "Error: "))
	}
	return stdout.Bytes(), nil
}

// lastResult returns the rows of the last JSON array in the output of the
// duckdb command. A statement with no rows can print nothing, so empty output
// gives no rows.
func lastResult(output []byte) ([]any, error) {
	dec := json.NewDecoder(bytes.NewReader(output))
	var last json.RawMessage
	for {
		var raw json.RawMessage
		err := dec.Decode(&raw)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the duckdb output is not JSON: %w", err)
		}
		last = raw
	}
	if last == nil {
		return []any{}, nil
	}
	v, err := jsonx.DecodeBytes(last)
	if err != nil {
		return nil, fmt.Errorf("the duckdb output is not JSON: %w", err)
	}
	rows, ok := v.([]any)
	if !ok {
		return nil, errors.New("the duckdb output is not a JSON array")
	}
	return rows, nil
}

// sqlString returns s as a SQL string literal.
func sqlString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// sqlList returns the paths as a comma-separated list of SQL string literals.
func sqlList(paths []string) string {
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = sqlString(p)
	}
	return strings.Join(quoted, ", ")
}

// tableName returns the SQL table name of a dataset.
func tableName(d core.Dataset) string {
	return d.Market + "_" + strings.ReplaceAll(d.Name, "-", "_")
}

// identifiers returns the lowercase names that sql uses. String literals and
// comments are left out, and so is a name after AS (an alias).
func identifiers(sql string) map[string]bool {
	names := map[string]bool{}
	previous := ""
	add := func(name string) {
		if strings.ToLower(previous) != "as" {
			names[strings.ToLower(name)] = true
		}
		previous = name
	}
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '\'':
			i = skipQuoted(sql, i, '\'')
			previous = ""
		case c == '"':
			end := skipQuoted(sql, i, '"')
			add(strings.ReplaceAll(sql[i+1:max(end-1, i+1)], `""`, `"`))
			i = end
		case c == '-' && strings.HasPrefix(sql[i:], "--"):
			if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
				i += j + 1
			} else {
				i = len(sql)
			}
		case c == '/' && strings.HasPrefix(sql[i:], "/*"):
			if j := strings.Index(sql[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(sql)
			}
		case isWordStart(c):
			j := i
			for j < len(sql) && isWordByte(sql[j]) {
				j++
			}
			add(sql[i:j])
			i = j
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		default:
			if c != '.' {
				previous = string(c)
			}
			i++
		}
	}
	return names
}

// skipQuoted returns the index after the quoted text that starts at sql[start].
// A doubled quote character is part of the text.
func skipQuoted(sql string, start int, quote byte) int {
	for i := start + 1; i < len(sql); i++ {
		if sql[i] != quote {
			continue
		}
		if i+1 < len(sql) && sql[i+1] == quote {
			i++
			continue
		}
		return i + 1
	}
	return len(sql)
}

func isWordStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isWordByte(c byte) bool {
	return isWordStart(c) || (c >= '0' && c <= '9') || c == '$'
}

// referenced returns the datasets whose table name sql uses.
func referenced(sql string) []core.Dataset {
	used := identifiers(sql)
	var out []core.Dataset
	for _, d := range loadCatalog().Datasets {
		if used[tableName(d)] {
			out = append(out, d)
		}
	}
	return out
}

// cached returns the local path of obj. It downloads the file when the cache does not hold it.
func cached(endpoint string, obj s3Object, cacheDir string) string {
	dest := localPath(cacheDir, obj.Key)
	if size, ok := fileSize(dest); ok && size == obj.Size {
		return dest
	}
	fmt.Fprintf(os.Stderr, "downloading %s\n", obj.Key)
	download(endpoint, obj.Key, dest, obj.Size)
	return dest
}

// viewSQL returns the SQL that defines table name over the CSV files in paths.
func viewSQL(name string, paths []string) string {
	return "create view " + name + " as select *, " +
		`cast(regexp_extract(filename, '(\d{4}-\d{2}-\d{2})\.csv', 1) as date) as file_date ` +
		"from read_csv([" + sqlList(paths) + "], filename = true)"
}

// defaultCacheDir returns MASSIVE_CACHE_DIR, else ~/.cache/massive/flatfiles.
func defaultCacheDir() string {
	dir := os.Getenv("MASSIVE_CACHE_DIR")
	if dir == "" {
		dir = "~/.cache/massive/flatfiles"
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			dir = home + dir[1:]
		}
	}
	return dir
}

func queryCommand() *cobra.Command {
	var start, end, fields, cacheDir, endpoint, output string
	cmd := &cobra.Command{
		Use:   "query SQL",
		Short: "Run SQL over flat files, e.g. `select * from stocks_day_aggregates limit 5`.",
		Long: "Run SQL over flat files, e.g. `select * from stocks_day_aggregates limit 5`.\n\n" +
			"A table is `<market>_<dataset>` with `-` as `_`. `massive files datasets`\n" +
			"lists the datasets. The files stay in the cache directory. The command\n" +
			"runs the SQL with the duckdb command, which must be on PATH.",
		Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			sql := args[0]
			format := core.CheckOutput(output)
			bin := findDuckDB()
			if bin == "" {
				core.Die("error: `files query` needs the duckdb command. "+duckdbHint, core.ExitError)
			}
			datasets := referenced(sql)
			if len(datasets) > 0 && start == "" {
				core.Die("error: --date is required when the SQL names a dataset table.", core.ExitUsage)
			}
			var first, last time.Time
			if len(datasets) > 0 {
				first = parseDay(start, "--date")
				last = first
				if end != "" {
					last = parseDay(end, "--to")
				}
				if last.Before(first) {
					core.Die("error: --to is before --date.", core.ExitUsage)
				}
			}
			var script []string
			for _, d := range datasets {
				objects := objectsInRange(endpoint, d.S3Prefix, first, last)
				if len(objects) == 0 {
					core.Dief(core.ExitError, "error: no %s %s file from %s to %s. "+
						"The market was closed, or the file is not published yet.", d.Market, d.Name,
						first.Format(time.DateOnly), last.Format(time.DateOnly))
				}
				paths := make([]string, len(objects))
				for i, o := range objects {
					paths[i] = cached(endpoint, o, cacheDir)
				}
				script = append(script, viewSQL(tableName(d), paths)+";")
			}
			out, err := runDuckDB(bin, strings.Join(append(script, sql), "\n"))
			if err != nil {
				core.Die("error: "+err.Error(), core.ExitError)
			}
			rows, err := lastResult(out)
			if err != nil {
				core.Die("error: "+err.Error(), core.ExitError)
			}
			core.Emit(rows, format, fields, "")
		},
	}
	f := cmd.Flags()
	f.StringVar(&start, "date", "", "Day to load: YYYY-MM-DD, today, yesterday, or a form such as 5d.")
	f.StringVar(&end, "to", "", "Last day of a range that starts at --date.")
	f.StringVar(&fields, "fields", "", "Comma-separated columns to keep.")
	f.StringVar(&cacheDir, "cache-dir", defaultCacheDir(), "Directory for the downloaded files.")
	f.StringVar(&endpoint, "endpoint", defaultEndpoint, "S3 endpoint URL.")
	f.StringVarP(&output, "output", "o", core.DefaultOutput(),
		"Output format: json, table, ndjson, or csv. ndjson prints one record per line.")
	return cmd
}
