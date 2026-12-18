package tool

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fetchTool(t *testing.T, url string) Tool {
	t.Helper()
	r, err := NewRegistry(Spec{
		Name:             "one",
		LatestVersionURL: url,
		ParseLatestVersion: func(body []byte) (string, error) {
			s := strings.TrimSpace(string(body))
			if s == "bad" {
				return "", errors.New("bad body")
			}
			return s, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl, _ := r.Find("one")
	return tl
}

func TestFetchLatestVersion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		wantErr bool
	}{
		{name: "plain", status: http.StatusOK, body: "1.2.3\n", want: "1.2.3"},
		{name: "suffix", status: http.StatusOK, body: "1.2.3-beta.1+b2", want: "1.2.3-beta.1+b2"},
		{name: "not found", status: http.StatusNotFound, body: "1.2.3", wantErr: true},
		{name: "server error", status: http.StatusInternalServerError, body: "1.2.3", wantErr: true},
		{name: "parse error", status: http.StatusOK, body: "bad", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			got, err := fetchTool(t, srv.URL).FetchLatestVersion(context.Background())
			if tc.wantErr {
				if err == nil {
					t.Errorf("got %q, want an error", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestFetchLatestVersionCanceled(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fetchTool(t, srv.URL).FetchLatestVersion(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestFetchTotalTimeout(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	client := newHTTPClient(connectTimeout, 100*time.Millisecond)
	defer client.CloseIdleConnections()
	start := time.Now()
	if _, err := fetch(context.Background(), client, srv.URL); err == nil {
		t.Fatal("fetch did not time out")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("fetch took %v", elapsed)
	}
}

func TestFetchTooLarge(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("1", maxBodySize+1)))
	}))
	defer srv.Close()
	client := newHTTPClient(connectTimeout, totalTimeout)
	defer client.CloseIdleConnections()
	if _, err := fetch(context.Background(), client, srv.URL); err == nil {
		t.Error("fetch accepted a body over the limit")
	}
}

func TestTimeouts(t *testing.T) {
	t.Parallel()
	if connectTimeout != 3*time.Second || totalTimeout != 5*time.Second {
		t.Errorf("timeouts = %v, %v, want 3s, 5s", connectTimeout, totalTimeout)
	}
	if c := newHTTPClient(connectTimeout, totalTimeout); c.Timeout != totalTimeout {
		t.Errorf("client timeout = %v", c.Timeout)
	}
}
