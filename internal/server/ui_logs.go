package server

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// addLabel updates/sets key=value inside a labels CSV string like "app=a,env=prod"
// It also maps friendly keys ("user","session") to real label keys ("user_id","session_id").
func addLabel(labels, key, value string) string {
	// normalize aliases
	switch strings.ToLower(key) {
	case "user":
		key = "user_id"
	case "session":
		key = "session_id"
	}
	// parse existing
	m := parseLabelCSV(labels)
	// set/replace
	m[key] = value
	// rebuild deterministic order
	out := make([]string, 0, len(m))
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, fmt.Sprintf("%s=%s", k, m[k]))
	}
	return strings.Join(out, ",")
}

// --- logs page template (composes the shared layout) ----
var logsTpl = newPage("logs", `
{{define "content"}}
<div class="flex flex-wrap items-end justify-between gap-3 mb-5">
  <div>
    <div class="eyebrow">// query</div>
    <h1 class="mt-1 text-2xl font-semibold tracking-tight">Logs</h1>
  </div>
  <div class="font-mono text-xs text-muted">
    tenant <span class="badge ml-1">{{.OrgKey}}</span>
  </div>
</div>

{{if .ErrMsg}}
<div class="panel mb-4 border-error/40 bg-[color-mix(in_srgb,var(--color-error)_8%,transparent)] px-4 py-3 text-sm text-error">
  {{.ErrMsg}}
</div>
{{end}}

<form method="GET" action="/ui/logs" class="panel p-4 mb-4">
  <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-6 gap-3">
    <div class="sm:col-span-2 lg:col-span-3">
      <label class="lbl">Search</label>
      <input class="input font-mono" type="text" name="q" value="{{.Q}}" placeholder='substring to match in message'/>
    </div>
    <div class="sm:col-span-2 lg:col-span-3">
      <label class="lbl">Labels</label>
      <input class="input font-mono" type="text" name="labels" value="{{.Labels}}" placeholder='user=u123,app=myapp,env=prod'/>
    </div>
    <div>
      <label class="lbl">Level</label>
      <select class="input" name="level">
        <option value="" {{if eq .Level ""}}selected{{end}}>All</option>
        <option value="error" {{if eq .Level "error"}}selected{{end}}>Error</option>
        <option value="warn"  {{if eq .Level "warn"}}selected{{end}}>Warn</option>
        <option value="info"  {{if eq .Level "info"}}selected{{end}}>Info</option>
        <option value="debug" {{if eq .Level "debug"}}selected{{end}}>Debug</option>
      </select>
    </div>
    <div>
      <label class="lbl">From</label>
      <input class="input" type="datetime-local" name="start" value="{{.StartLocal}}"/>
    </div>
    <div>
      <label class="lbl">To</label>
      <input class="input" type="datetime-local" name="end" value="{{.EndLocal}}"/>
    </div>
    <div>
      <label class="lbl">Limit</label>
      <input class="input" type="number" min="1" max="5000" name="limit" value="{{.Limit}}"/>
    </div>
    <div class="flex items-end gap-2 sm:col-span-2">
      <button type="submit" class="btn btn-primary flex-1 sm:flex-none">
        <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/></svg>
        Search
      </button>
      <a class="btn btn-ghost flex-1 sm:flex-none" href="/ui/logs?level=error&start={{.StartLocal}}&end={{.EndLocal}}&limit={{.Limit}}">Reset</a>
    </div>
  </div>
</form>

<p class="mb-3 font-mono text-xs text-muted">
  range <b class="text-fg font-medium">{{.StartHuman}}</b> &rarr; <b class="text-fg font-medium">{{.EndHuman}}</b>
  <span class="mx-1 text-faint">·</span> showing {{len .Rows}} of max {{.Limit}}
</p>

<!-- Mobile: stacked cards (the table is hard to read on a phone) -->
<div class="space-y-2 sm:hidden">
  {{range .Rows}}
  <div class="panel p-3 {{.RowClass}}">
    <div class="flex items-center justify-between gap-2">
      <span class="font-mono text-[11px] font-semibold uppercase tracking-wide lvl-{{.LevelClass}}">{{.Level}}</span>
      <span class="font-mono text-[11px] text-muted">{{.Time}}</span>
    </div>
    <p class="mt-1.5 font-mono text-[13px] whitespace-pre-wrap break-words text-fg">{{.Msg}}</p>
    {{if or .UserID .SessionID .App .Env}}
    <div class="mt-2 flex flex-wrap gap-1.5">{{template "metabadges" metaCtx $ .}}</div>
    {{end}}
  </div>
  {{end}}
  {{if not .Rows}}<div class="panel p-6 text-center text-sm text-muted">No log entries match this query.</div>{{end}}
</div>

<!-- Tablet / desktop: table (scrolls within its panel on narrow widths) -->
<div class="panel overflow-hidden hidden sm:block">
  <div class="overflow-x-auto">
    <table class="w-full min-w-[720px] text-left font-mono text-[13px] border-collapse">
      <thead>
        <tr class="border-b border-border text-[11px] uppercase tracking-wider text-muted">
          <th class="px-3 py-2 font-medium whitespace-nowrap w-[180px]">Time</th>
          <th class="px-3 py-2 font-medium w-[72px]">Level</th>
          <th class="px-3 py-2 font-medium">Message</th>
          <th class="px-3 py-2 font-medium w-[220px]">Meta</th>
        </tr>
      </thead>
      <tbody>
        {{range .Rows}}
        <tr class="border-b border-border/70 align-top {{.RowClass}}">
          <td class="px-3 py-2 whitespace-nowrap text-muted">{{.Time}}</td>
          <td class="px-3 py-2 uppercase text-[11px] font-semibold tracking-wide lvl-{{.LevelClass}}">{{.Level}}</td>
          <td class="px-3 py-2 whitespace-pre-wrap break-words text-fg">{{.Msg}}</td>
          <td class="px-3 py-2"><div class="flex flex-wrap gap-1.5">{{template "metabadges" metaCtx $ .}}</div></td>
        </tr>
        {{end}}
        {{if not .Rows}}
        <tr><td colspan="4" class="px-3 py-10 text-center text-sm text-muted font-sans">No log entries match this query.</td></tr>
        {{end}}
      </tbody>
    </table>
  </div>
</div>
{{end}}

{{define "metabadges"}}{{$p := .P}}{{with .R}}
{{if .UserID}}<a class="badge hover:border-accent hover:text-fg transition-colors" href="/ui/logs?labels={{urlquery (addLabel $p.Labels "user_id" .UserID)}}&q={{urlquery $p.Q}}&level={{$p.Level}}&start={{$p.StartLocal}}&end={{$p.EndLocal}}&limit={{$p.Limit}}"><span class="text-faint">user</span> {{.UserID}}</a>{{end}}
{{if .SessionID}}<a class="badge hover:border-accent hover:text-fg transition-colors" href="/ui/logs?labels={{urlquery (addLabel $p.Labels "session_id" .SessionID)}}&q={{urlquery $p.Q}}&level={{$p.Level}}&start={{$p.StartLocal}}&end={{$p.EndLocal}}&limit={{$p.Limit}}"><span class="text-faint">session</span> {{.SessionID}}</a>{{end}}
{{if .App}}<a class="badge hover:border-accent hover:text-fg transition-colors" href="/ui/logs?labels={{urlquery (addLabel $p.Labels "app" .App)}}&q={{urlquery $p.Q}}&level={{$p.Level}}&start={{$p.StartLocal}}&end={{$p.EndLocal}}&limit={{$p.Limit}}"><span class="text-faint">app</span> {{.App}}</a>{{end}}
{{if .Env}}<a class="badge hover:border-accent hover:text-fg transition-colors" href="/ui/logs?labels={{urlquery (addLabel $p.Labels "env" .Env)}}&q={{urlquery $p.Q}}&level={{$p.Level}}&start={{$p.StartLocal}}&end={{$p.EndLocal}}&limit={{$p.Limit}}"><span class="text-faint">env</span> {{.Env}}</a>{{end}}
{{end}}{{end}}
`, template.FuncMap{
	"addLabel": addLabel,
	// metaCtx bundles the page params ($) and a row (.) so the shared
	// "metabadges" sub-template (used by both the mobile cards and the table)
	// can build filter links from a single dot.
	"metaCtx": func(p uiParams, r uiRow) map[string]any { return map[string]any{"P": p, "R": r} },
})

type logEntry struct {
	Time      time.Time `json:"time"`
	Level     string    `json:"level"`
	Msg       string    `json:"msg"`
	UserID    string    `json:"user_id,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	App       string    `json:"app,omitempty"`
	Env       string    `json:"env,omitempty"`
}

type uiRow struct {
	Time       string
	Level      string
	LevelClass string
	RowClass   string
	Msg        string
	UserID     string
	SessionID  string
	App        string
	Env        string
}

// Loki API response (subset)
type lokiVector struct {
	ResultType string          `json:"resultType"`
	Result     []lokiStream    `json:"result"`
	Stats      json.RawMessage `json:"stats"`
}
type lokiStream struct {
	Stream map[string]string `json:"stream"`
	Values [][]string        `json:"values"` // [ [ "<ns>", "<line>" ], ... ]
}

func levelClass(s string) string {
	switch strings.ToLower(s) {
	case "error":
		return "error"
	case "warn", "warning":
		return "warn"
	case "info":
		return "info"
	case "debug":
		return "debug"
	default:
		return ""
	}
}

// parseLabelCSV: "a=b,c=d" -> map[a]b map[c]d  (ignores bad tokens)
func parseLabelCSV(s string) map[string]string {
	out := map[string]string{}
	for _, tok := range strings.Split(s, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		kv := strings.SplitN(tok, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		v := strings.TrimSpace(kv[1])

		if k != "" && v != "" {
			switch strings.ToLower(k) {
			case "user":
				k = "user_id"
			case "session":
				k = "session_id"
			}
			out[k] = v
		}
	}
	return out
}

func buildSelector(labels map[string]string) string {
	if len(labels) == 0 {
		return `{}`
	}
	parts := make([]string, 0, len(labels))
	for k, v := range labels {
		vq := strings.ReplaceAll(v, `\`, `\\`)
		vq = strings.ReplaceAll(vq, `"`, `\"`)
		parts = append(parts, fmt.Sprintf(`%s="%s"`, k, vq))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func parseLocalDT(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	// datetime-local is like "2025-09-11T14:30" and carries no zone. Parse it in
	// time.Local so it matches the wall-clock the user typed and agrees with the
	// .Local() formatting used for display; time.Parse would assume UTC and skew
	// the query window by the local offset.
	if t, err := time.ParseInLocation("2006-01-02T15:04", s, time.Local); err == nil {
		return t, true
	}
	// try with seconds
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, time.Local); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func human(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04:05 MST")
}

// Build Loki query: <selector> [|= "search"]
func buildQuery(selector, q string) string {
	if q == "" {
		return selector
	}
	// escape backslashes first, then double quotes for LogQL string literal
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `"`, `\"`)
	return selector + ` |= "` + q + `"`
}

type uiParams struct {
	chrome
	Q, Labels            string
	Level                string
	StartLocal, EndLocal string
	Limit                int
	OrgKey               string
	StartHuman, EndHuman string
	Rows                 []uiRow
	ErrMsg               string
}

func logsUIHandler(env Env, auth *Auth, db *DB) http.HandlerFunc {
	client := &http.Client{Timeout: env.QueryTimeout}

	// derive Loki base URL for reads (strip /loki/api/v1/push if present)
	lokiBase := env.LokiURL
	if i := strings.Index(lokiBase, "/loki/api/v1/push"); i > 0 {
		lokiBase = lokiBase[:i]
	}

	return func(w http.ResponseWriter, r *http.Request) {
		// must be logged in (session from your existing auth.go)
		sv, ok := auth.GetSession(r, db)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}

		// Params
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		lblStr := strings.TrimSpace(r.URL.Query().Get("labels"))
		qLevel, ok := r.URL.Query()["level"]
		var level string
		if !ok {
			// no ?level at all → default to error
			level = "error"
		} else {
			level = strings.ToLower(strings.TrimSpace(qLevel[0]))
		}
		limit := 500
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 5000 {
				limit = n
			}
		}

		now := time.Now()
		start := now.Add(-24 * time.Hour)
		if v := r.URL.Query().Get("start"); v != "" {
			if t, ok := parseLocalDT(v); ok {
				start = t
			}
		}
		end := now
		if v := r.URL.Query().Get("end"); v != "" {
			if t, ok := parseLocalDT(v); ok {
				end = t
			}
		}
		if end.Before(start) {
			// swap
			start, end = end, start
		}

		labels := parseLabelCSV(lblStr)
		selector := buildSelector(labels)
		if selector == "{}" {
			selector = `{app=~".+"}` // require at least one label to avoid full scan
		}
		query := buildQuery(selector, q)

		// If a specific level is selected, filter inside the log line (JSON) by level (case-insensitive)
		switch level {
		case "error", "warn", "info", "debug":
			query += ` | json | level=~"(?i)` + level + `"`
		default:
			level = ""
		}

		// Loki query_range
		u, _ := url.Parse(lokiBase + "/loki/api/v1/query_range")
		qv := u.Query()
		qv.Set("query", query)
		qv.Set("limit", strconv.Itoa(limit))
		qv.Set("direction", "forward") // oldest first
		qv.Set("start", strconv.FormatInt(start.UnixNano(), 10))
		qv.Set("end", strconv.FormatInt(end.UnixNano(), 10))
		u.RawQuery = qv.Encode()

		req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
		req.Header.Set("X-Scope-OrgID", sv.OrgKey)

		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, "loki query error: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode/100 != 2 {
			log.Printf("loki query_range %s tenant=%s url=%s body=%s",
				resp.Status, sv.OrgKey, u.String(), string(body))
			data := uiParams{
				chrome:     newChrome("Logs · console.log(server)", "app", "logs", strings.ToLower(sv.Role) == "owner"),
				Q:          q,
				Labels:     lblStr,
				Level:      level,
				StartLocal: start.Local().Format("2006-01-02T15:04"),
				EndLocal:   end.Local().Format("2006-01-02T15:04"),
				Limit:      limit,
				OrgKey:     sv.OrgKey,
				StartHuman: human(start),
				EndHuman:   human(end),
				Rows:       []uiRow{},
				ErrMsg:     "Loki error: " + resp.Status + " — " + string(body),
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = logsTpl.ExecuteTemplate(w, "base", data)
			return
		}

		var lr struct {
			Status string     `json:"status"`
			Data   lokiVector `json:"data"`
		}
		if err := json.Unmarshal(body, &lr); err != nil {
			http.Error(w, "decode error: "+err.Error(), http.StatusBadGateway)
			return
		}

		// Flatten rows
		entries := flattenLokiStreams(lr.Data.Result, limit)
		rows := entriesToUIRows(entries)

		data := uiParams{
			chrome:     newChrome("Logs · console.log(server)", "app", "logs", strings.ToLower(sv.Role) == "owner"),
			Q:          q,
			Labels:     lblStr,
			Level:      level,
			StartLocal: start.Local().Format("2006-01-02T15:04"),
			EndLocal:   end.Local().Format("2006-01-02T15:04"),
			Limit:      limit,
			OrgKey:     sv.OrgKey,
			StartHuman: human(start),
			EndHuman:   human(end),
			Rows:       rows,
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = logsTpl.ExecuteTemplate(w, "base", data)
	}
}

func flattenLokiStreams(streams []lokiStream, maxRows int) []logEntry {
	entries := make([]logEntry, 0)
	for _, stream := range streams {
		for _, v := range stream.Values {
			if len(v) != 2 {
				continue
			}
			nsStr, line := v[0], v[1]
			ns, _ := strconv.ParseInt(nsStr, 10, 64)
			t := time.Unix(0, ns)
			e := logEntry{Time: t}
			var js map[string]any
			if json.Unmarshal([]byte(line), &js) == nil {
				if s, ok := str(js["level"]); ok {
					e.Level = s
				}
				if s, ok := str(js["msg"]); ok {
					e.Msg = s
				} else if s, ok := str(js["message"]); ok {
					e.Msg = s
				} else {
					e.Msg = line
				}
				if s, ok := str(js["userId"]); ok {
					e.UserID = s
				} else if s, ok := str(js["user_id"]); ok {
					e.UserID = s
				}
				if s, ok := str(js["sessionId"]); ok {
					e.SessionID = s
				} else if s, ok := str(js["session_id"]); ok {
					e.SessionID = s
				}
				if s, ok := str(js["app"]); ok {
					e.App = s
				}
				if s, ok := str(js["env"]); ok {
					e.Env = s
				}
			} else {
				e.Msg = line
			}
			entries = append(entries, e)
		}
	}
	// Loki returns each stream sorted internally, but merging multiple streams
	// interleaves them out of order. Sort ascending by timestamp so callers see
	// a globally time-ordered result (fixes UI interleaving and the API
	// next_cursor skip: the cursor is the max ns, so an unsorted cap could drop
	// earlier entries that were never returned).
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].Time.Before(entries[j].Time)
	})
	if maxRows >= 0 && len(entries) > maxRows {
		entries = entries[:maxRows]
	}
	return entries
}

func entriesToUIRows(entries []logEntry) []uiRow {
	rows := make([]uiRow, len(entries))
	for i, e := range entries {
		rows[i] = uiRow{
			Time:       human(e.Time),
			Level:      e.Level,
			LevelClass: levelClass(e.Level),
			Msg:        e.Msg,
			UserID:     e.UserID,
			SessionID:  e.SessionID,
			App:        e.App,
			Env:        e.Env,
		}
		switch strings.ToLower(e.Level) {
		case "error":
			rows[i].RowClass = "row-error"
		case "warn", "warning":
			rows[i].RowClass = "row-warn"
		}
	}
	return rows
}

func str(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case fmt.Stringer:
		return x.String(), true
	case float64:
		// avoid 1.000000; render without trailing zeros when possible
		s := strconv.FormatFloat(x, 'f', -1, 64)
		return s, true
	default:
		return "", false
	}
}
