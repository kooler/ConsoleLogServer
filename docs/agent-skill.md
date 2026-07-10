---
description: Query application logs from ConsoleLogServer using the `cls` CLI tool. Use when the user asks about logs, errors, debugging, or investigating issues in the app.
---

# cls — Log Viewer CLI

Use the `cls` command via the Bash tool to query application logs. Always use the `-json` flag so you can parse the output programmatically.

> Copy this file into your project's `.claude/skills/cls.md` to make it available
> to Claude Code. It works the same for any agent that can run a shell command.

## Usage

```
cls -json [flags]
```

## Flags

| Flag | Description | Example |
|------|-------------|---------|
| `-q` | Substring search in log messages | `-q "connection refused"` |
| `-level` | Filter by level: `error`, `warn`, `info`, `debug` | `-level error` |
| `-labels` | Filter by labels (CSV of key=value) | `-labels "app=v2,env=prod"` |
| `-start` | Start time — absolute (`2006-01-02T15:04`) or relative (`-1h`, `-24h`) | `-start -1h` |
| `-end` | End time — same format as start | `-end -30m` |
| `-limit` | Results per page, 1–100 (default 50) | `-limit 20` |
| `-after` | Cursor for the next page — pass the `next_cursor` from the previous response | `-after "eyJ..."` |
| `-json` | **Always use this.** Outputs machine-readable JSON | `-json` |
| `-server` | Server URL (overrides config) | `-server https://logs.example.com` |
| `-api-key` | API key (overrides config) | `-api-key ak_live_...` |

## JSON output structure

```json
{
  "entries": [
    {
      "time": "2025-01-15T10:30:00Z",
      "level": "error",
      "msg": "the log message",
      "user_id": "optional",
      "session_id": "optional",
      "app": "optional",
      "env": "optional"
    }
  ],
  "limit": 50,
  "count": 12,
  "has_more": false,
  "next_cursor": ""
}
```

## Common patterns

Recent errors:
```
cls -json -level error -start -1h
```

Search for a specific message across all levels:
```
cls -json -q "timeout" -start -24h
```

Filter by app and environment:
```
cls -json -labels "app=v2,env=prod" -level error -start -6h
```

Paginate (cursor-based): read `next_cursor` from one response and pass it to `-after`:
```
cls -json -limit 100
cls -json -limit 100 -after "<next_cursor from previous response>"
```

## Tips

- Start broad, then narrow down with filters — check errors first, then add `-q` to search.
- If `has_more` is `true`, take `next_cursor` from the response and pass it to `-after` for the next page. There is no page-number flag.
- Time filters accept relative Go durations like `-1h`, `-30m`, `-24h`. Day units are not supported, so use `-168h` for 7 days rather than `-7d`.
- The labels flag filters by metadata: `user_id`, `session_id`, `app`, `env` — use these to scope to a specific user session or service.
