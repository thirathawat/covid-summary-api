package covid

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// net/url leaves RawQuery untouched. Validate RFC 3986 section 3.4 without
// re-encoding signed URLs or changing the order of repeated parameters.
var validQuery = regexp.MustCompile(`^([a-zA-Z0-9._~!$&'()*+,;=:@/?-]|%[0-9A-Fa-f]{2})*$`)

func validateSource(source string) error {
	u, err := url.Parse(source)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("COVID_URL must be an absolute HTTP or HTTPS URL")
	}
	if host := u.Hostname(); host == "" || strings.ContainsAny(host, "[]") {
		return errors.New("invalid COVID_URL host")
	}
	if u.User != nil || strings.Contains(source, "#") {
		return errors.New("COVID_URL must omit credentials and fragments")
	}
	if !validQuery.MatchString(u.RawQuery) {
		return errors.New("invalid COVID_URL query")
	}
	if u.Port() != "" || strings.HasSuffix(u.Host, ":") {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return errors.New("invalid COVID_URL port")
		}
	}
	return nil
}

func newFeedClient() *http.Client {
	return &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func fetchSummary(ctx context.Context, client *http.Client, source string) (summary, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return summary{}, errors.New("invalid feed request")
	}
	resp, err := client.Do(req)
	if err != nil {
		return summary{}, feedError(ctx, err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.WarnContext(ctx, "close feed response failed")
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return summary{}, fmt.Errorf("feed returned HTTP %d", resp.StatusCode)
	}

	// Read one extra byte to distinguish an exact fit from a truncated response.
	const maxFeedBytes = 4 << 20
	body := &io.LimitedReader{R: resp.Body, N: maxFeedBytes + 1}
	result, err := decodeSummary(body)
	if body.N == 0 {
		return summary{}, errors.New("feed too large")
	}
	if err != nil {
		return summary{}, feedError(ctx, err)
	}
	return result, nil
}

// feedError preserves actionable failure categories without copying user data.
func feedError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case ctx.Err() != nil:
		return ctx.Err()
	}

	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return context.DeadlineExceeded
	}
	var reqErr *url.Error
	if errors.As(err, &reqErr) {
		return errors.New("feed request failed")
	}
	var syntax *jsontext.SyntacticError
	var semantic *json.SemanticError
	if errors.As(err, &syntax) || errors.As(err, &semantic) || errors.Is(err, errMissingCases) {
		return errors.New("invalid feed data")
	}
	return errors.New("feed read failed")
}
