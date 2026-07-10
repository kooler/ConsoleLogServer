/* Console Log Server (CLS) – tiny browser client for Loki via gateway
   Exposes global `CLS` with:
     - CLS.init({ endpoint, apiKey, defaultLabels?, batchIntervalMs?, maxBatch?, maxQueue? })
     - CLS.identify({ userId, sessionId? })
     - CLS.setLabel(key, value)
     - CLS.log(level, message, fields?)
     - CLS.flush({ sync?: boolean })
     - CLS.hookConsole()
   No dependencies. ~3KB gzipped.
*/
(function (global) {
  'use strict';

  var state = {
    endpoint: null,
    apiKey: null,
    labels: { app: 'web', env: 'prod' },
    userId: 'anon',
    sessionId: null,
    queue: [],
    timer: null,
    batchIntervalMs: 5000,
    maxBatch: 200,
    maxQueue: 2000
  };

  // --- utils ------------------------------------------------------------
  function nowISO() { return new Date().toISOString(); }
  function nsNow() { return String(Date.now() * 1_000_000); }

  function uuidv4() {
    // crypto-based uuid v4
    if (crypto && crypto.randomUUID) return crypto.randomUUID();
    var b = new Uint8Array(16);
    crypto.getRandomValues(b);
    b[6] = (b[6] & 0x0f) | 0x40;
    b[8] = (b[8] & 0x3f) | 0x80;
    var hex = [];
    for (var i = 0; i < b.length; i++) {
      hex.push((b[i] + 0x100).toString(16).substring(1));
    }
    return (
      hex[0] + hex[1] + hex[2] + hex[3] + '-' +
      hex[4] + hex[5] + '-' + hex[6] + '-' + hex[7] + '-' +
      hex[8] + hex[9] + hex[10] + hex[11] + hex[12] + hex[13]
    );
  }

  function safeStringify(obj) {
    try {
      return JSON.stringify(obj);
    } catch (e) {
      try { return JSON.stringify(String(obj)); } catch (_) { return '"[unserializable]"'; }
    }
  }

  function ensureSession() {
    if (!state.sessionId) state.sessionId = uuidv4();
  }

  function schedule() {
    if (!state.timer) {
      state.timer = setTimeout(function () {
        state.timer = null;
        flush();
      }, state.batchIntervalMs);
    }
  }

  // --- core -------------------------------------------------------------
  function init(opts) {
    if (!opts || !opts.endpoint || !opts.apiKey) {
      throw new Error('CLS.init requires { endpoint, apiKey }');
    }
    state.endpoint = opts.endpoint;
    state.apiKey = opts.apiKey;
    if (opts.defaultLabels && typeof opts.defaultLabels === 'object') {
      // shallow copy
      for (var k in opts.defaultLabels) {
        if (Object.prototype.hasOwnProperty.call(opts.defaultLabels, k)) {
          state.labels[k] = String(opts.defaultLabels[k]);
        }
      }
    }
    if (typeof opts.batchIntervalMs === 'number') state.batchIntervalMs = opts.batchIntervalMs;
    if (typeof opts.maxBatch === 'number') state.maxBatch = opts.maxBatch;
    if (typeof opts.maxQueue === 'number') state.maxQueue = opts.maxQueue;

    ensureSession();

    // flush on visibility/pagehide
    try {
      document.addEventListener('visibilitychange', function () {
        if (document.visibilityState !== 'visible') flush();
      });
      window.addEventListener('pagehide', function () { flush(); });
      window.addEventListener('beforeunload', function () { flush(); });
    } catch (_) {}
  }

  function identify(info) {
    if (!info) return;
    if (info.userId != null) state.userId = String(info.userId);
    if (info.sessionId) state.sessionId = String(info.sessionId);
    ensureSession();
  }

  function setLabel(key, value) {
    state.labels[String(key)] = String(value);
  }

  function buildLine(level, message, fields) {
    var e = {
      t: nowISO(),
      level: level,
      msg: String(message),
      user_id: state.userId,
      session_id: state.sessionId
    };
    // attach default labels as fields too (helpful in JSON viewers)
    for (var k in state.labels) {
      if (Object.prototype.hasOwnProperty.call(state.labels, k)) e[k] = state.labels[k];
    }
    if (fields && typeof fields === 'object') {
      for (var fk in fields) {
        if (!Object.prototype.hasOwnProperty.call(fields, fk)) continue;
        var val = fields[fk];
        // avoid overwriting core fields
        if (fk in e) continue;
        e[fk] = (typeof val === 'string' ? val : val instanceof Error ? (val.stack || val.message || String(val)) : val);
      }
    }
    return safeStringify(e);
  }

  function push(level, message, fields) {
    if (!state.endpoint || !state.apiKey) return; // not initialized
    ensureSession();

    var line = buildLine(level, message, fields);
    state.queue.push([nsNow(), line]);

    // keep queue bounded
    if (state.queue.length > state.maxQueue) {
      state.queue.splice(0, state.queue.length - state.maxQueue);
    }

    if (state.queue.length >= state.maxBatch) {
      flush();
    } else {
      schedule();
    }
  }

  function toPayload(batch) {
    // Loki push: one stream with labels & values
    var labels = Object.assign({}, state.labels, {
      user_id: state.userId,
      session_id: state.sessionId
    });
    return {
      streams: [{
        stream: labels,
        values: batch
      }]
    };
  }

  function doFetch(payload) {
    return fetch(state.endpoint, {
      method: 'POST',
      headers: {
        'content-type': 'application/json',
        // API key can be passed via Authorization; gateway accepts Bearer or x-log-secret
        'Authorization': 'Bearer ' + state.apiKey
      },
      body: JSON.stringify(payload),
      keepalive: true
    });
  }

  function flush() {
    if (state.timer) { clearTimeout(state.timer); state.timer = null; }
    if (!state.queue.length) return;

    var batch = state.queue.splice(0, state.queue.length);
    var payload = toPayload(batch);

    try {
      doFetch(payload);
    } catch (_) {
      // swallow – best effort
    }
  }

  function hookConsole() {
    var levels = ['debug', 'log', 'info', 'warn', 'error'];
    var orig = {};
    levels.forEach(function (lvl) { orig[lvl] = console[lvl] ? console[lvl].bind(console) : function () {}; });

    function fmtArgs(args) {
      return args.map(function (a) {
        if (typeof a === 'string') return a;
        if (a instanceof Error) return a.stack || a.message || String(a);
        return safeStringify(a);
      }).join(' ');
    }

    levels.forEach(function (lvl) {
      console[lvl] = function () {
        try { push(lvl, fmtArgs([].slice.call(arguments))); } catch (_) {}
        orig[lvl].apply(console, arguments);
      };
    });
  }

  // Public API
  var api = {
    init: init,
    identify: identify,
    setLabel: setLabel,
    log: function (level, message, fields) { push(level || 'info', message, fields); },
    flush: function () { flush(); },
    hookConsole: hookConsole
  };

  // UMD-ish export
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = api;
  } else {
    global.CLS = api;
  }

})(typeof window !== 'undefined' ? window : this);