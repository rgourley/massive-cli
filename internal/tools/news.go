package tools

import (
	"fmt"
	"html"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

const titleWidth = 100

// newsItem returns the fields of one article that the command shows.
func newsItem(article *jsonx.Object) *jsonx.Object {
	publisher, _ := article.Value("publisher").(*jsonx.Object)
	tickers := article.Value("tickers")
	if !jsonx.Truthy(tickers) {
		tickers = []any{}
	}
	return object(
		"published_utc", article.Value("published_utc"),
		"publisher", publisher.Value("name"),
		"title", html.UnescapeString(firstTruthy(article.Value("title"))),
		"tickers", tickers,
		"url", article.Value("article_url"),
	)
}

// newsWhen returns the local time of an ISO stamp: HH:MM today, else Mon DD HH:MM.
func newsWhen(stamp any, now time.Time) string {
	text, ok := stamp.(string)
	if !ok {
		return "\u2014"
	}
	moment, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return "\u2014"
	}
	moment = moment.In(now.Location())
	if moment.Format("2006-01-02") == now.Format("2006-01-02") {
		return moment.Format("15:04")
	}
	return moment.Format("Jan 02 15:04")
}

// clip returns text cut to width characters, with an ellipsis when it was cut.
func clip(text string, width int) string {
	runes := []rune(text)
	if len(runes) <= width {
		return text
	}
	return string(runes[:width-1]) + "…"
}

func printHeadlines(rows []*jsonx.Object) {
	if len(rows) == 0 {
		fmt.Fprintln(os.Stderr, "no headlines")
		return
	}
	now := time.Now()
	for _, r := range rows {
		fmt.Println(core.Dim(fmt.Sprintf("%12s", newsWhen(r.Value("published_utc"), now))) + "  " +
			core.Bold(clip(jsonx.String(r.Value("title")), titleWidth)))
		fmt.Println(strings.Repeat(" ", 14) +
			core.Dim(jsonx.String(r.Value("publisher"))+" · "+jsonx.String(r.Value("url"))))
	}
}

func newsCommand() *cobra.Command {
	var limit int
	var apiKey, baseURL string
	cmd := &cobra.Command{
		Use:   "news [TICKER]",
		Short: "Show recent headlines, newest first, for one ticker or for all.",
		Args:  cobra.MaximumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			if limit < 1 || limit > 100 {
				usageError(cmd, fmt.Sprintf("Invalid value for '--limit': %d is not in the range 1<=x<=100.", limit))
			}
			client := core.NewClient(core.RequireKey(core.ResolveKey(apiKey)), baseURL)
			params := url.Values{"limit": {strconv.Itoa(limit)}, "order": {"desc"}, "sort": {"published_utc"}}
			if len(args) == 1 && args[0] != "" {
				params.Set("ticker", strings.ToUpper(args[0]))
			}
			page, err := client.GetObject("/v2/reference/news", params)
			if err != nil {
				core.Fail(err)
			}
			var rows []*jsonx.Object
			for _, a := range jsonx.Objects(page.Value("results")) {
				rows = append(rows, newsItem(a))
			}
			if !core.StdoutIsTerminal() {
				out := make([]any, len(rows))
				for i, r := range rows {
					out[i] = r
				}
				fmt.Println(jsonx.MustMarshal(out, 2))
				return
			}
			printHeadlines(rows)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 10, "Number of headlines, 1 to 100.")
	cmd.Flags().StringVar(&apiKey, "api-key", "", "Override the API key.")
	cmd.Flags().StringVar(&baseURL, "base-url", core.DefaultBase, "Override the API base URL.")
	return cmd
}
