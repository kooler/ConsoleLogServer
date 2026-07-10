package server

import "net/http"

// homeTpl is the public marketing landing page served at / for anonymous
// visitors. Copy (tagline, feature wording) is intentionally editable — see
// docs/tasks/website-redesign.md open items.
var homeTpl = newPage("home", `
{{define "content"}}
<!-- Hero -->
<section class="py-12 sm:py-20">
  <div class="grid lg:grid-cols-[1.05fr_0.95fr] gap-10 lg:gap-12 lg:items-center">
    <div>
      <div class="eyebrow">// browser console, captured</div>
      <h1 class="mt-4 text-4xl sm:text-5xl md:text-6xl font-semibold tracking-tight leading-[1.05]">
        See your users' browser console. From anywhere.
      </h1>
      <p class="mt-6 text-lg text-muted max-w-2xl">
        ConsoleLogServer captures <span class="font-mono text-fg">console.*</span> output from real browsers,
        stores it in durable label-indexed storage, and makes it searchable by session, user, app,
        environment, and level — from a web UI or the terminal.
      </p>
      <div class="mt-8 flex flex-col sm:flex-row gap-3">
        <a href="/login" class="btn btn-primary text-base px-5 py-2.5">
          Get started
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14M13 6l6 6-6 6"/></svg>
        </a>
        <a href="#how" class="btn btn-ghost text-base px-5 py-2.5">How it works</a>
      </div>
    </div>

    <!-- Decorative live-log terminal (large screens) -->
    <div class="hidden lg:block" aria-hidden="true">
      <div class="panel overflow-hidden shadow-sm">
        <div class="flex items-center gap-2 border-b border-border px-3 py-2">
          <span class="flex gap-1.5"><span class="h-2.5 w-2.5 rounded-full bg-border"></span><span class="h-2.5 w-2.5 rounded-full bg-border"></span><span class="h-2.5 w-2.5 rounded-full bg-border"></span></span>
          <span class="ml-1 font-mono text-[11px] text-muted">logs — checkout / prod</span>
        </div>
        <pre class="overflow-x-auto px-4 py-4 font-mono text-[12.5px] leading-[1.9]"><span class="text-faint">12:04:20</span> <span class="text-info">INFO </span> user navigated to /cart
<span class="text-faint">12:04:22</span> <span class="text-debug">DEBUG</span> cache hit product:8841 <span class="text-faint">(ttl 42s)</span>
<span class="text-faint">12:04:25</span> <span class="text-warn">WARN </span> deprecated api getUser() &rarr; v3
<span class="text-faint">12:04:31</span> <span class="text-error">ERROR</span> Uncaught TypeError: undefined 'id'
<span class="text-faint">12:04:31</span> <span class="text-faint">      </span> <span class="text-muted">at Cart.render (cart.js:88)</span>
<span class="text-faint">12:04:38</span> <span class="text-info">INFO </span> retry checkout <span class="text-faint">session=s_92fa</span></pre>
      </div>
    </div>
  </div>
</section>

<!-- Feature grid -->
<section class="py-8 border-t border-border">
  <div class="eyebrow mb-6">// what you get</div>
  <div class="grid gap-px bg-border sm:grid-cols-2 lg:grid-cols-3 rounded-lg overflow-hidden border border-border">
    {{range .Features}}
    <div class="bg-surface p-5">
      <div class="font-mono text-sm text-accent">[*]</div>
      <h3 class="mt-2 font-semibold tracking-tight">{{.Title}}</h3>
      <p class="mt-1.5 text-sm text-muted leading-relaxed">{{.Body}}</p>
    </div>
    {{end}}
  </div>
</section>

<!-- How it works -->
<section id="how" class="py-12 scroll-mt-20">
  <div class="eyebrow mb-6">// how it works</div>
  <div class="grid gap-8 lg:grid-cols-2 lg:items-start">
    <ol class="space-y-6">
      <li class="flex gap-4">
        <span class="shrink-0 grid place-items-center h-7 w-7 rounded-full border border-border bg-surface font-mono text-xs">1</span>
        <div>
          <h3 class="font-semibold tracking-tight">Drop in the snippet</h3>
          <p class="mt-1 text-sm text-muted">Add one script tag with your API key. It hooks the console and batches messages to the ingest endpoint.</p>
        </div>
      </li>
      <li class="flex gap-4">
        <span class="shrink-0 grid place-items-center h-7 w-7 rounded-full border border-border bg-surface font-mono text-xs">2</span>
        <div>
          <h3 class="font-semibold tracking-tight">Logs stream in</h3>
          <p class="mt-1 text-sm text-muted">Every <span class="font-mono text-fg">console.log/warn/error</span> from your users' browsers arrives tagged with session, user, app, and environment labels.</p>
        </div>
      </li>
      <li class="flex gap-4">
        <span class="shrink-0 grid place-items-center h-7 w-7 rounded-full border border-border bg-surface font-mono text-xs">3</span>
        <div>
          <h3 class="font-semibold tracking-tight">Search in the UI or CLI</h3>
          <p class="mt-1 text-sm text-muted">Filter by session, level, and time in the browser — or query the same logs from the terminal, built for AI agents debugging a specific session.</p>
        </div>
      </li>
    </ol>

    <div class="space-y-3">
      <div class="panel overflow-hidden">
        <div class="flex items-center gap-2 border-b border-border px-3 py-2">
          <span class="flex gap-1.5" aria-hidden="true"><span class="h-2.5 w-2.5 rounded-full bg-border"></span><span class="h-2.5 w-2.5 rounded-full bg-border"></span><span class="h-2.5 w-2.5 rounded-full bg-border"></span></span>
          <span class="font-mono text-[11px] text-muted">index.html</span>
        </div>
        <pre class="overflow-x-auto px-4 py-3 font-mono text-[12.5px] leading-relaxed text-fg"><span class="text-muted">&lt;script src="/static/cls.js" defer&gt;&lt;/script&gt;</span>
&lt;script&gt;
  CLS.<span class="text-accent">init</span>({
    endpoint: <span class="text-info">'/ingest'</span>,
    apiKey:   <span class="text-info">'ak_live_…'</span>,
    defaultLabels: { app: <span class="text-info">'web'</span>, env: <span class="text-info">'prod'</span> },
  });
  CLS.<span class="text-accent">identify</span>({ userId: <span class="text-info">'u123'</span> });
  CLS.<span class="text-accent">hookConsole</span>();
&lt;/script&gt;</pre>
      </div>
      <div class="panel overflow-hidden">
        <div class="flex items-center gap-2 border-b border-border px-3 py-2">
          <span class="font-mono text-[11px] text-muted">terminal</span>
        </div>
        <pre class="overflow-x-auto px-4 py-3 font-mono text-[12.5px] leading-relaxed text-fg"><span class="text-accent">$</span> cls <span class="text-muted">-labels</span> session=s_92fa <span class="text-muted">-level</span> error <span class="text-muted">-start</span> -1h</pre>
      </div>
    </div>
  </div>
</section>

<!-- CTA -->
<section class="py-12 border-t border-border">
  <div class="panel p-8 sm:p-12 text-center">
    <h2 class="text-2xl sm:text-3xl font-semibold tracking-tight">Stop guessing what broke in the browser.</h2>
    <p class="mt-3 text-muted max-w-xl mx-auto">Capture the console once, then search every session. Self-hostable as a single Go binary.</p>
    <a href="/login" class="btn btn-primary text-base px-5 py-2.5 mt-6">
      Get started
      <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14M13 6l6 6-6 6"/></svg>
    </a>
  </div>
</section>
{{end}}
`, nil)

type homeFeature struct{ Title, Body string }

type homeData struct {
	chrome
	Features []homeFeature
}

var homeFeatures = []homeFeature{
	{"One script tag", "Drop cls.js into your page with an API key. No SDK, no build step — it hooks the console and streams logs."},
	{"Search by anything", "Filter by session, user, app, environment, level, and time range. Click any label to pivot the whole view."},
	{"Built for AI agents", "A companion CLI queries the same logs from the terminal — point Claude Code, Codex, or any coding agent at one user's session to investigate a bug. Ships with a drop-in agent skill."},
	{"Team & API keys", "Invite your team into an organization, mint per-org API keys, and revoke them the moment they leak."},
	{"Durable storage", "Logs land in Loki — durable, label-indexed, and fast to query over wide time windows."},
	{"Self-hostable", "Ships as a single Go binary in one container. Run it on your own infrastructure, keep your data."},
}

// homePage serves the landing page to anonymous visitors and sends
// authenticated users straight to their logs.
func homePage(auth *Auth, db *DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Only handle the exact root; anything else under "/" is a 404 so we don't
		// swallow unknown paths behind the landing page.
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if _, ok := auth.GetSession(r, db); ok {
			http.Redirect(w, r, "/ui/logs", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = homeTpl.ExecuteTemplate(w, "base", homeData{
			chrome:   newChrome("ConsoleLogServer — browser console logs, captured & searchable", "marketing", "", false),
			Features: homeFeatures,
		})
	}
}
