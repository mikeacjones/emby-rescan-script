package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRunRequestsGlobalScanForRadarrImport(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/Library/Refresh" {
			t.Errorf("path = %s, want /Library/Refresh", r.URL.Path)
		}
		if got := r.Header.Get("X-Emby-Token"); got != "secret" {
			t.Errorf("X-Emby-Token = %q, want secret", got)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "{}" {
			t.Errorf("body = %q, want {}", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	stdout, stderr := new(strings.Builder), new(strings.Builder)
	exitCode := run(context.Background(), nil, env(map[string]string{
		"EMBY_URL":         server.URL,
		"EMBY_API_KEY":     "secret",
		"radarr_eventtype": "Download",
	}), stdout, stderr)

	if exitCode != 0 {
		t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
	if !strings.Contains(stdout.String(), "scan requested") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestRunConnectionTestDoesNotStartScan(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/System/Info" {
			t.Errorf("request = %s %s, want GET /System/Info", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()

	stdout, stderr := new(strings.Builder), new(strings.Builder)
	exitCode := run(context.Background(), []string{"--check"}, env(map[string]string{
		"EMBY_URL":     server.URL,
		"EMBY_API_KEY": "secret",
	}), stdout, stderr)

	if exitCode != 0 {
		t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr)
	}
	if !strings.Contains(stdout.String(), "connection successful") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestRunIgnoresNonImportEvent(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()

	stdout, stderr := new(strings.Builder), new(strings.Builder)
	exitCode := run(context.Background(), nil, env(map[string]string{
		"EMBY_URL":         server.URL,
		"EMBY_API_KEY":     "secret",
		"radarr_eventtype": "Grab",
	}), stdout, stderr)

	if exitCode != 0 {
		t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr)
	}
	if requests.Load() != 0 {
		t.Fatalf("requests = %d, want 0", requests.Load())
	}
	if !strings.Contains(stdout.String(), "Ignoring Grab event") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestRunRequestsConfiguredLibraryScans(t *testing.T) {
	wantedQuery := url.Values{
		"Recursive":           {"true"},
		"MetadataRefreshMode": {"Default"},
		"ImageRefreshMode":    {"Default"},
		"ReplaceAllMetadata":  {"false"},
		"ReplaceAllImages":    {"false"},
	}.Encode()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		wantedPath := fmt.Sprintf("/emby/Items/%d/Refresh", n)
		if r.URL.Path != wantedPath {
			t.Errorf("path = %s, want %s", r.URL.Path, wantedPath)
		}
		if r.URL.Query().Encode() != wantedQuery {
			t.Errorf("query = %s, want %s", r.URL.Query().Encode(), wantedQuery)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	stdout, stderr := new(strings.Builder), new(strings.Builder)
	exitCode := run(context.Background(), []string{
		"--url", server.URL + "/emby/",
		"--api-key", "secret",
		"--library-ids", "1, 2,1",
	}, env(nil), stdout, stderr)

	if exitCode != 0 {
		t.Fatalf("exit code = %d, stderr = %s", exitCode, stderr)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}
}

func TestRunReportsHTTPFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid API key", http.StatusUnauthorized)
	}))
	defer server.Close()

	stdout, stderr := new(strings.Builder), new(strings.Builder)
	exitCode := run(context.Background(), nil, env(map[string]string{
		"EMBY_URL":     server.URL,
		"EMBY_API_KEY": "wrong",
	}), stdout, stderr)

	if exitCode != 1 {
		t.Fatalf("exit code = %d, want 1", exitCode)
	}
	if !strings.Contains(stderr.String(), "401 Unauthorized") || !strings.Contains(stderr.String(), "invalid API key") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func env(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}
