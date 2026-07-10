package server

import "html/template"

// chrome holds the fields the shared layout (header/footer/head) needs. Each
// page's data struct embeds it so template field access stays flat (.Title,
// .NavMode, etc.) rather than nested under a wrapper.
type chrome struct {
	Title   string // <title> and, for auth pages, the card heading
	NavMode string // "app" (product nav), "marketing", or "auth" (minimal)
	Active  string // highlighted nav item on app pages: "logs" | "keys" | "org"
	IsOwner bool   // show the Org link in app nav
}

// newChrome is a small constructor so handlers read clearly at the call site.
func newChrome(title, navMode, active string, isOwner bool) chrome {
	return chrome{Title: title, NavMode: navMode, Active: active, IsOwner: isOwner}
}

// layoutHTML defines the base skeleton plus header/footer. Pages supply a
// {{define "content"}} block. Dark mode: the inline head script sets .dark
// before first paint (no flash) from localStorage or the OS preference; the
// toggle button persists an explicit override.
const layoutHTML = `
{{define "base"}}<!doctype html>
<html lang="en" class="h-full">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width,initial-scale=1"/>
<title>{{.Title}}</title>
<link rel="stylesheet" href="/static/app.css"/>
<script>(function(){try{var t=localStorage.getItem('theme');if(t==='dark'||(!t&&window.matchMedia&&window.matchMedia('(prefers-color-scheme: dark)').matches)){document.documentElement.classList.add('dark');}}catch(e){}})();</script>
</head>
<body class="min-h-full flex flex-col bg-bg text-fg font-sans antialiased">
{{template "header" .}}
<main class="w-full max-w-7xl mx-auto px-4 sm:px-6 py-8 flex-1">
{{template "content" .}}
</main>
{{template "footer" .}}
<script>function __toggleTheme(){try{var d=document.documentElement.classList.toggle('dark');localStorage.setItem('theme',d?'dark':'light');}catch(e){}}</script>
</body>
</html>{{end}}

{{define "header"}}
<header class="border-b border-border">
  <div class="w-full max-w-7xl mx-auto px-4 sm:px-6 h-14 flex items-center justify-between gap-3">
    <a href="{{if eq .NavMode "app"}}/ui/logs{{else}}/{{end}}" class="group flex items-center gap-2 font-mono text-sm font-semibold tracking-tight whitespace-nowrap">
      <span class="grid place-items-center h-5 w-5 rounded-sm bg-accent text-accent-fg text-[11px] leading-none" aria-hidden="true">&gt;_</span>
      ConsoleLogServer
    </a>
    <nav class="flex items-center gap-0.5 sm:gap-1 font-mono text-[13px]">
      {{if eq .NavMode "app"}}
        {{template "navlink" navItem "/ui/logs" "logs" (eq .Active "logs")}}
        {{template "navlink" navItem "/ui/keys" "keys" (eq .Active "keys")}}
        {{if .IsOwner}}{{template "navlink" navItem "/ui/org" "org" (eq .Active "org")}}{{end}}
        <span class="mx-1 h-4 w-px bg-border" aria-hidden="true"></span>
        <a href="/logout" class="px-2 py-1 rounded text-muted hover:text-fg transition-colors">logout</a>
      {{else if eq .NavMode "marketing"}}
        <a href="/login" class="px-3 py-1.5 rounded border border-fg bg-fg text-accent-fg hover:opacity-90 transition-opacity">sign&nbsp;in</a>
      {{end}}
      {{template "themetoggle" .}}
    </nav>
  </div>
</header>
{{end}}

{{define "navlink"}}
<a href="{{.Href}}" class="px-2 py-1 rounded transition-colors {{if .Active}}text-fg{{else}}text-muted hover:text-fg{{end}}">
  <span class="{{if .Active}}text-accent{{else}}text-faint{{end}}">[</span>{{.Label}}<span class="{{if .Active}}text-accent{{else}}text-faint{{end}}">]</span>
</a>
{{end}}

{{define "themetoggle"}}
<button type="button" onclick="__toggleTheme()" aria-label="Toggle dark mode" class="ml-1 grid place-items-center h-8 w-8 rounded border border-border text-muted hover:text-fg hover:border-faint transition-colors">
  <svg class="h-4 w-4 hidden dark:block" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>
  <svg class="h-4 w-4 block dark:hidden" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z"/></svg>
</button>
{{end}}

{{define "footer"}}
<footer class="border-t border-border mt-8">
  <div class="w-full max-w-7xl mx-auto px-4 sm:px-6 py-6 flex flex-col sm:flex-row items-center justify-between gap-2 font-mono text-xs text-muted">
    <span class="text-fg">ConsoleLogServer</span>
    <span>Browser console logs, captured &amp; searchable.</span>
  </div>
</footer>
{{end}}
`

// layoutFuncs are template helpers the shared layout relies on. Merge these into
// each page's FuncMap via newPage so nav rendering works everywhere.
var layoutFuncs = template.FuncMap{
	// navItem packages a nav link's fields for the "navlink" sub-template, since
	// html/template can't build a struct/map inline.
	"navItem": func(href, label string, active bool) map[string]any {
		return map[string]any{"Href": href, "Label": label, "Active": active}
	},
}

// newPage builds a template set: the shared layout, the layout helpers, the
// caller's extra funcs, and the page's {{define "content"}} body. Execute the
// result with ExecuteTemplate(w, "base", data).
func newPage(name, content string, funcs template.FuncMap) *template.Template {
	t := template.New(name).Funcs(layoutFuncs)
	if funcs != nil {
		t = t.Funcs(funcs)
	}
	template.Must(t.Parse(layoutHTML))
	template.Must(t.Parse(content))
	return t
}
