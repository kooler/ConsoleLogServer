package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type apiLogsResponse struct {
	Entries    []logEntry `json:"entries"`
	Limit      int        `json:"limit"`
	Count      int        `json:"count"`
	HasMore    bool       `json:"has_more"`
	NextCursor string     `json:"next_cursor,omitempty"` // ns timestamp; pass back as ?after=<cursor> for next page
}

type apiError struct {
	Error string `json:"error"`
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiError{Error: msg})
}

func apiLogsHandler(env Env, db *DB) http.HandlerFunc {
	client := &http.Client{Timeout: env.QueryTimeout}

	lokiBase := env.LokiURL
	if i := strings.Index(lokiBase, "/loki/api/v1/push"); i > 0 {
		lokiBase = lokiBase[:i]
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		// API key auth (same as ingest)
		var presented string
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			presented = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		}
		if presented == "" {
			presented = r.Header.Get("x-log-secret")
		}
		// Throttle auth-failure floods before spending a DB lookup + argon2.
		ip := clientIP(r, env.TrustProxy)
		if authFailLimiter.blocked(ip, time.Now()) {
			writeJSONError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
		orgKey, ok := db.verifyAPIKey(r.Context(), presented)
		if !ok {
			authFailLimiter.fail(ip, time.Now())
			writeJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}

		// Parse query params
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		lblStr := strings.TrimSpace(r.URL.Query().Get("labels"))
		level := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("level")))

		limit := 100
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 100 {
				limit = n
			}
		}

		now := time.Now()
		start := now.Add(-24 * time.Hour)
		if v := r.URL.Query().Get("start"); v != "" {
			if t, ok := parseLocalDT(v); ok {
				start = t
			} else if t, err := time.Parse(time.RFC3339, v); err == nil {
				start = t
			}
		}
		end := now
		if v := r.URL.Query().Get("end"); v != "" {
			if t, ok := parseLocalDT(v); ok {
				end = t
			} else if t, err := time.Parse(time.RFC3339, v); err == nil {
				end = t
			}
		}
		if end.Before(start) {
			start, end = end, start
		}

		// Cursor: ?after=<ns> advances the window start past the last entry
		// returned in the previous response. Loki's `start` is inclusive, so
		// we pass after+1 to avoid refetching the boundary entry.
		if v := r.URL.Query().Get("after"); v != "" {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				cursorStart := time.Unix(0, n+1)
				if cursorStart.After(start) {
					start = cursorStart
				}
			}
		}

		// Build Loki query
		labels := parseLabelCSV(lblStr)
		selector := buildSelector(labels)
		if selector == "{}" {
			selector = `{app=~".+"}`
		}
		query := buildQuery(selector, q)
		switch level {
		case "error", "warn", "info", "debug":
			query += ` | json | level=~"(?i)` + level + `"`
		}

		entries, err := fetchLokiChunk(r.Context(), client, lokiBase, orgKey, query, start, end, limit)
		if err != nil {
			// The underlying error can carry the internal Loki URL/query and its
			// raw response body; keep those in the server log and hand the client
			// a generic message only.
			log.Printf("api/logs: loki fetch tenant=%s: %v", orgKey, err)
			writeJSONError(w, http.StatusBadGateway, "log backend unavailable")
			return
		}

		// has_more is true when we filled the page — there may be more entries
		// past the last timestamp. next_cursor is the largest ns we saw, which
		// the client passes back as ?after= to fetch the following batch.
		hasMore := len(entries) >= limit
		nextCursor := ""
		if len(entries) > 0 {
			var maxNs int64
			for _, e := range entries {
				if ns := e.Time.UnixNano(); ns > maxNs {
					maxNs = ns
				}
			}
			nextCursor = strconv.FormatInt(maxNs, 10)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiLogsResponse{
			Entries:    entries,
			Limit:      limit,
			Count:      len(entries),
			HasMore:    hasMore,
			NextCursor: nextCursor,
		})
	}
}

func fetchLokiChunk(ctx context.Context, client *http.Client, lokiBase, orgKey, query string, start, end time.Time, limit int) ([]logEntry, error) {
	if !start.Before(end) {
		return nil, nil
	}

	u, _ := url.Parse(lokiBase + "/loki/api/v1/query_range")
	qv := u.Query()
	qv.Set("query", query)
	qv.Set("limit", strconv.Itoa(limit))
	qv.Set("direction", "forward")
	qv.Set("start", strconv.FormatInt(start.UnixNano(), 10))
	qv.Set("end", strconv.FormatInt(end.UnixNano(), 10))
	u.RawQuery = qv.Encode()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("X-Scope-OrgID", orgKey)

	resp, err := client.Do(req)
	if err != nil {
		if os.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("query timed out; narrow the time window or add a label/level filter")
		}
		return nil, fmt.Errorf("loki query error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		log.Printf("api: loki query_range %s tenant=%s url=%s body=%s",
			resp.Status, orgKey, u.String(), string(body))
		return nil, fmt.Errorf("loki error: %s", resp.Status)
	}

	var lr struct {
		Status string     `json:"status"`
		Data   lokiVector `json:"data"`
	}
	if err := json.Unmarshal(body, &lr); err != nil {
		return nil, fmt.Errorf("decode error: %v", err)
	}

	return flattenLokiStreams(lr.Data.Result, limit), nil
}
