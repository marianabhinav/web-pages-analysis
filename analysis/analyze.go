package analysis

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/net/html"
)

// Resolver provides DNS resolution; production code uses DefaultResolver which calls net.LookupIP.
type Resolver interface {
	LookupIP(host string) ([]net.IP, error)
}

// DefaultResolver is the production resolver.
type DefaultResolver struct{}

func (d *DefaultResolver) LookupIP(host string) ([]net.IP, error) { return net.LookupIP(host) }

// Analyzer is the interface used by handlers/services to perform page analysis.
type Analyzer interface {
	Analyze(ctx context.Context, rawurl string) (*Result, error)
}

// DefaultAnalyzer is the production implementation that performs network calls and validation.
type DefaultAnalyzer struct {
	Resolver Resolver
	Logger   logrus.FieldLogger
}

// NewDefaultAnalyzer creates a DefaultAnalyzer with the given resolver and logger.
// If resolver is nil, uses DefaultResolver. If logger is nil, uses logrus.New() with level Panic (no-op).
func NewDefaultAnalyzer(resolver Resolver, logger logrus.FieldLogger) *DefaultAnalyzer {
	if resolver == nil {
		resolver = &DefaultResolver{}
	}
	if logger == nil {
		l := logrus.New()
		l.SetLevel(logrus.PanicLevel)
		logger = l
	}
	return &DefaultAnalyzer{Resolver: resolver, Logger: logger}
}

func (d *DefaultAnalyzer) Analyze(ctx context.Context, rawurl string) (*Result, error) {
	logger := d.Logger.WithField("url", rawurl)
	logger.Info("starting analysis")
	// validate URL using resolver
	parsedStr, err := ValidateAndPrepareURLWithResolver(ctx, rawurl, d.Resolver)
	if err != nil {
		logger.WithError(err).Warn("validation failed")
		return nil, err
	}
	res, err := analyzeImplWithLogger(ctx, parsedStr, logger)
	if err != nil {
		logger.WithError(err).Warn("analysis failed")
	} else {
		logger.WithFields(logrus.Fields{
			"status": res.StatusCode,
			"title":  res.Title,
		}).Info("analysis succeeded")
	}
	return res, err
}

// Result is the summary of analysis for a page
type Result struct {
	URL               string
	StatusCode        int
	HTMLVersion       string
	Title             string
	HeadingsByLevel   map[string]int
	InternalLinks     int
	ExternalLinks     int
	InaccessibleLinks int
	HasLoginForm      bool
}

var (
	// ErrInvalidRequest indicates the input was invalid (bad URL, disallowed host, etc.)
	ErrInvalidRequest = errors.New("invalid request")
	// ErrUpstream indicates an upstream/network error occurred during analysis.
	ErrUpstream = errors.New("upstream error")
)

// MaxBodySizeBytes is the maximum number of bytes the analyzer will read from
// a response body. It defaults to 2 MiB but can be adjusted for tests or
// production via SetMaxBodySizeBytes.
var MaxBodySizeBytes int64 = 2 * 1024 * 1024

// SetMaxBodySizeBytes sets the maximum response body size the analyzer will read.
func SetMaxBodySizeBytes(n int64) {
	if n > 0 {
		MaxBodySizeBytes = n
	}
}

// canonicalizeURL returns a normalized URL string suitable for cache keys.
func canonicalizeURL(rawurl string) (string, error) {
	if !strings.HasPrefix(rawurl, "http://") && !strings.HasPrefix(rawurl, "https://") {
		rawurl = "http://" + rawurl
	}
	parsed, err := url.Parse(rawurl)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	// normalize scheme and hostname
	if parsed.Scheme == "" {
		parsed.Scheme = "http"
	}
	parsed.Host = strings.ToLower(parsed.Host)
	// remove default ports (http:80, https:443)
	host := parsed.Hostname()
	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		parsed.Host = host
	}
	return parsed.String(), nil
}

// fetchResponse performs the HTTP GET for the provided URL and returns the response.
// Caller must close resp.Body. Errors are wrapped with ErrUpstream.
func fetchResponse(ctx context.Context, parsed *url.URL) (*http.Response, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "GET", parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	return resp, nil
}

// analyzeFromReader parses HTML from the given reader and builds a Result.
// parsed is the URL of the page (used for host comparisons); status is HTTP status.
func analyzeFromReader(rdr io.Reader, parsed *url.URL, status int) (*Result, error) {
	r := &Result{
		URL:             parsed.String(),
		StatusCode:      status,
		HeadingsByLevel: map[string]int{},
	}

	z := html.NewTokenizer(rdr)
	for {
		t := z.Next()
		switch t {
		case html.ErrorToken:
			if z.Err() != nil {
				if errors.Is(z.Err(), context.Canceled) || errors.Is(z.Err(), context.DeadlineExceeded) {
					return nil, z.Err()
				}
				if z.Err() == io.EOF {
					return r, nil
				}
			}
			return r, nil
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			switch strings.ToLower(tok.Data) {
			case "!doctype":
				// tokenizer doesn't return doctype as data; ignore
			case "html":
				if r.HTMLVersion == "" {
					r.HTMLVersion = "HTML5"
				}
			case "title":
				if r.Title == "" {
					r.Title = extractText(z)
				}
			case "h1", "h2", "h3", "h4", "h5", "h6":
				r.HeadingsByLevel[strings.ToLower(tok.Data)]++
			case "a":
				for _, a := range tok.Attr {
					if strings.ToLower(a.Key) == "href" {
						href := strings.TrimSpace(a.Val)
						if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "javascript:") {
							continue
						}
						u, err := url.Parse(href)
						if err != nil {
							r.InaccessibleLinks++
							continue
						}
						if u.IsAbs() {
							if sameHost(u, parsed) {
								r.InternalLinks++
							} else {
								r.ExternalLinks++
							}
						} else {
							r.InternalLinks++
						}
					}
				}
			case "form":
				for _, a := range tok.Attr {
					if strings.ToLower(a.Key) == "action" {
						if formHasPassword(z) {
							r.HasLoginForm = true
						}
					}
				}
			}
		}
	}
}

// analyzeImplWithLogger is the actual implementation for Analyze; logs key events.
func analyzeImplWithLogger(ctx context.Context, rawurl string, logger logrus.FieldLogger) (*Result, error) {
	// canonicalize URL
	canonical, err := canonicalizeURL(rawurl)
	if err != nil {
		logger.WithError(err).Warn("canonicalization failed")
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	parsed, err := url.Parse(canonical)
	if err != nil {
		logger.WithError(err).Warn("url parse failed")
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}

	resp, err := fetchResponse(ctx, parsed)
	if err != nil {
		logger.WithError(err).Warn("fetch failed")
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		logger.WithField("status", resp.StatusCode).Warn("upstream http error")
		return &Result{URL: parsed.String(), StatusCode: resp.StatusCode}, fmt.Errorf("%w: http error %d: %s", ErrUpstream, resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	// limit response size to avoid OOM (configurable)
	limited := io.LimitReader(resp.Body, MaxBodySizeBytes)

	res, err := analyzeFromReader(limited, parsed, resp.StatusCode)
	if err != nil {
		logger.WithError(err).Warn("html parse failed")
	}
	return res, err
}

func extractText(z *html.Tokenizer) string {
	var sb strings.Builder
	depth := 0
	for {
		t := z.Next()
		switch t {
		case html.TextToken:
			sb.WriteString(strings.TrimSpace(string(z.Text())))
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			if t == html.StartTagToken {
				depth++
			} else if t == html.EndTagToken {
				depth--
				if depth < 0 {
					return sb.String()
				}
			}
		case html.ErrorToken:
			return sb.String()
		}
	}
}

func sameHost(a, b *url.URL) bool {
	return a.Hostname() == b.Hostname()
}

func formHasPassword(z *html.Tokenizer) bool {
	// scan tokens until matching </form> or limit
	limit := 10000
	count := 0
	for {
		if count++; count > limit {
			return false
		}
		t := z.Next()
		switch t {
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			if strings.ToLower(tok.Data) == "input" {
				for _, a := range tok.Attr {
					if strings.ToLower(a.Key) == "type" && strings.ToLower(a.Val) == "password" {
						return true
					}
				}
			}
		case html.EndTagToken:
			tok := z.Token()
			if strings.ToLower(tok.Data) == "form" {
				return false
			}
		case html.ErrorToken:
			return false
		}
	}
}

// ValidateAndPrepareURLWithResolver ensures the URL has a scheme and is not a private IP or loopback using the provided resolver.
func ValidateAndPrepareURLWithResolver(ctx context.Context, rawurl string, resolver Resolver) (string, error) {
	if !strings.HasPrefix(rawurl, "http://") && !strings.HasPrefix(rawurl, "https://") {
		rawurl = "http://" + rawurl
	}
	parsed, err := url.Parse(rawurl)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	// ensure hostname present
	host := parsed.Hostname()
	if host == "" {
		return "", fmt.Errorf("invalid url: missing host")
	}
	// Use resolver for DNS resolution (tests may override).
	ips, err := resolver.LookupIP(host)
	if err == nil {
		for _, ip := range ips {
			if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() {
				return "", fmt.Errorf("refusing to analyze private or local address: %s", ip.String())
			}
		}
	}
	return parsed.String(), nil
}
