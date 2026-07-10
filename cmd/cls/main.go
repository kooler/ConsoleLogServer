package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// Set via -ldflags at release time by GoReleaser.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

type config struct {
	Server string
	APIKey string
}

type apiLogsResponse struct {
	Entries    []logEntry `json:"entries"`
	Limit      int        `json:"limit"`
	Count      int        `json:"count"`
	HasMore    bool       `json:"has_more"`
	NextCursor string     `json:"next_cursor,omitempty"`
}

type logEntry struct {
	Time      time.Time `json:"time"`
	Level     string    `json:"level"`
	Msg       string    `json:"msg"`
	UserID    string    `json:"user_id,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	App       string    `json:"app,omitempty"`
	Env       string    `json:"env,omitempty"`
}

func main() {
	q := flag.String("q", "", "substring search in log messages")
	labels := flag.String("labels", "", "label filter CSV (e.g. session=abc,app=myapp,env=prod)")
	level := flag.String("level", "", "level filter: error, warn, info, debug")
	startF := flag.String("start", "", "start time (2006-01-02T15:04 or relative like -1h)")
	endF := flag.String("end", "", "end time (2006-01-02T15:04 or relative like -30m)")
	limit := flag.Int("limit", 50, "results per page (max 100)")
	after := flag.String("after", "", "cursor for next page (use next_cursor from previous response)")
	jsonOut := flag.Bool("json", false, "output raw JSON (for AI agents / piping)")
	serverF := flag.String("server", "", "server URL (overrides config)")
	apiKeyF := flag.String("api-key", "", "API key (overrides config)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("cls %s (commit %s, built %s)\n", version, commit, date)
		return
	}

	cfg := loadConfig()
	if *serverF != "" {
		cfg.Server = *serverF
	}
	if *apiKeyF != "" {
		cfg.APIKey = *apiKeyF
	}
	if cfg.Server == "" {
		fmt.Fprintln(os.Stderr, "error: server URL not configured. Set it via -server flag, CLS_SERVER env, a .cls.config file (searched from the current directory upward), or ~/.config/cls")
		os.Exit(1)
	}
	if cfg.APIKey == "" {
		fmt.Fprintln(os.Stderr, "error: API key not configured. Set it via -api-key flag, CLS_API_KEY env, a .cls.config file (searched from the current directory upward), or ~/.config/cls")
		os.Exit(1)
	}

	if *limit < 1 {
		*limit = 1
	}
	if *limit > 100 {
		*limit = 100
	}

	// Build request URL
	u, err := url.Parse(strings.TrimRight(cfg.Server, "/") + "/api/logs")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: invalid server URL: %v\n", err)
		os.Exit(1)
	}
	qv := u.Query()
	if *q != "" {
		qv.Set("q", *q)
	}
	if *labels != "" {
		qv.Set("labels", *labels)
	}
	if *level != "" {
		qv.Set("level", *level)
	}
	if *startF != "" {
		qv.Set("start", resolveTime(*startF))
	}
	if *endF != "" {
		qv.Set("end", resolveTime(*endF))
	}
	qv.Set("limit", strconv.Itoa(*limit))
	if *after != "" {
		qv.Set("after", *after)
	}
	u.RawQuery = qv.Encode()

	// Make request
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: request failed: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: reading response: %v\n", err)
		os.Exit(1)
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Error != "" {
			fmt.Fprintf(os.Stderr, "error: %s\n", apiErr.Error)
		} else {
			fmt.Fprintf(os.Stderr, "error: HTTP %d: %s\n", resp.StatusCode, string(body))
		}
		os.Exit(1)
	}

	var result apiLogsResponse
	if err := json.Unmarshal(body, &result); err != nil {
		fmt.Fprintf(os.Stderr, "error: decoding response: %v\n", err)
		os.Exit(1)
	}

	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(result)
		return
	}

	formatTable(result)
}

func parseConfigFile(path string, cfg *config) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "server":
			cfg.Server = v
		case "api_key":
			cfg.APIKey = v
		}
	}
}

// findProjectConfig walks up from the current directory looking for the nearest
// .cls.config, stopping at the filesystem root. Mirrors how git/eslint discover
// their config so a command works from any subdirectory of the project.
func findProjectConfig() (string, bool) {
	dir, err := os.Getwd()
	if err != nil {
		return "", false
	}
	for {
		p := filepath.Join(dir, ".cls.config")
		if _, err := os.Stat(p); err == nil {
			return p, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func loadConfig() config {
	var cfg config

	// 1. Global config: ~/.config/cls
	home, err := os.UserHomeDir()
	if err == nil {
		parseConfigFile(filepath.Join(home, ".config", "cls"), &cfg)
	}

	// 2. Project config: nearest .cls.config, searching CWD upward (overrides global)
	if path, ok := findProjectConfig(); ok {
		parseConfigFile(path, &cfg)
	}

	// 3. Env vars override files
	if v := os.Getenv("CLS_SERVER"); v != "" {
		cfg.Server = v
	}
	if v := os.Getenv("CLS_API_KEY"); v != "" {
		cfg.APIKey = v
	}

	return cfg
}

// resolveTime converts a time string to a format the API understands.
// Supports relative durations like "-1h", "-30m", "-24h" in addition to
// absolute timestamps like "2006-01-02T15:04".
func resolveTime(s string) string {
	if strings.HasPrefix(s, "-") {
		d, err := time.ParseDuration(s[1:])
		if err == nil {
			return time.Now().Add(-d).UTC().Format(time.RFC3339)
		}
	}
	// Return as-is for absolute timestamps
	return s
}

func formatTable(result apiLogsResponse) {
	if result.Count == 0 {
		fmt.Println("No log entries found.")
		return
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "TIME\tLEVEL\tMESSAGE")
	_, _ = fmt.Fprintln(w, "----\t-----\t-------")
	for _, e := range result.Entries {
		ts := e.Time.Local().Format("2006-01-02 15:04:05")
		msg := e.Msg
		if len(msg) > 120 {
			msg = msg[:117] + "..."
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", ts, e.Level, msg)

		// Meta line if any metadata present
		var meta []string
		if e.UserID != "" {
			meta = append(meta, "user:"+e.UserID)
		}
		if e.SessionID != "" {
			meta = append(meta, "session:"+e.SessionID)
		}
		if e.App != "" {
			meta = append(meta, "app:"+e.App)
		}
		if e.Env != "" {
			meta = append(meta, "env:"+e.Env)
		}
		if len(meta) > 0 {
			_, _ = fmt.Fprintf(w, "\t\t%s\n", strings.Join(meta, "  "))
		}
	}
	_ = w.Flush()

	// Footer
	more := ""
	if result.HasMore && result.NextCursor != "" {
		more = " | more available (use -after " + result.NextCursor + ")"
	}
	fmt.Printf("\n--- %d entries%s ---\n", result.Count, more)
}
