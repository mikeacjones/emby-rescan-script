package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const defaultTimeout = 15 * time.Second

type fileConfig struct {
	URL        string   `json:"url"`
	APIKey     string   `json:"api_key"`
	LibraryIDs []string `json:"library_ids"`
	Timeout    string   `json:"timeout"`
}

type config struct {
	URL        string
	APIKey     string
	LibraryIDs []string
	Timeout    time.Duration
}

type cliOptions struct {
	configPath string
	url        string
	apiKey     string
	libraryIDs string
	timeout    string
	check      bool
}

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	opts, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	cfg, err := loadConfig(opts, getenv)
	if err != nil {
		fmt.Fprintf(stderr, "emby-rescan: %v\n", err)
		return 2
	}

	client := &http.Client{Timeout: cfg.Timeout}
	eventType := arrEventType(getenv)

	if opts.check || strings.EqualFold(eventType, "test") {
		if err := checkConnection(ctx, client, cfg); err != nil {
			fmt.Fprintf(stderr, "emby-rescan: connection test failed: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "Emby API connection successful")
		return 0
	}

	switch strings.ToLower(eventType) {
	case "", "download":
		// An empty event type allows intentional command-line use.
	default:
		fmt.Fprintf(stdout, "Ignoring %s event; no Emby scan requested\n", eventType)
		return 0
	}

	if err := refreshLibraries(ctx, client, cfg); err != nil {
		fmt.Fprintf(stderr, "emby-rescan: library scan request failed: %v\n", err)
		return 1
	}

	if len(cfg.LibraryIDs) == 0 {
		fmt.Fprintln(stdout, "Emby library scan requested")
	} else {
		fmt.Fprintf(stdout, "Emby scan requested for %d configured library item(s)\n", len(cfg.LibraryIDs))
	}

	return 0
}

func parseFlags(args []string, output io.Writer) (cliOptions, error) {
	var opts cliOptions
	fs := flag.NewFlagSet("emby-rescan", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&opts.configPath, "config", "", "path to a JSON configuration file")
	fs.StringVar(&opts.url, "url", "", "Emby server URL")
	fs.StringVar(&opts.apiKey, "api-key", "", "Emby API key (prefer a config file or environment variable)")
	fs.StringVar(&opts.libraryIDs, "library-ids", "", "comma-separated Emby library item IDs")
	fs.StringVar(&opts.timeout, "timeout", "", "HTTP timeout, such as 15s")
	fs.BoolVar(&opts.check, "check", false, "check Emby authentication without starting a scan")
	if err := fs.Parse(args); err != nil {
		return cliOptions{}, err
	}
	if fs.NArg() != 0 {
		return cliOptions{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return opts, nil
}

func loadConfig(opts cliOptions, getenv func(string) string) (config, error) {
	var fromFile fileConfig
	configPath := firstNonEmpty(opts.configPath, getenv("EMBY_RESCAN_CONFIG"))
	if configPath != "" {
		f, err := os.Open(configPath)
		if err != nil {
			return config{}, fmt.Errorf("open config file: %w", err)
		}
		defer f.Close()

		decoder := json.NewDecoder(f)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&fromFile); err != nil {
			return config{}, fmt.Errorf("parse config file: %w", err)
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return config{}, fmt.Errorf("parse config file: %w", err)
		}
	}

	result := config{
		URL:    firstNonEmpty(opts.url, getenv("EMBY_URL"), fromFile.URL),
		APIKey: firstNonEmpty(opts.apiKey, getenv("EMBY_API_KEY"), fromFile.APIKey),
	}

	libraryIDs := firstNonEmpty(opts.libraryIDs, getenv("EMBY_LIBRARY_IDS"))
	if libraryIDs != "" {
		result.LibraryIDs = splitList(libraryIDs)
	} else {
		result.LibraryIDs = cleanList(fromFile.LibraryIDs)
	}

	timeoutText := firstNonEmpty(opts.timeout, getenv("EMBY_TIMEOUT"), fromFile.Timeout)
	if timeoutText == "" {
		result.Timeout = defaultTimeout
	} else {
		timeout, err := time.ParseDuration(timeoutText)
		if err != nil || timeout <= 0 {
			return config{}, fmt.Errorf("timeout must be a positive Go duration (for example 15s)")
		}
		result.Timeout = timeout
	}

	if err := validateConfig(result); err != nil {
		return config{}, err
	}
	return result, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("configuration must contain exactly one JSON object")
	}
	return err
}

func validateConfig(cfg config) error {
	if strings.TrimSpace(cfg.URL) == "" {
		return errors.New("Emby URL is required (set url in the config file or EMBY_URL)")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return errors.New("Emby API key is required (set api_key in the config file or EMBY_API_KEY)")
	}

	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("Emby URL must be an absolute http:// or https:// URL")
	}
	return nil
}

func checkConnection(ctx context.Context, client *http.Client, cfg config) error {
	endpoint, err := endpointURL(cfg.URL, "/System/Info", nil)
	if err != nil {
		return err
	}
	return doRequest(ctx, client, http.MethodGet, endpoint, cfg.APIKey)
}

func refreshLibraries(ctx context.Context, client *http.Client, cfg config) error {
	if len(cfg.LibraryIDs) == 0 {
		endpoint, err := endpointURL(cfg.URL, "/Library/Refresh", nil)
		if err != nil {
			return err
		}
		return doRequest(ctx, client, http.MethodPost, endpoint, cfg.APIKey)
	}

	query := url.Values{
		"Recursive":           {"true"},
		"MetadataRefreshMode": {"Default"},
		"ImageRefreshMode":    {"Default"},
		"ReplaceAllMetadata":  {"false"},
		"ReplaceAllImages":    {"false"},
	}

	for _, id := range cfg.LibraryIDs {
		endpoint, err := endpointURL(cfg.URL, "/Items/"+url.PathEscape(id)+"/Refresh", query)
		if err != nil {
			return err
		}
		if err := doRequest(ctx, client, http.MethodPost, endpoint, cfg.APIKey); err != nil {
			return fmt.Errorf("library item %s: %w", id, err)
		}
	}
	return nil
}

func doRequest(ctx context.Context, client *http.Client, method, endpoint, apiKey string) error {
	var requestBody io.Reader
	if method == http.MethodPost {
		// Emby expects a request body (or an explicit content length) on these
		// POST endpoints. An empty JSON object also satisfies item refresh's
		// BaseRefreshRequest body.
		requestBody = bytes.NewReader([]byte("{}"))
	}

	request, err := http.NewRequestWithContext(ctx, method, endpoint, requestBody)
	if err != nil {
		return err
	}
	request.Header.Set("X-Emby-Token", apiKey)
	request.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode >= 200 && response.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil
	}

	responseBody, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	detail := strings.TrimSpace(string(responseBody))
	if detail == "" {
		return fmt.Errorf("Emby returned %s", response.Status)
	}
	return fmt.Errorf("Emby returned %s: %s", response.Status, detail)
}

func endpointURL(base, endpointPath string, query url.Values) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + strings.TrimLeft(endpointPath, "/")
	u.RawPath = ""
	if query != nil {
		u.RawQuery = query.Encode()
	}
	return u.String(), nil
}

func arrEventType(getenv func(string) string) string {
	return firstNonEmpty(
		getenv("radarr_eventtype"),
		getenv("RADARR_EVENTTYPE"),
		getenv("Radarr_EventType"),
		getenv("sonarr_eventtype"),
		getenv("SONARR_EVENTTYPE"),
		getenv("Sonarr_EventType"),
	)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func splitList(value string) []string {
	return cleanList(strings.Split(value, ","))
}

func cleanList(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
