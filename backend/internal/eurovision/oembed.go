package eurovision

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultOEmbedBaseURL is YouTube's public site; its oEmbed endpoint is
// {base}/oembed. Configurable so tests can point the client at a mock.
const DefaultOEmbedBaseURL = "https://www.youtube.com"

// DefaultOEmbedTimeout is the hard per-request timeout for oEmbed lookups.
const DefaultOEmbedTimeout = 3 * time.Second

// oembedUserAgent identifies the wizard's one-off organizer-time lookups.
const oembedUserAgent = "eurovision-easy-voting/1.0 (create wizard)"

// OEmbedClient fetches song metadata (channel name and video title) from
// YouTube's public oEmbed endpoint. It is used only by the creation
// wizard's preview step — never on the submit/vote paths.
type OEmbedClient struct {
	// BaseURL defaults to https://www.youtube.com.
	BaseURL string
	// Timeout is the per-request budget; 0 means DefaultOEmbedTimeout.
	Timeout time.Duration
	// HTTPClient performs the requests; nil uses http.DefaultClient
	// (per-request deadlines are enforced via the request context).
	HTTPClient *http.Client
}

// NewOEmbedClient returns a client pointed at baseURL (empty = YouTube).
func NewOEmbedClient(baseURL string) *OEmbedClient {
	if baseURL == "" {
		baseURL = DefaultOEmbedBaseURL
	}
	return &OEmbedClient{BaseURL: strings.TrimRight(baseURL, "/")}
}

// SongDetails returns the channel name (artist) and video title of a video
// as reported by YouTube's oEmbed endpoint. Both may be empty strings; an
// error means the lookup failed (offline, non-200, timeout, bad JSON).
func (c *OEmbedClient) SongDetails(ctx context.Context, videoID string) (artist, title string, err error) {
	// Hard per-request timeout, composed with any parent deadline (the
	// earlier one wins).
	if d := c.TimeoutOrDefault(); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}

	q := url.Values{}
	q.Set("url", "https://www.youtube.com/watch?v="+videoID)
	q.Set("format", "json")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/oembed?"+q.Encode(), nil)
	if err != nil {
		return "", "", fmt.Errorf("oembed request: %w", err)
	}
	req.Header.Set("User-Agent", oembedUserAgent)

	client := c.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("oembed fetch %s: %w", videoID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", "", fmt.Errorf("oembed %s: status %d", videoID, resp.StatusCode)
	}

	var data struct {
		AuthorName string `json:"author_name"`
		Title      string `json:"title"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data); err != nil {
		return "", "", fmt.Errorf("oembed %s: decode: %w", videoID, err)
	}
	return strings.TrimSpace(data.AuthorName), strings.TrimSpace(data.Title), nil
}

// TimeoutOrDefault returns the client's effective per-request timeout.
func (c *OEmbedClient) TimeoutOrDefault() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultOEmbedTimeout
}
