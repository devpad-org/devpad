package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// requestTimeout bounds one call to a forge's API.
	requestTimeout = 15 * time.Second
	// maxResponseBytes bounds what devpad reads of one answer, a page of
	// issues with long descriptions included.
	maxResponseBytes = 8 << 20
	// maxMessageRunes bounds a forge's error message as devpad repeats it.
	maxMessageRunes = 200
	// rateLimitFallback is how long devpad waits when a forge refuses for
	// its rate limit without saying until when.
	rateLimitFallback = time.Minute
	// maxRateLimitWait caps how long one answer can make devpad wait.
	maxRateLimitWait = time.Hour
	// maxTokenLength is longer than any forge token devpad knows of.
	maxTokenLength = 512
)

var (
	// errNotFound is a forge's 404, which each call gives its own meaning.
	errNotFound = errors.New("not found")
	// errNotModified is a forge's 304: what the caller kept is current.
	errNotModified = errors.New("not modified")
)

// apiClient makes calls to one forge host's API with a user's token.
type apiClient struct {
	host Host
	http *http.Client
	now  func() time.Time
}

func newAPIClient(h Host) *apiClient {
	return &apiClient{host: h, http: newHTTPClient(), now: time.Now}
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			// A forge redirects a renamed repository within its own API.
			// Anywhere else would be sent the token, so devpad doesn't go.
			if req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// get calls GET path on the API and decodes a 200's JSON body into out. It
// returns the answer's headers, ErrTokenRejected for a 401, errNotFound for
// a 404, a *RateLimitError when the forge refuses for its rate limit, and an
// *APIError for anything else.
func (c *apiClient) get(ctx context.Context, token, path string, out any) (http.Header, error) {
	return c.getIfChanged(ctx, token, path, "", out)
}

// getIfChanged is get asking only for an answer other than the one tagged
// etag, when etag isn't empty: it returns errNotModified, with the answer's
// headers, when the forge says that one is current.
func (c *apiClient) getIfChanged(ctx context.Context, token, path, etag string, out any) (http.Header, error) {
	return c.do(ctx, http.MethodGet, token, path, etag, nil, out)
}

// post calls POST path on the API with body as JSON, and decodes a 200,
// 201 or 202's JSON body into out. It fails as get does: an answer refusing
// what was asked, such as a 409 or 422, is an *APIError with the forge's
// message.
func (c *apiClient) post(ctx context.Context, token, path string, body, out any) (http.Header, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encoding request to %s: %w", c.host.Name, err)
	}
	return c.do(ctx, http.MethodPost, token, path, "", payload, out)
}

func (c *apiClient) do(ctx context.Context, method, token, path, etag string, payload []byte, out any) (http.Header, error) {
	var reqBody io.Reader
	if payload != nil {
		reqBody = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.host.APIBase+path, reqBody)
	if err != nil {
		return nil, fmt.Errorf("building request to %s: %w", c.host.Name, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "devpad")
	req.Header.Set("Authorization", "Bearer "+token)
	if c.host.Kind == KindGitHub {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("calling %s: %w", c.host.Name, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s's answer: %w", c.host.Name, err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("%s's answer is larger than devpad reads", c.host.Name)
	}

	ok := resp.StatusCode == http.StatusOK
	if method != http.MethodGet {
		// A forge answers a write with what it made (201), or what it has
		// begun making (202), as GitHub does a fork.
		ok = ok || resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusAccepted
	}
	switch {
	case resp.StatusCode == http.StatusNotModified && etag != "":
		return resp.Header, errNotModified
	case ok:
		if err := json.Unmarshal(body, out); err != nil {
			return nil, fmt.Errorf("reading %s's answer: %w", c.host.Name, err)
		}
		return resp.Header, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrTokenRejected
	case resp.StatusCode == http.StatusNotFound:
		return nil, errNotFound
	}
	message := errorMessage(body)
	if until, ok := c.rateLimitedUntil(resp, message); ok {
		return nil, &RateLimitError{Host: c.host.Name, Until: until}
	}
	return nil, &APIError{Host: c.host.Name, Status: resp.StatusCode, Message: message}
}

// rateLimitedUntil reads whether an answer refuses for the forge's rate
// limit and until when. GitHub says so with a 403 or 429 and either
// Retry-After or X-RateLimit-Remaining: 0 beside X-RateLimit-Reset; GitLab
// with a 429 and Retry-After or RateLimit-Reset.
func (c *apiClient) rateLimitedUntil(resp *http.Response, message string) (time.Time, bool) {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return time.Time{}, false
	}
	now := c.now()
	retryAfter, retryErr := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After")))
	reset, hasReset := resetHeader(resp.Header)
	var until time.Time
	switch {
	case retryErr == nil && retryAfter >= 0:
		until = now.Add(time.Duration(retryAfter) * time.Second)
	case hasReset && (remainingIsZero(resp.Header) || resp.StatusCode == http.StatusTooManyRequests):
		until = reset
	case resp.StatusCode == http.StatusTooManyRequests || strings.Contains(strings.ToLower(message), "rate limit"):
		until = now.Add(rateLimitFallback)
	default:
		// A 403 for anything else, such as a missing scope.
		return time.Time{}, false
	}
	if until.Before(now) {
		until = now
	}
	if limit := now.Add(maxRateLimitWait); until.After(limit) {
		until = limit
	}
	return until, true
}

// resetHeader reads when a rate limit resets, as Unix seconds.
func resetHeader(h http.Header) (time.Time, bool) {
	for _, name := range []string{"X-RateLimit-Reset", "RateLimit-Reset"} {
		if secs, err := strconv.ParseInt(strings.TrimSpace(h.Get(name)), 10, 64); err == nil && secs > 0 {
			return time.Unix(secs, 0), true
		}
	}
	return time.Time{}, false
}

func remainingIsZero(h http.Header) bool {
	for _, name := range []string{"X-RateLimit-Remaining", "RateLimit-Remaining"} {
		if strings.TrimSpace(h.Get(name)) == "0" {
			return true
		}
	}
	return false
}

// errorMessage reads a forge's error message from an answer's body: GitHub
// and GitLab put it in "message", GitLab's OAuth errors in
// "error_description" or "error". GitLab's "message" can be a list of
// sentences, or each field's list of them, and GitHub details a refused
// write in "errors", each with its own message or the field it refuses and
// why, which follow the first.
func errorMessage(body []byte) string {
	var answer map[string]any
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	var parts []string
	for _, field := range []string{"error_description", "message", "error"} {
		if parts = messageParts(answer[field], ""); len(parts) > 0 {
			break
		}
	}
	if details, ok := answer["errors"].([]any); ok {
		for _, d := range details {
			m, ok := d.(map[string]any)
			if !ok {
				continue
			}
			// An entry without a message names the field it refuses and
			// why, as {"field":"base","code":"invalid"} for a pull request
			// into a branch the repository doesn't have.
			if said := messageParts(m["message"], ""); len(said) > 0 {
				parts = append(parts, said...)
			} else if field, code := m["field"], m["code"]; field != nil && code != nil {
				parts = append(parts, messageParts(code, fmt.Sprint(field))...)
			}
		}
	}
	return cleanText(strings.Join(parts, ": "), maxMessageRunes)
}

// messageParts reads the sentences of one field of a forge's error: a
// string, a list of them, or, as GitLab says what is wrong with each field
// it was sent, an object of them, each led by its field's name.
func messageParts(v any, field string) []string {
	lead := ""
	if field != "" {
		lead = field + " "
	}
	switch v := v.(type) {
	case string:
		if v != "" {
			return []string{lead + v}
		}
	case []any:
		var parts []string
		for _, item := range v {
			parts = append(parts, messageParts(item, field)...)
		}
		return parts
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, messageParts(v[k], k)...)
		}
		return parts
	}
	return nil
}

// cleanText makes a forge's text safe to repeat as one line: control and
// format characters dropped, spaces collapsed and cut to max runes.
func cleanText(s string, max int) string {
	var b strings.Builder
	space := false
	n := 0
	for _, r := range s {
		if n >= max {
			b.WriteRune('…')
			break
		}
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if space {
			b.WriteByte(' ')
			n++
			space = false
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// validName reports whether s is a login or a segment of a repository path
// as GitHub and GitLab allow them: letters, digits, '.', '_' and '-'.
func validName(s string) bool {
	if s == "" || len(s) > 255 || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		if !(r < utf8.RuneSelf && (r == '.' || r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r))) {
			return false
		}
	}
	return true
}

// validPath reports whether every segment of a repository path is a valid
// name, and that it has at least two.
func validPath(path string) bool {
	segments := strings.Split(path, "/")
	if len(segments) < 2 {
		return false
	}
	for _, s := range segments {
		if !validName(s) {
			return false
		}
	}
	return true
}

// CheckToken refuses what can't be an API token: empty, too long, or with
// a character outside printable ASCII, which would also be refused as a
// header value.
func CheckToken(token string) (string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", ErrNoToken
	}
	if len(token) > maxTokenLength {
		return "", ErrInvalidToken
	}
	for i := 0; i < len(token); i++ {
		if token[i] <= ' ' || token[i] > '~' {
			return "", ErrInvalidToken
		}
	}
	return token, nil
}

// validLogin reports whether s is an account's login: a valid name, or, on
// GitHub, an app's bot account such as dependabot[bot].
func validLogin(s string) bool {
	return validName(strings.TrimSuffix(s, "[bot]"))
}

// cleanBody makes a forge's Markdown safe to keep and quote: line endings
// made \n, control and format characters other than \n and \t dropped, as
// they can hide text or reorder what's shown, and cut to max runes, at a
// space or line end near the limit where there's one. It reports whether it
// cut anything.
func cleanBody(s string, max int) (string, bool) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	n := 0
	cut := false
	for _, r := range s {
		if r == '\r' {
			r = '\n'
		}
		if r != '\n' && r != '\t' && (r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			continue
		}
		if n >= max {
			cut = true
			break
		}
		b.WriteRune(r)
		n++
	}
	out := b.String()
	if cut {
		// Back up to the last space or line end in the final stretch, so a
		// word isn't cut in two.
		if i := strings.LastIndexAny(out, " \n\t"); i > 0 && utf8.RuneCountInString(out[i:]) <= 200 {
			out = out[:i]
		}
		out = strings.TrimRight(out, " \n\t")
	}
	return out, cut
}

// hasNextPage reads from an answer's Link header whether another page
// follows, as GitHub and GitLab both say with rel="next".
func hasNextPage(h http.Header) bool {
	for _, link := range strings.Split(h.Get("Link"), ",") {
		_, params, ok := strings.Cut(link, ";")
		if !ok {
			continue
		}
		for _, p := range strings.Split(params, ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(k, "rel") && strings.Trim(v, `"`) == "next" {
				return true
			}
		}
	}
	return false
}

// cleanETag returns an answer's ETag where devpad can send it back as
// If-None-Match: printable ASCII and short; empty otherwise.
func cleanETag(etag string) string {
	etag = strings.TrimSpace(etag)
	if len(etag) == 0 || len(etag) > 256 {
		return ""
	}
	for i := 0; i < len(etag); i++ {
		if etag[i] < ' ' || etag[i] > '~' {
			return ""
		}
	}
	return etag
}
