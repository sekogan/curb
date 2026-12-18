package tool

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

const (
	connectTimeout = 3 * time.Second
	totalTimeout   = 5 * time.Second
	maxBodySize    = 1 << 20
)

// FetchLatestVersion asks the vendor for the newest released version of the tool.
// It returns the result of ParseLatestVersion of the spec unchanged. It installs nothing.
// It returns an error when the request fails.
// The request has a 3 second connect timeout and a 5 second total timeout.
func (t Tool) FetchLatestVersion(ctx context.Context) (string, error) {
	client := newHTTPClient(connectTimeout, totalTimeout)
	defer client.CloseIdleConnections()
	body, err := fetch(ctx, client, t.spec.LatestVersionURL)
	if err != nil {
		return "", err
	}
	return t.spec.ParseLatestVersion(body)
}

func newHTTPClient(connect, total time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: connect}).DialContext
	return &http.Client{Transport: transport, Timeout: total}
}

func fetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	if len(body) > maxBodySize {
		return nil, fmt.Errorf("GET %s: response is too large", url)
	}
	return body, nil
}
