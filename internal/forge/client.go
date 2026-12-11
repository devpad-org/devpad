package forge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// requestTimeout bounds one call to a forge's API.
	requestTimeout = 15 * time.Second
	// maxResponseBytes bounds what devpad reads of one answer.
	maxResponseBytes = 2 << 20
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

// errNotFound is a forge's 404, which each call gives its own meaning.
var errNotFound = errors.New("not found")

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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.host.APIBase+path, nil)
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

	switch {
	case resp.StatusCode == http.StatusOK:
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
// "error_description" or "error".
func errorMessage(body []byte) string {
	var answer map[string]any
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	for _, field := range []string{"error_description", "message", "error"} {
		if s, ok := answer[field].(string); ok && s != "" {
			return cleanText(s, maxMessageRunes)
		}
	}
	return ""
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
