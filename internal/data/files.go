package data

// `massive files`: S3 flat files.
//
// Flat files live in the `flatfiles` bucket at https://files.massive.com. They use
// S3 credentials (an access key ID and a secret access key), not the API key.
//
//	massive files download stocks trades --date 2025-11-05
//	massive files ls us_stocks_sip/trades_v1/2025/11/
//	massive files get us_stocks_sip/trades_v1/2025/11/2025-11-05.csv.gz
//
// Requests are signed with AWS Signature Version 4.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

const (
	defaultEndpoint = "https://files.massive.com"
	bucket          = "flatfiles"
	region          = "us-east-1"
	defaultListCap  = 1000 // the same safety cap as REST --all
	s3Timeout       = 30 * time.Second
)

// emptySHA256 is the SHA-256 of an empty body.
var emptySHA256 = hex.EncodeToString(sha256.New().Sum(nil))

// s3Client sends the S3 requests. It has no total timeout, so a large download
// can take its time. It does not ask for or decode a compressed response, so
// the downloaded bytes are the bytes in the bucket.
var s3Client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: s3Timeout}).DialContext,
	TLSHandshakeTimeout:   s3Timeout,
	ResponseHeaderTimeout: s3Timeout,
	DisableCompression:    true,
}}

func hmacSHA256(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// uriEncode percent-encodes each byte of s except the unreserved characters A-Z a-z 0-9 - _ . ~.
func uriEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// uriEncodePath is uriEncode that keeps each "/".
func uriEncodePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = uriEncode(part)
	}
	return strings.Join(parts, "/")
}

// canonicalQuery returns the query sorted by name, each name and value encoded.
func canonicalQuery(query map[string]string) string {
	names := make([]string, 0, len(query))
	for k := range query {
		names = append(names, k)
	}
	sort.Strings(names)
	pairs := make([]string, len(names))
	for i, k := range names {
		pairs[i] = uriEncode(k) + "=" + uriEncode(query[k])
	}
	return strings.Join(pairs, "&")
}

// sign returns the headers of a signed S3 request with an empty body.
//
// headers holds extra headers to sign, for example range. now is the time of
// the request. The result holds the signed headers except host, and Authorization.
func sign(method, host, p string, query, headers map[string]string, accessKey, secretKey, region string,
	now time.Time) map[string]string {
	now = now.UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	signed := map[string]string{}
	for k, v := range headers {
		signed[strings.ToLower(k)] = v
	}
	signed["host"] = host
	signed["x-amz-content-sha256"] = emptySHA256
	signed["x-amz-date"] = amzDate
	names := make([]string, 0, len(signed))
	for k := range signed {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, k := range names {
		canonicalHeaders.WriteString(k + ":" + strings.TrimSpace(signed[k]) + "\n")
	}
	signedNames := strings.Join(names, ";")
	canonical := strings.Join([]string{method, uriEncodePath(p), canonicalQuery(query),
		canonicalHeaders.String(), signedNames, emptySHA256}, "\n")
	scope := date + "/" + region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(sum[:])}, "\n")
	key := hmacSHA256(hmacSHA256(hmacSHA256(hmacSHA256([]byte("AWS4"+secretKey), date), region), "s3"), "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	out := map[string]string{}
	for k, v := range signed {
		if k != "host" {
			out[k] = v
		}
	}
	out["Authorization"] = fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, scope, signedNames, signature)
	return out
}

// storedCredentials returns the access key ID and the secret access key. A missing value is "".
func storedCredentials() (string, string) {
	access := os.Getenv("MASSIVE_S3_ACCESS_KEY_ID")
	if access == "" {
		access = core.GetSecret("s3_access_key_id")
	}
	secret := os.Getenv("MASSIVE_S3_SECRET_ACCESS_KEY")
	if secret == "" {
		secret = core.GetSecret("s3_secret_access_key")
	}
	return access, secret
}

// resolveCredentials returns the S3 credentials. It exits when a value is missing.
func resolveCredentials() (string, string) {
	access, secret := storedCredentials()
	if access == "" || secret == "" {
		core.Die("error: no S3 credentials. Flat files use an S3 access key and secret key from "+
			"https://massive.com/dashboard/keys. Set MASSIVE_S3_ACCESS_KEY_ID and "+
			"MASSIVE_S3_SECRET_ACCESS_KEY, or run `massive config set-s3`.", core.ExitAuth)
	}
	return access, secret
}

// s3Send sends a signed GET for key in the bucket and returns the response.
// extra holds extra headers to sign and send, for example range.
func s3Send(endpoint, key string, query, extra map[string]string, access, secret string) (*http.Response, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	p := "/" + bucket
	if key != "" {
		p += "/" + key
	}
	headers := sign("GET", u.Host, p, query, extra, access, secret, region, time.Now())
	target := strings.TrimRight(endpoint, "/") + uriEncodePath(p)
	if len(query) > 0 {
		target += "?" + canonicalQuery(query)
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", core.UserAgent())
	return s3Client.Do(req)
}

// s3Get sends a signed GET for key in the bucket. It exits on a network or HTTP error.
// The caller closes the body.
func s3Get(endpoint, key string, query, extra map[string]string) *http.Response {
	access, secret := resolveCredentials()
	resp, err := s3Send(endpoint, key, query, extra, access, secret)
	if err != nil {
		core.Dief(core.ExitNetwork, "error: request failed: %v", err)
	}
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		code := core.ExitError
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			code = core.ExitAuth
		}
		core.Die(fmt.Sprintf("error: HTTP %d for s3://%s/%s: %s", resp.StatusCode, bucket, key, s3Error(string(body))),
			code, core.Detail{Key: "status", Value: resp.StatusCode})
	}
	return resp
}

// s3Text sends a signed GET and returns the body text. It exits on an error.
func s3Text(endpoint, key string, query map[string]string) string {
	resp := s3Get(endpoint, key, query, nil)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		core.Dief(core.ExitNetwork, "error: request failed: %v", err)
	}
	return string(body)
}

// probeFiles lists the top of the bucket. It returns {"access", "message"} and never exits.
func probeFiles(endpoint string) *jsonx.Object {
	access, secret := storedCredentials()
	if access == "" || secret == "" {
		return object("access", "no_credentials", "message", "Run `massive config set-s3`.")
	}
	resp, err := s3Send(endpoint, "", map[string]string{"list-type": "2", "prefix": "", "delimiter": "/"}, nil,
		access, secret)
	if err != nil {
		return object("access", "error", "message", err.Error())
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return object("access", "error", "message", err.Error())
	}
	if resp.StatusCode >= 400 {
		return object("access", "refused", "message", fmt.Sprintf("HTTP %d: %s", resp.StatusCode, s3Error(string(body))))
	}
	page, err := parseListing(string(body))
	if err != nil {
		return object("access", "error", "message", err.Error())
	}
	return object("access", "ok", "message", fmt.Sprintf("%d top-level prefixes", len(page.prefixes)))
}

// s3Error returns a short error text for a failed S3 response body.
//
// The endpoint sends 403 for bad credentials (empty body), and for a file that
// is absent or outside the plan (JSON body).
func s3Error(body string) string {
	hint := "Check the S3 credentials, the key, and that the plan includes this file."
	if strings.TrimSpace(body) == "" {
		return "access denied. " + hint
	}
	if v, err := jsonx.DecodeBytes([]byte(body)); err == nil {
		if obj, ok := v.(*jsonx.Object); ok && obj.Has("message") {
			return pyStr(obj.Value("message")) + ". " + hint
		}
	}
	var doc struct {
		Code    *string `xml:"Code"`
		Message *string `xml:"Message"`
	}
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		return strings.TrimSpace(body)
	}
	text := func(s *string) string {
		if s == nil {
			return "None"
		}
		return *s
	}
	return text(doc.Code) + ": " + text(doc.Message)
}

// s3Object is one object of a bucket listing.
type s3Object struct {
	Key          string `xml:"Key"`
	Size         int64  `xml:"Size"`
	LastModified string `xml:"LastModified"`
}

func (o s3Object) json() *jsonx.Object {
	return object("key", o.Key, "size", o.Size, "last_modified", o.LastModified)
}

// listingPage is one page of a ListObjectsV2 response.
type listingPage struct {
	prefixes  []string
	objects   []s3Object
	nextToken string
}

// parseListing parses a ListObjectsV2 response into prefixes, objects, and the next token.
func parseListing(text string) (listingPage, error) {
	var doc struct {
		CommonPrefixes []struct {
			Prefix string `xml:"Prefix"`
		} `xml:"CommonPrefixes"`
		Contents              []s3Object `xml:"Contents"`
		NextContinuationToken string     `xml:"NextContinuationToken"`
	}
	if err := xml.Unmarshal([]byte(text), &doc); err != nil {
		return listingPage{}, fmt.Errorf("the bucket listing is not valid XML: %w", err)
	}
	page := listingPage{objects: doc.Contents, nextToken: doc.NextContinuationToken}
	for _, p := range doc.CommonPrefixes {
		page.prefixes = append(page.prefixes, p.Prefix)
	}
	return page, nil
}

// listing is the result of listObjects.
type listing struct {
	prefix    string
	prefixes  []string
	objects   []s3Object
	truncated bool
}

func (l listing) json() *jsonx.Object {
	objects := make([]any, len(l.objects))
	for i, o := range l.objects {
		objects[i] = o.json()
	}
	prefixes := l.prefixes
	if prefixes == nil {
		prefixes = []string{}
	}
	return object("prefix", l.prefix, "prefixes", prefixes, "objects", objects, "truncated", l.truncated)
}

// listObjects lists the bucket under prefix. It follows pagination until cap objects (0: no cap).
// recursive leaves out the "/" delimiter, so the listing holds each object under the prefix.
func listObjects(endpoint, prefix string, recursive bool, cap int) listing {
	var prefixes []string
	var objects []s3Object
	token := ""
	for {
		query := map[string]string{"list-type": "2", "prefix": prefix}
		if !recursive {
			query["delimiter"] = "/"
		}
		if token != "" {
			query["continuation-token"] = token
		}
		page, err := parseListing(s3Text(endpoint, "", query))
		if err != nil {
			core.Die("error: "+err.Error(), core.ExitError)
		}
		prefixes = append(prefixes, page.prefixes...)
		objects = append(objects, page.objects...)
		token = page.nextToken
		if token == "" || (cap > 0 && len(objects) >= cap) {
			break
		}
	}
	truncated := token != "" || (cap > 0 && len(objects) > cap)
	if cap > 0 && len(objects) > cap {
		objects = objects[:cap]
	}
	return listing{prefix: prefix, prefixes: prefixes, objects: objects, truncated: truncated}
}

// download streams key to dest and returns the file size.
//
// The data goes to a .part file, which is renamed when complete. When a .part
// file exists and is smaller than expected (the size in the bucket listing),
// the download continues from its end. download exits when the final size is
// not expected. An expected size below 0 means no size to check.
func download(endpoint, key, dest string, expected int64) int64 {
	abs, err := filepath.Abs(dest)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(abs), 0o755)
	}
	if err != nil {
		core.Dief(core.ExitError, "error: could not create the folder of %s: %v", dest, err)
	}
	part := dest + ".part"
	var have int64
	if info, err := os.Stat(part); err == nil {
		have = info.Size()
	}
	if expected < 0 || have >= expected { // no size to check against, or a stale .part
		have = 0
	}
	var extra map[string]string
	if have > 0 {
		extra = map[string]string{"range": fmt.Sprintf("bytes=%d-", have)}
	}
	resp := s3Get(endpoint, key, map[string]string{}, extra)
	defer resp.Body.Close()
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if have > 0 && resp.StatusCode == http.StatusPartialContent { // 200 means the server sent the whole file
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		core.Dief(core.ExitError, "error: could not write %s: %v", part, err)
	}
	_, err = io.Copy(f, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		core.Dief(core.ExitNetwork, "error: request failed: %v", err)
	}
	info, err := os.Stat(part)
	if err != nil {
		core.Dief(core.ExitError, "error: %v", err)
	}
	size := info.Size()
	if expected >= 0 && size != expected {
		os.Remove(part)
		core.Dief(core.ExitError, "error: s3://%s/%s downloaded as %d bytes, but the listing gives "+
			"%d. The partial file is deleted. Run the command again.", bucket, key, size, expected)
	}
	if err := os.Rename(part, dest); err != nil {
		core.Dief(core.ExitError, "error: %v", err)
	}
	return size
}

// realPath returns the absolute path of p with each symbolic link in its existing part resolved.
func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	rest := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, rest)
		}
		if filepath.Dir(dir) == dir {
			return abs
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// localPath returns the local path of key under directory. The path keeps the
// key's folders. It exits when the key gives a path outside directory.
func localPath(directory, key string) string {
	root := realPath(directory)
	dest := realPath(filepath.Join(root, key))
	rel, err := filepath.Rel(root, dest)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		core.Dief(core.ExitError, "error: the object key %s gives a path outside %s", pyRepr(key), root)
	}
	return dest
}

// parseDay returns the day of text: YYYY-MM-DD or a relative date. It exits with a usage error on other text.
func parseDay(text, option string) time.Time {
	resolved, err := core.ResolveDate(text, core.Today())
	if err == nil {
		if day, perr := time.Parse(time.DateOnly, resolved); perr == nil {
			return day
		}
	}
	core.Dief(core.ExitUsage, "error: %s must be YYYY-MM-DD, today, yesterday, or a form such as 5d. Got %s.",
		option, pyRepr(text))
	return time.Time{}
}

// objectsInRange returns the objects under prefix whose file date is in [start, end].
//
// Files sit at <prefix>YYYY/MM/YYYY-MM-DD.csv.gz. The function lists each
// month of the range, so a day with no file (a closed market) is left out.
func objectsInRange(endpoint, prefix string, start, end time.Time) []s3Object {
	var out []s3Object
	first, last := start.Format(time.DateOnly), end.Format(time.DateOnly)
	for month := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC); !month.After(end); month = month.AddDate(0, 1, 0) {
		for _, obj := range listObjects(endpoint, prefix+month.Format("2006/01")+"/", false, 0).objects {
			day := path.Base(obj.Key)
			if len(day) > 10 {
				day = day[:10]
			}
			if first <= day && day <= last {
				out = append(out, obj)
			}
		}
	}
	return out
}

// findDataset returns the dataset of market and name. It exits with a usage error when there is none.
func findDataset(market, name string) core.Dataset {
	for _, d := range loadCatalog().Datasets {
		if d.Market == market && d.Name == name {
			return d
		}
	}
	core.Dief(core.ExitUsage, "error: no dataset %s %s. Run `massive files datasets`.", market, name)
	return core.Dataset{}
}

// fileSize returns the size of the file at p and true. It returns false when there is no file.
func fileSize(p string) (int64, bool) {
	info, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	return info.Size(), true
}

// absPath returns the absolute path of p, like Python's os.path.abspath. A
// relative path is joined to the physical working directory, with its
// symbolic links resolved, as getcwd returns it.
func absPath(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return p
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	return filepath.Join(cwd, p)
}

func filesGroup() *cobra.Command {
	grp := core.Group("files", "Browse and download S3 flat files.")
	grp.AddCommand(filesDatasetsCommand(), filesDescribeCommand(), filesDownloadCommand(), filesLsCommand(),
		filesGetCommand(), queryCommand())
	return grp
}

func datasetMarkets() []string {
	var markets []string
	seen := map[string]bool{}
	for _, d := range loadCatalog().Datasets {
		if !seen[d.Market] {
			seen[d.Market] = true
			markets = append(markets, d.Market)
		}
	}
	sort.Strings(markets)
	return markets
}

func filesDatasetsCommand() *cobra.Command {
	var market string
	markets := datasetMarkets()
	cmd := &cobra.Command{
		Use:   "datasets",
		Short: "List the documented flat-file datasets.",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			if cmd.Flags().Changed("market") {
				checkChoice("--market", market, markets)
			}
			rows := []any{}
			for _, d := range loadCatalog().Datasets {
				if market == "" || d.Market == market {
					rows = append(rows, object("market", d.Market, "dataset", d.Name, "title", d.Title,
						"s3_prefix", d.S3Prefix))
				}
			}
			fmt.Println(dumps(rows, 2))
		},
	}
	cmd.Flags().StringVar(&market, "market", "", "One of: "+strings.Join(markets, ", ")+".")
	return cmd
}

func filesDescribeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "describe MARKET DATASET",
		Short: "Show a dataset's description and CSV columns.",
		Args:  cobra.ExactArgs(2),
		Run: func(cmd *cobra.Command, args []string) {
			for _, d := range catalogEntries("datasets") {
				if jsonx.String(d.Value("market")) == args[0] && jsonx.String(d.Value("name")) == args[1] {
					fmt.Println(dumps(d, 2))
					return
				}
			}
			core.Dief(core.ExitUsage, "error: no dataset %s %s. Run `massive files datasets`.", args[0], args[1])
		},
	}
}

func filesDownloadCommand() *cobra.Command {
	var start, end, directory, endpoint string
	var force bool
	cmd := &cobra.Command{
		Use:   "download MARKET DATASET",
		Short: "Download the files of a dataset for a day or a date range.",
		Long: "Download the files of a dataset for a day or a date range.\n\n" +
			"Example: `massive files download stocks day-aggregates --date 2025-11-05`.\n" +
			"Each file goes to DIR/<S3 key>, for example\n" +
			"data/us_stocks_sip/day_aggs_v1/2025/11/2025-11-05.csv.gz, so datasets\n" +
			"do not collide. A file that exists with the listed size is skipped. An\n" +
			"interrupted download continues.",
		Args: cobra.ExactArgs(2),
		Run: func(cmd *cobra.Command, args []string) {
			market, name := args[0], args[1]
			dataset := findDataset(market, name)
			first := parseDay(start, "--date")
			last := first
			if end != "" {
				last = parseDay(end, "--to")
			}
			if last.Before(first) {
				core.Die("error: --to is before --date.", core.ExitUsage)
			}
			objects := objectsInRange(endpoint, dataset.S3Prefix, first, last)
			if len(objects) == 0 {
				core.Dief(core.ExitError, "error: no %s %s file from %s to %s. The market was "+
					"closed, or the file is not published yet.", market, name,
					first.Format(time.DateOnly), last.Format(time.DateOnly))
			}
			results := []any{}
			for _, obj := range objects {
				dest := localPath(directory, obj.Key)
				if size, ok := fileSize(dest); ok && size == obj.Size && !force {
					results = append(results, object("key", obj.Key, "path", absPath(dest), "bytes", obj.Size,
						"status", "skipped"))
					continue
				}
				size := download(endpoint, obj.Key, dest, obj.Size)
				results = append(results, object("key", obj.Key, "path", absPath(dest), "bytes", size,
					"status", "downloaded"))
			}
			fmt.Println(dumps(object("files", results), 2))
		},
	}
	f := cmd.Flags()
	f.StringVar(&start, "date", "", "Day to download: YYYY-MM-DD, today, yesterday, or a form such as 5d. (required)")
	f.StringVar(&end, "to", "", "Last day of a range that starts at --date.")
	f.StringVarP(&directory, "dir", "d", ".", "Directory for the files.")
	f.BoolVar(&force, "force", false, "Download a file again when it exists.")
	f.StringVar(&endpoint, "endpoint", defaultEndpoint, "S3 endpoint URL.")
	cmd.MarkFlagRequired("date")
	return cmd
}

// marketFolder returns the bucket folder of a market name such as stocks, or
// prefix unchanged when it is not a market name. A market with more than one
// folder exits with a usage error that names the folders.
func marketFolder(prefix string) string {
	name := strings.ToLower(strings.TrimSuffix(prefix, "/"))
	if name == "fx" {
		name = "forex"
	}
	var folders []string
	for _, d := range loadCatalog().Datasets {
		top := strings.SplitN(d.S3Prefix, "/", 2)[0] + "/"
		if d.Market == name && !slices.Contains(folders, top) {
			folders = append(folders, top)
		}
	}
	switch len(folders) {
	case 0:
		return prefix
	case 1:
		return folders[0]
	}
	slices.Sort(folders)
	core.Dief(core.ExitUsage, "error: %s has %d folders: %s. Run `massive files ls %s`, for example.",
		name, len(folders), strings.Join(folders, ", "), folders[0])
	return ""
}

func filesLsCommand() *cobra.Command {
	var recursive bool
	var cap int
	var endpoint string
	cmd := &cobra.Command{
		Use:   "ls [PREFIX]",
		Short: "List the bucket under PREFIX. Without PREFIX, list the top-level prefixes.",
		Args:  cobra.MaximumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			prefix := ""
			if len(args) == 1 {
				prefix = args[0]
			}
			if cap < 0 {
				core.Die("error: --max must be 0 or more.", core.ExitUsage)
			}
			prefix = marketFolder(prefix)
			l := listObjects(endpoint, prefix, recursive, cap)
			// A folder name without its slash lists only the folder. List its contents.
			if !strings.HasSuffix(prefix, "/") && len(l.objects) == 0 && len(l.prefixes) == 1 && l.prefixes[0] == prefix+"/" {
				l = listObjects(endpoint, prefix+"/", recursive, cap)
			}
			if len(l.objects) == 0 && len(l.prefixes) == 0 {
				core.Note("nothing under %q. Run `massive files ls` for the top-level folders.", prefix)
			}
			fmt.Println(dumps(l.json(), 2))
		},
	}
	f := cmd.Flags()
	f.BoolVar(&recursive, "recursive", false, "List every object under the prefix.")
	f.IntVar(&cap, "max", defaultListCap, "Cap the number of objects (0 = unbounded).")
	f.StringVar(&endpoint, "endpoint", defaultEndpoint, "S3 endpoint URL.")
	return cmd
}

func filesGetCommand() *cobra.Command {
	var output, endpoint string
	var force bool
	cmd := &cobra.Command{
		Use:   "get KEY",
		Short: "Download one file by its S3 key.",
		Long: "Download one file by its S3 key.\n\n" +
			"Example: `massive files get us_stocks_sip/day_aggs_v1/2025/11/2025-11-05.csv.gz`.",
		Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			key := args[0]
			dest := output
			if dest == "" {
				dest = pyBasename(key)
			}
			if dest == "" {
				core.Die("error: KEY must name a file, not a prefix.", core.ExitUsage)
			}
			if _, err := os.Stat(dest); err == nil && !force {
				core.Dief(core.ExitUsage, "error: %s exists. Pass --force to replace it.", dest)
			} else if err != nil && !errors.Is(err, os.ErrNotExist) {
				core.Dief(core.ExitError, "error: %v", err)
			}
			size := download(endpoint, key, dest, -1)
			fmt.Println(dumps(object("key", key, "path", absPath(dest), "bytes", size), 0))
		},
	}
	f := cmd.Flags()
	f.StringVarP(&output, "output", "o", "", "Destination path. Default: the file name in the current directory.")
	f.BoolVar(&force, "force", false, "Replace the destination file when it exists.")
	f.StringVar(&endpoint, "endpoint", defaultEndpoint, "S3 endpoint URL.")
	return cmd
}

// pyBasename returns the part of p after the last "/", like Python's os.path.basename.
func pyBasename(p string) string {
	return p[strings.LastIndex(p, "/")+1:]
}
