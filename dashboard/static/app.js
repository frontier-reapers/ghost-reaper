/* Ghost Reaper Dashboard Frontend — Reapers Arsenal Tactical UI
 * All untrusted game strings and memory contents are rendered with textContent
 * via safe DOM helpers (never innerHTML) to prevent XSS.
 */

const state = {
  overview: null,
  memories: [],
  statistics: null,
  runners: [],
  defaultCwd: "",
  prompts: [],
  mcps: [],
  managedMcps: [],
  arsenalMcp: null,
  objectives: [],
  runs: [],
  selectedRunId: null,
  runEvents: [],
  runEventSeqSet: new Set(),
  runEventSource: null,
  runStreamRetryTimer: null,
  runStreamRetries: 0,
  runStreamRenderRaf: 0,
  rawJsonMode: false,
  autoScroll: true,
  detailOverrides: new Map(),
  expandedCharacters: new Set(),
  expandedStats: new Set(),
  activeTab: "characters",
  pendingDelete: null,
  deleteTriggerEl: null,
  activityDialogTarget: null,
  activityDialogTriggerEl: null,
  toastTimer: null,
  dismissedUpdateVersion: null,
  alertAudioMuted: localStorage.getItem("ghostReaperAlertMuted") === "1",
  seenAlertKeys: new Set(),
  hasLoadedAlertsOnce: false,
  pip: {
    win: null,
    mode: "all", // "single" | "all"
    characterId: null,
    isDocumentPip: false,
    compact: localStorage.getItem("ghostReaperPipCompact") === "1",
    streamState: "connecting", // "live" | "error" | "connecting"
  },
  intel: {
    activeSubTab: "systems",
    summary: null,
    pageData: null,
    page: 1,
    pageSize: 25,
    sortBy: "last_seen_at",
    sortDir: "desc",
    q: "",
    system: "all",
    orbital: "",
    safety: "all",
    extra: "all",
    safetyTarget: null,
    safetyTriggerEl: null,
  },
};

function createEl(doc, tag, attrs = {}, children = []) {
  const node = doc.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === null || v === undefined) continue;
    if (k === "class") node.className = v;
    else if (k === "text") node.textContent = String(v);
    else if (k.startsWith("on") && typeof v === "function") {
      node.addEventListener(k.slice(2), v);
    } else {
      node.setAttribute(k, String(v));
    }
  }
  for (const child of children) {
    if (child === null || child === undefined) continue;
    if (typeof child === "string" || typeof child === "number") {
      node.appendChild(doc.createTextNode(String(child)));
    } else {
      node.appendChild(child);
    }
  }
  return node;
}

function el(tag, attrs = {}, children = []) {
  return createEl(document, tag, attrs, children);
}

function fmtNum(val, decimals = 1) {
  if (val === null || val === undefined || Number.isNaN(Number(val))) return "--";
  return Number(val).toFixed(decimals);
}

function fmtHz(val) {
  if (val === null || val === undefined || val === "") return "--";
  const n = Number(val);
  if (!Number.isFinite(n)) return "--";
  if (n <= 0) return "0Hz";
  if (n >= 10) return `${Math.round(n)}Hz`;
  return `${Number(n.toFixed(1))}Hz`;
}

function syncHzBadgeClass(val) {
  const n = Number(val);
  if (!Number.isFinite(n) || n < 3) return "badge-danger";
  if (n < 8) return "badge-warn";
  return "badge-ok";
}

function formatSyncTooltip(syncObj, syncHz, labelPrefix = "Client/MCP sync") {
  const hzVal = Number(syncHz);
  const exactHz = Number.isFinite(hzVal) ? `${hzVal.toFixed(2)} Hz` : "--";
  if (!syncObj || typeof syncObj !== "object") {
    return `${labelPrefix}: ${exactHz}`;
  }
  if (syncObj.hung === true) {
    return `${labelPrefix}: 0.00 Hz (client main thread stalled)`;
  }
  const parts = [`${labelPrefix}: ${exactHz}`];
  if (syncObj.avg_rtt_ms !== undefined && syncObj.avg_rtt_ms !== null) {
    parts.push(`avg RTT ${fmtNum(syncObj.avg_rtt_ms, 1)} ms`);
  }
  const ok = Number(syncObj.requests_ok || 0);
  const failed = Number(syncObj.requests_failed || 0);
  if (ok > 0 || failed > 0) {
    parts.push(`${ok} ok${failed > 0 ? `, ${failed} err` : ""}`);
  }
  if (syncObj.transport) {
    parts.push(`via ${String(syncObj.transport).toUpperCase()}`);
  }
  return parts.join(" · ");
}

function fmtUtc(iso) {
  if (!iso) return "--";
  return String(iso).replace("T", " ").replace("Z", " UTC");
}

function pct(value, max) {
  if (!max || max <= 0 || value === null || value === undefined) return 0;
  return Math.max(0, Math.min(100, (value / max) * 100));
}

function showToast(message) {
  const toast = document.getElementById("toastStatus");
  toast.textContent = message;
  toast.classList.remove("hidden");
  if (state.toastTimer) clearTimeout(state.toastTimer);
  state.toastTimer = setTimeout(() => {
    toast.classList.add("hidden");
  }, 4000);
}

function makeBar(label, rightText, percent, tone = "", doc = document) {
  return createEl(doc, "div", { class: "metric-item" }, [
    createEl(doc, "div", { class: "metric-top" }, [
      createEl(doc, "span", { class: "muted", text: label }),
      createEl(doc, "span", { class: "tech", text: rightText }),
    ]),
    createEl(doc, "div", { class: "bar-track" }, [
      createEl(doc, "div", {
        class: `bar-fill ${tone}`.trim(),
        style: `width: ${percent.toFixed(1)}%`,
      }),
    ]),
  ]);
}

async function fetchJSON(url, options = {}) {
  const res = await fetch(url, {
    headers: {
      "Content-Type": "application/json",
      "X-Ghost-Reaper": "1",
      ...(options.headers || {}),
    },
    ...options,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw Object.assign(new Error(data.error || `HTTP ${res.status}`), {
      status: res.status,
      code: data.code || "",
    });
  }
  return data;
}

const _sseTimers = new Map();
function scheduleSSERefresh(key, fn, delayMs = 250) {
  if (_sseTimers.has(key)) return;
  const id = setTimeout(() => {
    _sseTimers.delete(key);
    fn();
  }, delayMs);
  _sseTimers.set(key, id);
}

const _singleFlight = new Map();
function makeCoalescedLoader(key, fn) {
  return async function (...args) {
    let entry = _singleFlight.get(key);
    if (entry && entry.running) {
      entry.pending = true;
      entry.args = args;
      return entry.promise;
    }
    entry = { running: true, pending: false, args, promise: null };
    _singleFlight.set(key, entry);
    entry.promise = (async () => {
      try {
        do {
          entry.pending = false;
          await fn(...entry.args);
        } while (entry.pending);
      } finally {
        entry.running = false;
        if (_singleFlight.get(key) === entry) {
          _singleFlight.delete(key);
        }
      }
    })();
    return entry.promise;
  };
}

const _loadOverviewCoalesced = makeCoalescedLoader("overview", async () => {
  try {
    const data = await fetchJSON("/api/overview");
    state.overview = data;
    renderOverview();
  } catch (err) {
    console.error("Failed to load overview:", err);
  }
});

async function loadOverview() {
  return _loadOverviewCoalesced();
}

const _loadStatisticsCoalesced = makeCoalescedLoader("statistics", async () => {
  try {
    const data = await fetchJSON("/api/statistics");
    state.statistics = data;
    renderStatistics();
  } catch (err) {
    console.error("Failed to load statistics:", err);
  }
});

async function loadStatistics() {
  return _loadStatisticsCoalesced();
}

function makeStatCell(label, value, sub = "") {
  const kids = [
    el("span", { class: "stat-label", text: label }),
    el("span", { class: "stat-val tech", text: value }),
  ];
  if (sub) kids.push(el("span", { class: "stat-sub muted", text: sub }));
  return el("div", { class: "stat-cell" }, kids);
}

function fmtTokens(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return "0";
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(2)}M`;
  if (v >= 1_000) return `${(v / 1_000).toFixed(1)}K`;
  return String(Math.round(v));
}

function tokCell(val) {
  const n = Number(val || 0);
  return {
    text: fmtTokens(n),
    title: `${n.toLocaleString()} exact`,
    className: "num tech",
  };
}

function calcCacheHitRate(tokensIn, tokensCached) {
  const inTok = Number(tokensIn || 0);
  const cached = Number(tokensCached || 0);
  const denom = inTok + cached;
  if (!Number.isFinite(denom) || denom <= 0) return null;
  return Math.min(100, Math.max(0, (cached / denom) * 100));
}

function fmtCacheHitRate(tokensIn, tokensCached, precomputed = null, decimals = 1) {
  const denom = Number(tokensIn || 0) + Number(tokensCached || 0);
  let rate = null;
  if (precomputed !== null && precomputed !== undefined && Number.isFinite(Number(precomputed)) && denom > 0) {
    rate = Math.min(100, Math.max(0, Number(precomputed)));
  } else {
    rate = calcCacheHitRate(tokensIn, tokensCached);
  }
  if (rate === null) return "--";
  return `${rate.toFixed(decimals)}%`;
}

function cacheHitCell(row) {
  const inTok = Number((row && row.tokens_in) || 0);
  const cached = Number((row && row.tokens_cached) || 0);
  const denom = inTok + cached;
  const text = fmtCacheHitRate(inTok, cached, row ? row.cache_hit_rate : null, 1);
  const exactPct = fmtCacheHitRate(inTok, cached, row ? row.cache_hit_rate : null, 2);
  return {
    text,
    title: denom > 0 ? `${exactPct} (${cached.toLocaleString()} / ${denom.toLocaleString()} prompt tokens)` : "No prompt tokens recorded",
    className: "num tech",
  };
}

function fmtDurShort(seconds) {
  const s = Number(seconds || 0);
  if (!Number.isFinite(s) || s <= 0) return "0s";
  if (s >= 3600) return `${(s / 3600).toFixed(1)}h`;
  if (s >= 60) return `${Math.round(s / 60)}m`;
  return `${Math.round(s)}s`;
}

function calcWaitPct(run) {
  const waitSec = Number((run && run.wait_seconds) || 0);
  if (!Number.isFinite(waitSec) || waitSec <= 0 || !run || !run.started_at) return null;
  const startMs = Date.parse(run.started_at);
  const endMs = run.finished_at ? Date.parse(run.finished_at) : Date.now();
  const wallSec = (endMs - startMs) / 1000;
  if (!Number.isFinite(wallSec) || wallSec <= 0) return null;
  return Math.min(100, Math.max(0, (waitSec / wallSec) * 100));
}

function fmtRunLoopHealth(run) {
  if (!run) return "";
  const parts = [];
  const tools = Number(run.tool_calls || 0);
  const errs = Number(run.tool_errors || 0);
  if (tools > 0) {
    const errPct = ((errs / tools) * 100).toFixed(1);
    parts.push(`${tools.toLocaleString()} tools (${errPct}% err)`);
  }
  const waitSec = Number(run.wait_seconds || 0);
  if (waitSec > 0) {
    const wp = calcWaitPct(run);
    parts.push(wp !== null ? `wait ${wp.toFixed(0)}% (${fmtDurShort(waitSec)})` : `wait ${fmtDurShort(waitSec)}`);
  }
  return parts.join(" · ");
}

function numCell(val) {
  const n = Number(val || 0);
  return {
    text: Number.isFinite(n) ? n.toLocaleString() : String(val || 0),
    className: "num tech",
  };
}

function makeDetailTable(title, headers, rows) {
  const block = el("div", { class: "stat-detail-block" }, [
    el("h4", { class: "stat-detail-title", text: `${title} (${rows.length})` }),
  ]);
  if (!rows.length) {
    block.appendChild(el("div", { class: "muted small", text: "None recorded yet." }));
    return block;
  }
  const toCellProps = (c) => (c && typeof c === "object" ? c : { text: c });
  const thead = el("thead", {}, [el("tr", {}, headers.map((h) => el("th", toCellProps(h))))]);
  const tbody = el("tbody", {}, rows.map((r) => el("tr", {}, r.map((cell) => el("td", toCellProps(cell))))));
  block.appendChild(el("div", { class: "table-wrap" }, [el("table", { class: "data-table" }, [thead, tbody])]));
  return block;
}

function renderStatistics() {
  const data = state.statistics;
  const fleetEl = document.getElementById("statsFleetSummary");
  const tokensEl = document.getElementById("statsTokensPanel");
  const listEl = document.getElementById("statsCharactersContainer");
  const emptyEl = document.getElementById("statsEmpty");
  const navCount = document.getElementById("navCountStatistics");
  if (!fleetEl || !listEl || !emptyEl) return;

  fleetEl.textContent = "";
  listEl.textContent = "";
  if (tokensEl) {
    tokensEl.textContent = "";
    tokensEl.classList.add("hidden");
  }

  const chars = (data && data.characters) || [];
  const f = (data && data.fleet) || {};
  const tokStats = (data && data.token_usage) || {};
  const byRunner = tokStats.by_runner || [];
  const byModel = tokStats.by_model || [];
  const byThinking = tokStats.by_thinking || [];
  const recentRuns = tokStats.recent_runs || [];
  const hasTokenData =
    (f.tokens_in || 0) > 0 || (f.tokens_out || 0) > 0 || (f.tokens_cached || 0) > 0 || recentRuns.length > 0;

  if (!chars.length && !hasTokenData) {
    if (navCount) navCount.textContent = "0";
    emptyEl.classList.remove("hidden");
    return;
  }
  emptyEl.classList.add("hidden");
  if (navCount) navCount.textContent = String(chars.length);

  const fleetSyncSub =
    (f.sync_samples_count || 0) > 0
      ? [
          `now ${fmtHz(f.sync_hz_current)}`,
          `${fmtNum(f.sync_avg_rtt_ms, 1)}ms`,
          `${fmtHz(f.sync_hz_min)}–${fmtHz(f.sync_hz_max)}`,
          `${Number(f.sync_requests_ok || 0).toLocaleString()} reqs`,
          (f.sync_requests_failed || 0) > 0
            ? `${Number(f.sync_requests_failed).toLocaleString()} err`
            : null,
        ]
          .filter(Boolean)
          .join(" · ")
      : "awaiting samples";

  const fleetCells = [
    makeStatCell("HOURS PLAYED", `${fmtNum(f.hours_played, 2)} h`),
    makeStatCell(
      "SYNC FREQ",
      (f.sync_samples_count || 0) > 0 ? fmtHz(f.sync_avg_hz) : "--",
      fleetSyncSub
    ),
    makeStatCell(
      "SHIPS LOST",
      String(f.ships_lost || 0),
      (f.hours_played || 0) > 0
        ? `${fmtNum(f.ships_lost_per_hour, 2)}/h · ${fmtNum(f.total_death_damage, 0)} death dmg`
        : `${fmtNum(f.total_death_damage, 0)} death dmg`
    ),
    makeStatCell("NPCS ENGAGED", String(f.npcs_engaged || 0), `${f.npcs_destroyed || 0} destroyed · ${fmtNum(f.npc_damage_dealt, 0)} dmg`),
    makeStatCell("ROCKS MINED", String(f.rocks_mined || 0), `${fmtNum(f.volume_mined_m3, 1)} m³`),
    makeStatCell("ITEMS MFG", fmtNum(f.items_manufactured, 0)),
    makeStatCell("ASSEMBLIES BUILT", String(f.assemblies_built || 0)),
    makeStatCell("PLAYERS MET", String(f.players_encountered || 0)),
    makeStatCell("SYSTEMS", `${f.systems_visited || 0} / ${f.systems_seen || 0}`, "visited / seen"),
    makeStatCell("ORBITALS SEEN", String(f.orbitals_seen || 0)),
    makeStatCell("FUEL / DIST", `${fmtNum(f.fuel_consumed, 1)}`, `${fmtNum(f.distance_travelled_km, 0)} km · ${f.jumps_completed || 0} jumps`),
    makeStatCell("TOKENS IN", fmtTokens(f.tokens_in), `${Number(f.tokens_in || 0).toLocaleString()} exact`),
    makeStatCell("TOKENS OUT", fmtTokens(f.tokens_out), `${Number(f.tokens_out || 0).toLocaleString()} exact`),
    makeStatCell("TOKENS CACHED", fmtTokens(f.tokens_cached), `${Number(f.tokens_cached || 0).toLocaleString()} exact`),
    makeStatCell(
      "CACHE HIT RATE",
      fmtCacheHitRate(f.tokens_in, f.tokens_cached, f.cache_hit_rate),
      `${fmtTokens(f.tokens_cached)} / ${fmtTokens((f.tokens_in || 0) + (f.tokens_cached || 0))} prompt`
    ),
  ];
  for (const c of fleetCells) fleetEl.appendChild(c);

  const fmtModel = (m) => (m && String(m).trim() ? String(m).trim() : "(default)");
  const fmtThink = (t) => (t && String(t).trim() ? String(t).toUpperCase() : "(default)");
  if (tokensEl && (byRunner.length || byModel.length || byThinking.length || recentRuns.length)) {
    tokensEl.classList.remove("hidden");
    tokensEl.appendChild(
      el("div", { class: "block-header" }, [
        el("h3", { text: "AI TOKEN USAGE" }),
        el("span", {
          class: "muted small tech",
          text: `In ${fmtTokens(f.tokens_in)} · Out ${fmtTokens(f.tokens_out)} · Cached ${fmtTokens(f.tokens_cached)} · Cache Hit ${fmtCacheHitRate(f.tokens_in, f.tokens_cached, f.cache_hit_rate)} · Thinking ${fmtTokens(f.tokens_thinking)}`,
        }),
      ])
    );
    tokensEl.appendChild(
      el("div", { class: "stats-tokens-grid" }, [
        makeDetailTable(
          "By Model & Thinking",
          [
            "Model",
            "Level",
            { text: "Runs", className: "num" },
            { text: "In", className: "num" },
            { text: "Out", className: "num" },
            { text: "Cached", className: "num" },
            { text: "Hit %", className: "num" },
            { text: "Think", className: "num" },
          ],
          byModel.map((r) => [
            fmtModel(r.model),
            fmtThink(r.thinking_level),
            numCell(r.runs || 0),
            tokCell(r.tokens_in),
            tokCell(r.tokens_out),
            tokCell(r.tokens_cached),
            cacheHitCell(r),
            tokCell(r.tokens_thinking),
          ])
        ),
        makeDetailTable(
          "By Thinking Level",
          [
            "Level",
            { text: "Runs", className: "num" },
            { text: "In", className: "num" },
            { text: "Out", className: "num" },
            { text: "Cached", className: "num" },
            { text: "Hit %", className: "num" },
            { text: "Think", className: "num" },
          ],
          byThinking.map((r) => [
            fmtThink(r.thinking_level),
            numCell(r.runs || 0),
            tokCell(r.tokens_in),
            tokCell(r.tokens_out),
            tokCell(r.tokens_cached),
            cacheHitCell(r),
            tokCell(r.tokens_thinking),
          ])
        ),
        makeDetailTable(
          "By CLI Runner",
          [
            "CLI",
            { text: "Runs", className: "num" },
            { text: "In", className: "num" },
            { text: "Out", className: "num" },
            { text: "Cached", className: "num" },
            { text: "Hit %", className: "num" },
            { text: "Think", className: "num" },
          ],
          byRunner.map((r) => [
            String(r.runner_id || "--").toUpperCase(),
            numCell(r.runs || 0),
            tokCell(r.tokens_in),
            tokCell(r.tokens_out),
            tokCell(r.tokens_cached),
            cacheHitCell(r),
            tokCell(r.tokens_thinking),
          ])
        ),
        makeDetailTable(
          "Recent Agent Runs",
          [
            "Updated",
            "CLI",
            "Model",
            "Level",
            "Pilot",
            { text: "Turns", className: "num" },
            { text: "In", className: "num" },
            { text: "Out", className: "num" },
            { text: "Cached", className: "num" },
            { text: "Hit %", className: "num" },
          ],
          recentRuns.slice(0, 15).map((r) => [
            fmtUtc(r.updated_at),
            String(r.runner_id || "--").toUpperCase(),
            fmtModel(r.model),
            fmtThink(r.thinking_level),
            r.character_name || "Fleet-wide",
            numCell(r.turns || 1),
            tokCell(r.tokens_in),
            tokCell(r.tokens_out),
            tokCell(r.tokens_cached),
            cacheHitCell(r),
          ])
        ),
      ])
    );
  }

  for (const ch of chars) {
    const cid = ch.character_id;
    const isOpen = state.expandedStats.has(cid);
    const toggleBtn = el("button", {
      class: "btn btn-ghost btn-xs",
      type: "button",
      text: isOpen ? "HIDE LOGS" : "SHOW LOGS",
      onclick: () => {
        if (state.expandedStats.has(cid)) state.expandedStats.delete(cid);
        else state.expandedStats.add(cid);
        renderStatistics();
      },
    });

    const charSyncTag =
      (ch.sync_samples_count || 0) > 0
        ? el("span", {
            class: `badge ${syncHzBadgeClass(ch.sync_avg_hz)} tech char-sync-tag`,
            title: `Avg ${fmtNum(ch.sync_avg_hz, 2)} Hz · Current ${fmtNum(ch.sync_hz_current, 2)} Hz · Avg RTT ${fmtNum(ch.sync_avg_rtt_ms, 1)} ms · ${ch.sync_requests_ok || 0} ok / ${ch.sync_requests_failed || 0} err`,
            text: fmtHz(ch.sync_avg_hz),
          })
        : null;

    const header = el("div", { class: "block-header" }, [
      el("div", {}, [
        el("div", { class: "char-name-row" }, [
          el("h3", { text: ch.character_name }),
          charSyncTag,
        ]),
        el("span", {
          class: "muted small tech",
          text: `ID ${cid} · Objectives ${ch.objectives_completed || 0}/${ch.objectives_total || 0} · Updated ${fmtUtc(ch.updated_at)}`,
        }),
      ]),
      toggleBtn,
    ]);

    const charSyncSub =
      (ch.sync_samples_count || 0) > 0
        ? [
            `now ${fmtHz(ch.sync_hz_current)}`,
            `${fmtNum(ch.sync_avg_rtt_ms, 1)}ms`,
            `${fmtHz(ch.sync_hz_min)}–${fmtHz(ch.sync_hz_max)}`,
            `${Number(ch.sync_requests_ok || 0).toLocaleString()} ok${(ch.sync_requests_failed || 0) > 0 ? ` / ${ch.sync_requests_failed} err` : ""}`,
          ].join(" · ")
        : "awaiting samples";

    const grid = el("div", { class: "stats-char-grid" }, [
      makeStatCell("Hours Played", `${fmtNum(ch.hours_played, 2)} h`),
      makeStatCell(
        "Sync Frequency",
        (ch.sync_samples_count || 0) > 0 ? fmtHz(ch.sync_avg_hz) : "--",
        charSyncSub
      ),
      makeStatCell(
        "Ships Lost",
        String(ch.ships_lost_count || 0),
        (ch.hours_played || 0) > 0
          ? `${fmtNum(ch.ships_lost_per_hour, 2)}/h · Death dmg: ${fmtNum(ch.total_death_damage, 0)}`
          : `Death dmg: ${fmtNum(ch.total_death_damage, 0)}`
      ),
      makeStatCell("NPCs Engaged", String(ch.npcs_engaged_count || 0), `${ch.npcs_destroyed_count || 0} kills · ${fmtNum(ch.npc_damage_dealt, 0)} dmg`),
      makeStatCell("Rocks Mined", String(ch.rocks_mined_count || 0), `${fmtNum(ch.volume_mined_m3, 1)} m³`),
      makeStatCell("Items Manufactured", fmtNum(ch.items_manufactured_count, 0), `${ch.manufacturing_runs_count || 0} runs`),
      makeStatCell("Assemblies Built", String(ch.assemblies_built_count || 0)),
      makeStatCell("Players Encountered", String(ch.players_encountered_count || 0)),
      makeStatCell("Systems Visited", String(ch.systems_visited_count || 0)),
      makeStatCell("Systems Seen", String(ch.systems_seen_count || 0)),
      makeStatCell("Orbitals Seen", String(ch.orbitals_seen_count || 0)),
      makeStatCell("Jumps / Fuel", `${ch.jumps_completed_count || 0} jumps`, `${fmtNum(ch.fuel_consumed, 1)} fuel`),
      makeStatCell("Distance Travelled", `${fmtNum((ch.distance_travelled_m || 0) / 1000, 1)} km`),
      makeStatCell(
        "AI Tokens",
        `${fmtTokens(ch.tokens_in)} / ${fmtTokens(ch.tokens_out)}`,
        `in / out · ${fmtTokens(ch.tokens_cached)} cached (${fmtCacheHitRate(ch.tokens_in, ch.tokens_cached, ch.cache_hit_rate)} hit)`
      ),
    ]);

    const card = el("div", { class: "surface-block stats-char-card" }, [header, grid]);

    if (isOpen) {
      const details = el("div", { class: "stats-details-grid" }, [
        makeDetailTable(
          "Ship Losses",
          ["When (UTC)", "Ship", "System", "Cause", "Damage Dealt", "Attacker"],
          (ch.ship_losses || []).map((r) => [
            fmtUtc(r.occurred_at),
            `${r.ship_name || "--"} (${r.ship_type || "--"})`,
            r.solar_system_name || r.solar_system_id || "--",
            r.cause || "--",
            fmtNum(r.damage_dealt, 0),
            r.attacker_name || "--",
          ])
        ),
        makeDetailTable(
          "NPC Engagements",
          ["Last Seen", "NPC Type", "System", "Damage Dealt", "Outcome"],
          (ch.npc_engagements || []).map((r) => [
            fmtUtc(r.last_seen_at),
            r.npc_type || "--",
            r.solar_system_name || r.solar_system_id || "--",
            fmtNum(r.damage_dealt, 0),
            r.outcome || "engaged",
          ])
        ),
        makeDetailTable(
          "Rocks Mined",
          ["When (UTC)", "Rock / Ore", "Quantity", "Volume (m³)", "System"],
          (ch.mining_logs || []).map((r) => [
            fmtUtc(r.occurred_at),
            r.rock_type && r.rock_type !== r.ore_type ? `${r.rock_type} → ${r.ore_type}` : r.ore_type,
            fmtNum(r.quantity, 1),
            fmtNum(r.volume_m3, 2),
            r.solar_system_name || r.solar_system_id || "--",
          ])
        ),
        makeDetailTable(
          "Items Manufactured",
          ["When (UTC)", "Item", "Quantity", "Runs", "Facility"],
          (ch.manufacturing_logs || []).map((r) => [
            fmtUtc(r.occurred_at),
            r.item_name || "--",
            fmtNum(r.quantity, 1),
            String(r.runs || 1),
            r.facility_name || "--",
          ])
        ),
        makeDetailTable(
          "Assemblies Built",
          ["Built (UTC)", "Name", "Type", "System"],
          (ch.assemblies_built || []).map((r) => [
            fmtUtc(r.built_at),
            r.structure_name || "--",
            r.type_name || "--",
            r.solar_system_name || r.solar_system_id || "--",
          ])
        ),
        makeDetailTable(
          "Players Encountered",
          ["Last Seen", "Pilot", "Ship", "System", "Outcome"],
          (ch.player_encounters || []).map((r) => [
            fmtUtc(r.last_seen_at),
            r.other_pilot_name || "--",
            r.other_ship_type || "--",
            r.solar_system_name || r.solar_system_id || "--",
            r.outcome || "observed",
          ])
        ),
        makeDetailTable(
          "Token Usage",
          ["Updated (UTC)", "CLI", "Model", "Thinking", "Turns", "In", "Out", "Cached", { text: "Hit %", className: "num" }],
          (ch.token_usage_logs || []).map((r) => [
            fmtUtc(r.updated_at),
            String(r.runner_id || "--").toUpperCase(),
            fmtModel(r.model),
            fmtThink(r.thinking_level),
            String(r.turns || 1),
            Number(r.tokens_in || 0).toLocaleString(),
            Number(r.tokens_out || 0).toLocaleString(),
            Number(r.tokens_cached || 0).toLocaleString(),
            cacheHitCell(r),
          ])
        ),
        makeDetailTable(
          "Sync Frequency (1m Buckets)",
          [
            "Bucket (UTC)",
            "Transport",
            { text: "Avg Hz", className: "num" },
            { text: "RTT (ms)", className: "num" },
            { text: "Min–Max", className: "num" },
            { text: "OK", className: "num" },
            { text: "Err", className: "num" },
          ],
          (ch.sync_history || []).map((r) => [
            fmtUtc(r.bucket_at),
            String(r.transport || "mcp").toUpperCase(),
            { text: fmtHz(r.avg_hz), className: "num tech" },
            { text: fmtNum(r.avg_rtt_ms, 1), className: "num tech" },
            { text: `${fmtHz(r.min_hz)}–${fmtHz(r.max_hz)}`, className: "num tech" },
            numCell(r.requests_ok || 0),
            numCell(r.requests_failed || 0),
          ])
        ),
      ]);
      card.appendChild(details);
    }

    listEl.appendChild(card);
  }
}

async function loadMemories() {
  const q = document.getElementById("memSearch").value.trim();
  const category = document.getElementById("memFilterCategory").value;
  const params = new URLSearchParams();
  if (q) params.set("q", q);
  if (category && category !== "all") params.set("category", category);

  try {
    const data = await fetchJSON(`/api/memories?${params.toString()}`);
    state.memories = data.memories || [];
    renderMemories();
  } catch (err) {
    console.error("Failed to load memories:", err);
  }
}

const DEFAULT_REPO_URL = "https://github.com/frontier-reapers/ghost-reaper";
const DEFAULT_RELEASES_URL = "https://github.com/frontier-reapers/ghost-reaper/releases";

function safeGithubUrl(raw, fallback = DEFAULT_RELEASES_URL) {
  const s = String(raw || "").trim();
  if (s.startsWith("https://github.com/")) return s;
  return fallback;
}

function renderUpdateStatus(upd) {
  const ov = state.overview || {};
  const info = upd || ov.update || {};
  const curVer = String(info.current_version || ov.version || "dev");
  const repoUrl = safeGithubUrl(info.repo_url || ov.repo_url, DEFAULT_REPO_URL);
  const relUrl = safeGithubUrl(info.release_url, DEFAULT_RELEASES_URL);

  const verEl = document.getElementById("appVersion");
  if (verEl) {
    verEl.textContent = curVer;
    verEl.title = info.checked_at
      ? `Version ${curVer} · Last update check: ${fmtUtc(info.checked_at)}`
      : `Ghost Reaper ${curVer}`;
  }

  const repoLinkEl = document.getElementById("repoLink");
  if (repoLinkEl) repoLinkEl.setAttribute("href", repoUrl);
  const sidebarRepoEl = document.getElementById("sidebarRepoLink");
  if (sidebarRepoEl) sidebarRepoEl.setAttribute("href", repoUrl);

  const sideVerEl = document.getElementById("sidebarVersionMeta");
  const checkBtn = document.getElementById("checkUpdatesBtn");
  if (sideVerEl) {
    if (info.enabled === false) {
      sideVerEl.textContent = `${curVer} · checks off`;
    } else if (info.update_available && info.latest_version) {
      sideVerEl.textContent = `${curVer} → ${info.latest_version}`;
    } else if (info.latest_version) {
      sideVerEl.textContent = `${curVer} (latest ${info.latest_version})`;
    } else {
      sideVerEl.textContent = `${curVer} · every ${info.interval_hours || 4}h`;
    }
  }
  if (checkBtn) {
    checkBtn.disabled = info.enabled === false;
  }

  const badgeEl = document.getElementById("updateBadge");
  const bannerEl = document.getElementById("updateBanner");
  const hasUpdate = Boolean(info.update_available && info.latest_version);

  if (badgeEl) {
    if (hasUpdate) {
      badgeEl.textContent = `UPDATE ${info.latest_version}`;
      badgeEl.setAttribute("href", relUrl);
      badgeEl.title = `New release ${info.latest_version} available on GitHub`;
      badgeEl.classList.remove("hidden");
    } else {
      badgeEl.classList.add("hidden");
    }
  }

  if (bannerEl) {
    if (hasUpdate && state.dismissedUpdateVersion !== info.latest_version) {
      bannerEl.textContent = "";
      bannerEl.appendChild(
        el("span", {
          text: `NEW RELEASE AVAILABLE: ${info.latest_version} (running ${curVer})`,
        })
      );
      bannerEl.appendChild(
        el("div", { class: "banner-actions" }, [
          el("a", {
            class: "btn btn-xs btn-primary",
            href: relUrl,
            target: "_blank",
            rel: "noopener noreferrer",
            text: "VIEW RELEASE ↗",
          }),
          el("button", {
            class: "btn btn-xs btn-ghost",
            type: "button",
            text: "DISMISS",
            onclick: () => {
              state.dismissedUpdateVersion = info.latest_version;
              bannerEl.classList.add("hidden");
            },
          }),
        ])
      );
      bannerEl.classList.remove("hidden");
    } else {
      bannerEl.classList.add("hidden");
    }
  }
}

function renderOverview() {
  const ov = state.overview;
  if (!ov) return;

  const counts = ov.counts || {};
  const connected = counts.characters_connected || 0;
  const totalChars = counts.characters_total || 0;
  const systems = counts.systems_known || 0;
  const structures = counts.structures_known || 0;
  const memories = counts.memories_total || 0;
  const events = counts.events_total || 0;

  document.getElementById("kpiCharacters").textContent = `${connected} / ${totalChars}`;
  document.getElementById("kpiSystems").textContent = String(systems);
  document.getElementById("kpiStructures").textContent = String(structures);
  document.getElementById("kpiMemories").textContent = String(memories);
  document.getElementById("kpiEvents").textContent = String(events);

  document.getElementById("navCountCharacters").textContent = `${connected}/${totalChars}`;
  document.getElementById("navCountMemories").textContent = String(memories);
  const intelTotal =
    systems +
    (counts.orbitals_known || 0) +
    (counts.resources_known || 0) +
    (counts.npcs_known || 0) +
    (counts.rifts_total || 0) +
    structures;
  document.getElementById("navCountIntel").textContent = String(intelTotal);
  document.getElementById("navCountEvents").textContent = String(events);

  document.getElementById("dbPathLabel").textContent = ov.db_path || "";
  document.getElementById("sidebarDbPath").textContent = ov.db_path || "data/memory.db";

  const pidEl = document.getElementById("serverPid");
  if (ov.server_pid) {
    if (pidEl) pidEl.textContent = `PID ${ov.server_pid}`;
    document.title = `Ghost Reaper (PID ${ov.server_pid}) — Fleet Telemetry & Shared Memory`;
  } else {
    if (pidEl) pidEl.textContent = "PID --";
  }

  const collector = ov.collector || {};
  document.getElementById("lastPoll").textContent = `LAST POLL: ${fmtUtc(collector.last_poll_at)}`;

  const banner = document.getElementById("collectorErrorBanner");
  banner.textContent = "";
  const appendRearmButton = (label) => {
    const actions = document.createElement("div");
    actions.className = "banner-actions";
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "btn btn-primary btn-xs";
    btn.textContent = label;
    btn.addEventListener("click", async () => {
      btn.disabled = true;
      btn.textContent = "RE-ARMING...";
      try {
        await fetchJSON("/api/collector/rearm", { method: "POST" });
        await loadOverview();
        showToast("COLLECTOR RE-ARMED");
      } catch (err) {
        showToast(`RE-ARM FAILED: ${err.message}`);
      } finally {
        btn.disabled = false;
        btn.textContent = label;
      }
    });
    actions.appendChild(btn);
    banner.appendChild(actions);
  };

  if (collector.circuit_open) {
    const msgSpan = document.createElement("span");
    const fails = collector.consecutive_failures || collector.max_failures || 5;
    const errText = collector.circuit_error || collector.last_error || "GhostProtocol CLI unavailable";
    msgSpan.textContent = `COLLECTOR PAUSED (CIRCUIT BREAKER OPEN after ${fails} failures): ${errText}`;
    banner.appendChild(msgSpan);
    appendRearmButton("RE-ARM COLLECTOR");
    banner.classList.remove("hidden");
  } else if (collector.last_error) {
    const msgSpan = document.createElement("span");
    if ((collector.backoff_seconds || 0) > 0 && (collector.consecutive_failures || 0) > 0) {
      msgSpan.textContent = `COLLECTOR WARNING (retrying in ${collector.backoff_seconds}s, failure ${collector.consecutive_failures}/${collector.max_failures || 5}): ${collector.last_error}`;
    } else {
      msgSpan.textContent = `COLLECTOR WARNING: ${collector.last_error}`;
    }
    banner.appendChild(msgSpan);
    banner.classList.remove("hidden");
  } else if ((collector.event_streams_tripped || 0) > 0) {
    const msgSpan = document.createElement("span");
    msgSpan.textContent = `COLLECTOR NOTICE: Live event stream paused after repeated crashes (${collector.event_streams_tripped} character(s)) — polling continues.`;
    banner.appendChild(msgSpan);
    appendRearmButton("RE-ARM");
    banner.classList.remove("hidden");
  } else {
    banner.classList.add("hidden");
  }

  renderUpdateStatus(ov.update);
  renderFleetAlerts(ov.alerts || {}, ov.alerts_summary || {});
  renderCharacters(ov.characters || [], ov.pairings || []);
  renderEvents(ov.events || []);
  syncAgentCharacterOptions(ov.characters || []);
  syncObjectiveCharacterDatalist(ov.characters || []);
  if (typeof syncRadarCharacters === "function") {
    syncRadarCharacters(ov.characters || []);
  }
}

const ALERT_SVG_PATHS = {
  heat: "M8 1.2C8 1.2 11.8 4.4 11.8 7.8C11.8 10.6 9.9 12.8 8 12.8C6.1 12.8 4.2 10.6 4.2 7.8C4.2 6.2 5.1 4.6 5.9 3.7C5.9 5 6.8 5.6 7.4 5.6C6.9 4 8 1.2 8 1.2ZM8 7.5C7 8.4 6.6 9.3 6.8 10.4C7 11.2 7.5 11.6 8 11.6C8.6 11.6 9.2 11 9.2 10C9.2 9 8.6 8.1 8 7.5Z",
  strain: "M8 2A6 6 0 1 1 2.7 5.1L4.1 5.9A4.4 4.4 0 1 0 8 3.6V5.5L5.2 3L8 0.5V2ZM8 6.4A1.6 1.6 0 1 1 6.4 8A1.6 1.6 0 0 1 8 6.4Z",
  corruption: "M8 2.2A2.4 2.4 0 0 1 10.2 5.4L8.8 6.2A0.9 0.9 0 0 0 7.2 6.2L5.8 5.4A2.4 2.4 0 0 1 8 2.2ZM3.1 10.8A2.4 2.4 0 0 1 5.1 7.2L6.5 8A0.9 0.9 0 0 0 7.3 9.4V11A2.4 2.4 0 0 1 3.1 10.8ZM12.9 10.8A2.4 2.4 0 0 1 8.7 11V9.4A0.9 0.9 0 0 0 9.5 8L10.9 7.2A2.4 2.4 0 0 1 12.9 10.8Z",
  combat: "M7.2 1.2H8.8V3.4A4.6 4.6 0 0 1 12.6 7.2H14.8V8.8H12.6A4.6 4.6 0 0 1 8.8 12.6V14.8H7.2V12.6A4.6 4.6 0 0 1 3.4 8.8H1.2V7.2H3.4A4.6 4.6 0 0 1 7.2 3.4V1.2ZM8 5A3 3 0 1 0 11 8A3 3 0 0 0 8 5ZM8 6.8A1.2 1.2 0 1 1 6.8 8A1.2 1.2 0 0 1 8 6.8Z",
  fuel: "M8 1.5C8 1.5 12.5 6.4 12.5 9.8A4.5 4.5 0 0 1 3.5 9.8C3.5 6.4 8 1.5 8 1.5ZM6.4 9.8A1.6 1.6 0 0 0 8 11.4V10.1A0.8 0.8 0 0 1 7.2 9.3H6.4V9.8Z",
  overload: "M8 1.8L14.4 13.2H1.6L8 1.8ZM7.2 6V9.6H8.8V6H7.2ZM7.2 10.8V12.2H8.8V10.8H7.2Z",
  skull: "M8 1.8A4.8 4.8 0 0 1 12.8 6.6C12.8 8.4 11.9 9.7 11 10.4V12.6H5V10.4C4.1 9.7 3.2 8.4 3.2 6.6A4.8 4.8 0 0 1 8 1.8ZM6.2 6.8A1 1 0 1 0 7.2 7.8A1 1 0 0 0 6.2 6.8ZM9.8 6.8A1 1 0 1 0 10.8 7.8A1 1 0 0 0 9.8 6.8ZM6 13.4H10V14.6H6V13.4Z",
  client_hung: "M8 1.6A6.4 6.4 0 1 1 1.6 8A6.4 6.4 0 0 1 8 1.6ZM7.2 4.2V8.4L10.4 10.2L11.2 8.9L8.8 7.5V4.2H7.2Z",
};

function makeAlertIconSvg(hazard, doc = document) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = doc.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  const path = doc.createElementNS(ns, "path");
  path.setAttribute("fill", "currentColor");
  path.setAttribute("d", ALERT_SVG_PATHS[hazard] || ALERT_SVG_PATHS.overload);
  svg.appendChild(path);
  return svg;
}

function makePipIconSvg(doc = document) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = doc.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 12 12");
  svg.setAttribute("width", "11");
  svg.setAttribute("height", "11");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  const outer = doc.createElementNS(ns, "rect");
  outer.setAttribute("x", "1");
  outer.setAttribute("y", "1.5");
  outer.setAttribute("width", "10");
  outer.setAttribute("height", "9");
  outer.setAttribute("fill", "none");
  outer.setAttribute("stroke", "currentColor");
  outer.setAttribute("stroke-width", "1.2");
  const inner = doc.createElementNS(ns, "rect");
  inner.setAttribute("x", "5.5");
  inner.setAttribute("y", "5.5");
  inner.setAttribute("width", "4.5");
  inner.setAttribute("height", "3.8");
  inner.setAttribute("fill", "currentColor");
  svg.appendChild(outer);
  svg.appendChild(inner);
  return svg;
}

function playAlertChime(tier) {
  if (state.alertAudioMuted) return;
  try {
    const AudioCtx = window.AudioContext || window.webkitAudioContext;
    if (!AudioCtx) return;
    const ctx = new AudioCtx();
    const now = ctx.currentTime;
    const freqs = tier === "black" ? [880, 660, 990] : [740, 580];
    freqs.forEach((f, idx) => {
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "triangle";
      osc.frequency.setValueAtTime(f, now + idx * 0.13);
      gain.gain.setValueAtTime(0.08, now + idx * 0.13);
      gain.gain.exponentialRampToValueAtTime(0.001, now + idx * 0.13 + 0.11);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(now + idx * 0.13);
      osc.stop(now + idx * 0.13 + 0.12);
    });
    setTimeout(() => ctx.close().catch(() => {}), 700);
  } catch {
    // Ignore autoplay / audio context restrictions.
  }
}

function maybeNotifyNewAlerts(alertsMap) {
  const currentKeys = new Set();
  let highestNewTier = "";
  const rank = (t) => (t === "black" ? 3 : t === "red" ? 2 : t === "yellow" ? 1 : 0);
  const newSummaries = [];

  for (const [cid, st] of Object.entries(alertsMap || {})) {
    for (const al of (st && st.alerts) || []) {
      if (al.acked) continue;
      const key = `${cid}:${al.hazard}:${al.tier}`;
      currentKeys.add(key);
      if (state.hasLoadedAlertsOnce && !state.seenAlertKeys.has(key) && rank(al.tier) >= 2) {
        if (rank(al.tier) > rank(highestNewTier)) highestNewTier = al.tier;
        newSummaries.push(`${st.character_name || cid}: ${al.title}`);
      }
    }
  }
  state.seenAlertKeys = currentKeys;
  state.hasLoadedAlertsOnce = true;

  if (highestNewTier) {
    playAlertChime(highestNewTier);
    if (!state.alertAudioMuted && typeof Notification === "function" && Notification.permission === "granted") {
      try {
        new Notification(`Ghost Reaper ${highestNewTier.toUpperCase()} ALERT`, {
          body: newSummaries.slice(0, 3).join(" | "),
        });
      } catch {
        // Ignore notification errors.
      }
    }
  }
}

function updateAlertMuteButton() {
  const btn = document.getElementById("alertMuteBtn");
  if (!btn) return;
  btn.textContent = state.alertAudioMuted ? "ALERT AUDIO: MUTED" : "ALERT AUDIO: ON";
  btn.classList.toggle("badge-warn", state.alertAudioMuted);
}

async function ackOrReleaseAlert(charId, hazard, currentlyAcked) {
  try {
    const endpoint = currentlyAcked ? "release" : "ack";
    const body = currentlyAcked
      ? { hazard }
      : { hazard, ttl_seconds: 180, by: "operator", note: "Acknowledged in dashboard" };
    await fetchJSON(`/api/characters/${encodeURIComponent(charId)}/alerts/${endpoint}`, {
      method: "POST",
      body: JSON.stringify(body),
    });
    showToast(`${currentlyAcked ? "RELEASED" : "ACKED"} ${hazard.toUpperCase()} ALERT`);
    await loadOverview();
  } catch (err) {
    showToast(`ALERT ACTION FAILED: ${err.message}`);
  }
}

async function toggleCharacterAutoSteer(charId, nextEnabled) {
  try {
    await fetchJSON(`/api/characters/${encodeURIComponent(charId)}/alerts/settings`, {
      method: "PUT",
      body: JSON.stringify({ auto_steer: nextEnabled }),
    });
    showToast(`AUTO-STEER ${nextEnabled ? "ENABLED" : "PAUSED"}`);
    await loadOverview();
  } catch (err) {
    showToast(`AUTO-STEER UPDATE FAILED: ${err.message}`);
  }
}

function renderFleetAlerts(alertsMap, summary) {
  maybeNotifyNewAlerts(alertsMap);
  updateAlertMuteButton();

  const pill = document.getElementById("fleetAlertPill");
  const banner = document.getElementById("fleetAlertBanner");
  const total = Number(summary.total_alerts || 0);
  const highest = String(summary.highest_tier || "");

  if (pill) {
    if (total > 0 && highest) {
      pill.className = `alert-pill alert-${highest}`;
      pill.textContent = "";
      pill.appendChild(makeAlertIconSvg(highest === "black" ? "skull" : highest === "red" ? "combat" : "heat"));
      const unacked = Number(summary.unacked_alerts || 0);
      pill.appendChild(
        document.createTextNode(
          `${highest.toUpperCase()} ALERT · ${total}${unacked < total ? ` (${unacked} UNACKED)` : ""}`
        )
      );
      pill.onclick = () => switchTab("characters");
    } else {
      pill.className = "alert-pill hidden";
      pill.textContent = "";
    }
  }

  if (banner) {
    const urgent = [];
    for (const [cid, st] of Object.entries(alertsMap || {})) {
      for (const al of (st && st.alerts) || []) {
        if (al.tier === "red" || al.tier === "black") {
          urgent.push({ cid, cname: st.character_name || cid, al });
        }
      }
    }
    urgent.sort((a, b) => (a.al.tier === b.al.tier ? 0 : a.al.tier === "black" ? -1 : 1));

    if (urgent.length > 0) {
      const topTier = urgent[0].al.tier;
      banner.className = `banner banner-alert alert-${topTier}`;
      banner.textContent = "";
      const itemsWrap = el("div", { class: "banner-alert-items" }, [
        el("strong", { text: `${topTier.toUpperCase()} FLEET ALERT:` }),
        ...urgent.slice(0, 5).map(({ cid, cname, al }) =>
          el(
            "button",
            {
              class: `alert-chip alert-${al.tier}${al.acked ? " alert-acked" : ""}`,
              type: "button",
              title: `${cname} — ${al.title}: ${al.detail}${al.skill ? ` (Skill: ${al.skill})` : ""}`,
              onclick: () => {
                switchTab("characters");
                const card = document.querySelector(`[data-alert-char="${CSS.escape(String(cid))}"]`);
                if (card) card.scrollIntoView({ behavior: "smooth", block: "center" });
              },
            },
            [
              makeAlertIconSvg(al.hazard),
              el("span", { text: `${cname}: ${al.hazard.toUpperCase()}` }),
              al.acked ? el("span", { class: "alert-chip-ack", text: "ACK" }) : null,
            ]
          )
        ),
      ]);
      banner.appendChild(itemsWrap);
      if (urgent.length > 5) {
        banner.appendChild(el("span", { class: "tech small", text: `+${urgent.length - 5} more` }));
      }
    } else {
      banner.className = "banner banner-alert hidden";
      banner.textContent = "";
    }
  }
}

const DEFAULT_REQUIRED_PAIR_SCOPES = [
  "observe",
  "nav",
  "cargo",
  "player",
  "ship",
  "combat",
  "fleet",
  "industry",
  "build",
  "character",
  "social",
  "ui",
  "wallet",
];

function getRequiredPairScopes() {
  const fromServer = state.overview && state.overview.required_pair_scopes;
  if (Array.isArray(fromServer) && fromServer.length > 0) {
    const normalized = fromServer
      .map((s) => String(s || "").trim().toLowerCase())
      .filter(Boolean);
    if (normalized.length > 0) return normalized;
  }
  return DEFAULT_REQUIRED_PAIR_SCOPES;
}

function getMissingPairScopes(pairing) {
  const granted = new Set(
    String((pairing && pairing.scopes) || "")
      .split(",")
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean)
  );
  return getRequiredPairScopes().filter((s) => !granted.has(s));
}

async function requestCharacterPairing(ch, includeWallet = true) {
  try {
    const requiredScopes = getRequiredPairScopes();
    const scopes = (
      includeWallet ? requiredScopes : requiredScopes.filter((s) => s !== "wallet")
    ).join(",");
    await fetchJSON("/api/pair", {
      method: "POST",
      body: JSON.stringify({
        character_id: ch.character_id,
        character_name: ch.character_name,
        scopes,
      }),
    });
    showToast(`PAIRING ${ch.character_name}: REVIEW SCOPES (INCL. WALLET) & CLICK ALLOW IN EVE FRONTIER`);
    await loadOverview();
  } catch (err) {
    showToast(`PAIRING FAILED: ${err.message}`);
  }
}

async function disconnectCharacterPairing(ch) {
  try {
    await fetchJSON("/api/unpair", {
      method: "POST",
      body: JSON.stringify({
        character_id: ch.character_id,
        character_name: ch.character_name,
      }),
    });
    showToast(`DISCONNECTED ${ch.character_name} IN GHOST REAPER (REVOKE IN EVE FRONTIER SETTINGS IF DESIRED)`);
    await loadOverview();
  } catch (err) {
    showToast(`DISCONNECT FAILED: ${err.message}`);
  }
}

function parsePairingError(pairing) {
  if (!pairing || !pairing.last_error) return null;
  const raw = String(pairing.last_error).trim();
  let parsed = null;
  try {
    parsed = JSON.parse(raw);
  } catch {
    parsed = null;
  }

  if (parsed && typeof parsed === "object") {
    const detail = parsed.data && parsed.data.detail ? parsed.data.detail : {};
    if (detail.reason === "cooling_down" && typeof detail.seconds_left === "number") {
      const updatedMs = pairing.updated_at ? Date.parse(pairing.updated_at) : Date.now();
      const baseMs = Number.isNaN(updatedMs) ? Date.now() : updatedMs;
      const expiresAtMs = baseMs + detail.seconds_left * 1000;
      const remainingSec = Math.max(0, Math.ceil((expiresAtMs - Date.now()) / 1000));
      return {
        isCooldown: true,
        remainingSec,
        expiresAtMs,
        friendlyMessage:
          remainingSec > 0
            ? `Pairing cooldown active (${fmtCountdown(remainingSec)} remaining). Wait for the timer, or click "Copy setup prompt" / "INITIATE PROTOCOL" in EVE Frontier to clear it immediately.`
            : "Pairing cooldown finished — ready to pair.",
      };
    }
    if (parsed.message) {
      return {
        isCooldown: false,
        remainingSec: 0,
        friendlyMessage: String(parsed.message),
      };
    }
  }
  return {
    isCooldown: false,
    remainingSec: 0,
    friendlyMessage: raw,
  };
}

function fmtCountdown(sec) {
  const s = Math.max(0, Math.floor(sec));
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return m > 0 ? `${m}m ${String(rem).padStart(2, "0")}s` : `${rem}s`;
}

function compareCharacterIds(a, b) {
  const sa = String(a ?? "").trim();
  const sb = String(b ?? "").trim();
  if (/^\d+$/.test(sa) && /^\d+$/.test(sb)) {
    const na = BigInt(sa);
    const nb = BigInt(sb);
    return na < nb ? -1 : na > nb ? 1 : 0;
  }
  return sa.localeCompare(sb, undefined, { numeric: true });
}

function getActiveCastLabel(castObj, warpPhase) {
  if (castObj && typeof castObj === "object") {
    if (castObj.charging === true) return "CAST: CHARGING";
    if (castObj.plotted === true) return "CAST: PLOTTED";
    if (castObj.static && castObj.static.field) {
      return castObj.static.inside ? "CAST: SLINGSHOT (IN FIELD)" : "CAST: SLINGSHOT";
    }
    const ph = castObj.phase;
    if (ph && ph.name && Number(ph.left_s || 0) > 0) {
      return `CAST: ${String(ph.name).toUpperCase()}`;
    }
  }
  if (warpPhase) {
    return `WARP: ${String(warpPhase).toUpperCase()}`;
  }
  return null;
}

function fmtDurationMins(mins) {
  const m = Number(mins);
  if (!Number.isFinite(m) || m <= 0) return "";
  if (m >= 120) return `${(m / 60).toFixed(1)}h`;
  return `${Math.round(m)}m`;
}

function fmtRelativeTime(iso) {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  const sec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (sec < 10) return "just now";
  if (sec < 60) return `${sec}s ago`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m ago`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h ago`;
  return `${Math.floor(hr / 24)}d ago`;
}

function findCharacterRuns(charName) {
  const cname = String(charName || "").trim().toLowerCase();
  if (!cname || !Array.isArray(state.runs)) {
    return { activeRun: null, decisionRun: null };
  }
  let activeRun = null;
  let decisionRun = null;
  for (const r of state.runs) {
    if (!r || !r.character_name) continue;
    if (String(r.character_name).trim().toLowerCase() !== cname) continue;
    if (!activeRun && r.status === "running") {
      activeRun = r;
    }
    if (!decisionRun && r.status !== "running" && r.pending_decision && r.pending_decision.question) {
      decisionRun = r;
    }
  }
  return { activeRun, decisionRun };
}

function findCharacterObjectives(ch, live) {
  const cname = String(ch.character_name || "").trim().toLowerCase();
  const dbObjs = Array.isArray(state.objectives) ? state.objectives : [];
  let inProgressObj = null;
  let queuedObj = null;

  for (const o of dbObjs) {
    if (!o) continue;
    if (o.status !== "in_progress" && o.status !== "active") continue;
    const isCharMatch =
      o.scope === "character" && String(o.character_name || "").trim().toLowerCase() === cname;
    const isFleetClaimed =
      o.scope === "fleet" &&
      o.status === "in_progress" &&
      cname &&
      String(o.notes || "").toLowerCase().includes(cname);
    if (!isCharMatch && !isFleetClaimed) continue;

    if (o.status === "in_progress" && !inProgressObj) {
      inProgressObj = o;
    } else if (o.status === "active" && !queuedObj) {
      queuedObj = o;
    }
  }

  if (!queuedObj) {
    for (const o of dbObjs) {
      if (o && o.scope === "fleet" && (o.status === "active" || o.status === "in_progress")) {
        queuedObj = o;
        break;
      }
    }
  }

  const rawInGame = (live.objectives && live.objectives.objectives) || [];
  let inGameObj = null;
  for (const o of rawInGame) {
    if (o && !o.completed) {
      inGameObj = o;
      break;
    }
  }
  return { inProgressObj, queuedObj, inGameObj };
}

function describeTelemetryAction(
  ch,
  live,
  ship,
  modules,
  shipPowered,
  warpPhase,
  flightMode,
  castLabel,
  isDocked,
  isDocking,
  respawnState
) {
  const sysName = ch.solar_system_name || "current system";
  if (respawnState && respawnState !== "none") {
    return { kind: "respawn", text: `Respawning (${respawnState})` };
  }

  const activeMods = Array.isArray(modules)
    ? modules.filter((m) => {
        if (!m || m.active !== true) return false;
        const tn = String(m.type_name || "").toLowerCase();
        return !tn.includes("headlight") && !tn.includes("mass displacement shield");
      })
    : [];

  const shipsNearby = (live.ships && live.ships.ships) || [];
  const hostile = shipsNearby.find(
    (s) => s && (s.attacking_me || s.targeting_me || s.hostile || s.npc || s.is_npc)
  );

  for (const m of activeMods) {
    const tn = String(m.type_name || "").toLowerCase();
    if (
      tn.includes("turret") ||
      tn.includes("railgun") ||
      tn.includes("needle") ||
      tn.includes("blaster") ||
      tn.includes("weapon") ||
      tn.includes("cannon") ||
      tn.includes("beam")
    ) {
      const targetName = hostile ? hostile.name || hostile.type_name || "hostile" : "";
      return {
        kind: "combat",
        text: targetName ? `Engaging ${targetName}` : `In combat in ${sysName}`,
      };
    }
  }

  for (const m of activeMods) {
    const tn = String(m.type_name || "").toLowerCase();
    if (
      tn.includes("cutting laser") ||
      tn.includes("mining") ||
      tn.includes("extractor") ||
      tn.includes("harvester") ||
      tn.includes("scoop")
    ) {
      if (tn.includes("extractor") || tn.includes("crude")) {
        return { kind: "mining", text: "Extracting Crude Matter" };
      }
      return { kind: "mining", text: "Mining" };
    }
  }

  const indModules = (live.industry && live.industry.modules) || [];
  for (const m of indModules) {
    if (!m || !m.job) continue;
    const jState = String(m.job.state || "").toLowerCase();
    if (["ready", "completed", "stopped", "cancelled", "failed"].includes(jState)) continue;
    const item =
      m.job.output_name ||
      m.job.product_name ||
      m.job.recipe_name ||
      m.job.item_name ||
      m.job.name ||
      "";
    const fac = String(m.name || "").toLowerCase();
    let verb = "Processing";
    if (fac.includes("printer")) verb = "Printing";
    else if (fac.includes("processor") || fac.includes("refin")) verb = "Refining";
    else if (fac.includes("assembler") || fac.includes("builder")) verb = "Building";
    return {
      kind: "industry",
      text: item ? `${verb} ${item}` : `${verb} in ${m.name || "industry module"}`,
    };
  }

  if (castLabel || warpPhase) {
    const castObj = live.cast || {};
    const targetName =
      (castObj.target && (castObj.target.name || castObj.target.solar_system_name)) ||
      castObj.target_name ||
      "";
    if (castObj.charging === true) {
      return { kind: "cast", text: targetName ? `Charging Cast to ${targetName}` : "Charging Cast jump" };
    }
    if (castObj.plotted === true) {
      return { kind: "cast", text: targetName ? `Plotting Cast to ${targetName}` : "Plotting Cast trajectory" };
    }
    if (castObj.static && castObj.static.field) {
      return {
        kind: "cast",
        text: castObj.static.inside ? "Executing Slingshot cast" : "Approaching Slingshot field",
      };
    }
    if (warpPhase) {
      return { kind: "cast", text: `Warping in ${sysName}` };
    }
    return { kind: "cast", text: `Casting in ${sysName}` };
  }

  for (const m of activeMods) {
    const tn = String(m.type_name || "").toLowerCase();
    if (tn.includes("analyzer")) {
      return { kind: "scan", text: "Analyzing asteroid" };
    }
    if (tn.includes("scanner")) {
      return { kind: "scan", text: `Scanning ${sysName}` };
    }
    if (tn.includes("repair")) {
      return { kind: "repair", text: "Repairing hull" };
    }
    if (tn.includes("leap")) {
      return { kind: "transit", text: `Leaping across ${sysName}` };
    }
  }

  if (isDocking) {
    return { kind: "docking", text: `Docking in ${sysName}` };
  }

  const speed = Number(ship.speed || 0);
  const fMode = String(flightMode || "").toLowerCase();
  const isFlightAuto =
    ch.in_space &&
    shipPowered &&
    fMode &&
    !["stop", "stopped", "manual", "idle", "none"].includes(fMode);

  if ((ch.in_space && speed > 1) || isFlightAuto) {
    if (fMode === "orbit") {
      return { kind: "flight", text: `Orbiting in ${sysName} (${fmtNum(speed, 0)} m/s)` };
    }
    if (fMode === "approach" || fMode === "follow" || fMode === "fly_to") {
      return { kind: "flight", text: `Flying to target in ${sysName} (${fmtNum(speed, 0)} m/s)` };
    }
    return { kind: "flight", text: `In transit in ${sysName} (${fmtNum(speed, 0)} m/s)` };
  }

  if (activeMods.length > 0) {
    return { kind: "module", text: `Operating ${activeMods[0].type_name || "module"}` };
  }

  return null;
}

function summarizePromptSnippet(prompt) {
  const firstLine = String(prompt || "")
    .split(/\r?\n/)
    .map((l) => l.trim())
    .find(Boolean);
  if (!firstLine) return "";
  return firstLine.length > 120 ? `${firstLine.slice(0, 117)}...` : firstLine;
}

function combineActionAndGoal(actionText, goalText) {
  const act = String(actionText || "").trim();
  const goal = String(goalText || "").trim();
  if (!goal) return act;
  if (!act) return goal;
  if (goal.toLowerCase().includes(act.toLowerCase())) return goal;
  return `${act} — ${goal}`;
}

function resolveCharacterActivity(ch, ctx) {
  const {
    live,
    ship,
    modules,
    shipPowered,
    warpPhase,
    flightMode,
    castLabel,
    isDocked,
    isDocking,
    respawnState,
    viewName,
    isNotPaired,
    mdsActive,
  } = ctx;

  const sysName = ch.solar_system_name || ch.solar_system_id || "unknown space";
  const explicitStatus = String(ch.activity_status || "").trim().toLowerCase();
  const explicitText = String(ch.activity_text || "").trim();
  const explicitSource = String(ch.activity_source || "").trim().toLowerCase();
  const relUpdated = fmtRelativeTime(ch.activity_updated_at);

  if (!ch.connected) {
    return {
      state: "offline",
      label: "OFFLINE",
      text: "Offline",
      detail: explicitText
        ? `Last reported: ${explicitText}`
        : ch.solar_system_name
          ? `Last seen in ${ch.solar_system_name}`
          : "",
      sourceLabel: "",
      isActive: false,
    };
  }

  const { activeRun, decisionRun } = findCharacterRuns(ch.character_name);
  const { inProgressObj, queuedObj, inGameObj } = findCharacterObjectives(ch, live);
  const liveAction = describeTelemetryAction(
    ch,
    live,
    ship,
    modules,
    shipPowered,
    warpPhase,
    flightMode,
    castLabel,
    isDocked,
    isDocking,
    respawnState
  );

  if (decisionRun) {
    const q = String(decisionRun.pending_decision.question || "").trim();
    const truncatedQ = q.length > 140 ? `${q.slice(0, 137)}...` : q;
    const runnerLabel = decisionRun.runner_label || decisionRun.runner_id || "Agent";
    return {
      state: "waiting",
      label: "NEEDS INPUT",
      text: `Waiting for decision: ${truncatedQ}`,
      detail: explicitText || `Agent Runner (${runnerLabel}) paused for operator input`,
      sourceLabel: "AGENT RUNNER",
      isActive: true,
    };
  }

  if (explicitStatus === "working" && explicitText) {
    const srcTag = explicitSource === "operator" ? "OPERATOR" : "REPORTED";
    const sourceLabel = relUpdated ? `${srcTag} · ${relUpdated}` : srcTag;
    const detailParts = [];
    if (liveAction && !explicitText.toLowerCase().includes(liveAction.text.toLowerCase())) {
      detailParts.push(`Live: ${liveAction.text}`);
    }
    if (activeRun) {
      const rName = activeRun.runner_label || activeRun.runner_id || "Agent";
      detailParts.push(
        activeRun.current_activity ? `${rName}: ${activeRun.current_activity}` : `Agent: ${rName}`
      );
    }
    return {
      state: "working",
      label: "WORKING",
      text: explicitText,
      detail: detailParts.join(" · "),
      sourceLabel,
      isActive: true,
    };
  }

  if (explicitStatus === "idle" && !activeRun && !liveAction) {
    const srcTag = explicitSource === "operator" ? "OPERATOR" : "REPORTED";
    const sourceLabel = relUpdated ? `${srcTag} · ${relUpdated}` : srcTag;
    return {
      state: "idle",
      label: "IDLE",
      text: explicitText ? `Idle — ${explicitText}` : "Idle",
      detail: queuedObj ? `Next queued objective: ${queuedObj.title}` : "",
      sourceLabel,
      isActive: false,
    };
  }

  if (liveAction) {
    const goalText =
      (inProgressObj && inProgressObj.title) ||
      (activeRun && activeRun.current_activity) ||
      (activeRun && queuedObj && queuedObj.title) ||
      (inGameObj && (inGameObj.title || inGameObj.name)) ||
      "";
    const detailParts = [];
    if (activeRun) {
      const rName = activeRun.runner_label || activeRun.runner_id || "Agent";
      detailParts.push(`Agent: ${rName}`);
    }
    if (inProgressObj && inProgressObj.notes) {
      detailParts.push(inProgressObj.notes);
    }
    return {
      state: "working",
      label: "WORKING",
      text: combineActionAndGoal(liveAction.text, goalText),
      detail: detailParts.join(" · "),
      sourceLabel: activeRun ? "TELEMETRY + AGENT" : "TELEMETRY",
      isActive: true,
    };
  }

  if (activeRun) {
    const runnerLabel = activeRun.runner_label || activeRun.runner_id || "Agent";
    const runText =
      (activeRun.current_activity && String(activeRun.current_activity).trim()) ||
      (inProgressObj &&
        (inProgressObj.notes
          ? `${inProgressObj.title} — ${inProgressObj.notes}`
          : inProgressObj.title)) ||
      (queuedObj && `Working toward: ${queuedObj.title}`) ||
      (activeRun.prompt_name && String(activeRun.prompt_name).trim()) ||
      summarizePromptSnippet(activeRun.prompt) ||
      `Running ${runnerLabel} task`;
    return {
      state: "working",
      label: "WORKING",
      text: runText,
      detail: `Agent: ${runnerLabel}${ch.solar_system_name ? ` · ${ch.solar_system_name}` : ""}`,
      sourceLabel: "AGENT RUNNER",
      isActive: true,
    };
  }

  if (inProgressObj) {
    return {
      state: "working",
      label: "WORKING",
      text: inProgressObj.notes
        ? `${inProgressObj.title} — ${inProgressObj.notes}`
        : inProgressObj.title,
      detail: `Objective #${inProgressObj.id} · ${sysName}`,
      sourceLabel: "OBJECTIVE",
      isActive: true,
    };
  }

  let idleText = "Idle";
  if (viewName === "charsel") {
    idleText = "Idle — At character select";
  } else if (isNotPaired) {
    idleText = "Idle — Not paired with Ghost Reaper";
  } else if (ch.berthed) {
    idleText = `Idle — Berthed in ${sysName}`;
  } else if (isDocked) {
    idleText = `Idle — Docked in ${sysName}`;
  } else if (mdsActive) {
    idleText = `Idle — Shielded (MDS active) in ${sysName}`;
  } else if (ch.in_space && !shipPowered) {
    idleText = `Idle — Unpowered in ${sysName}`;
  } else if (ch.in_space) {
    idleText = `Idle — Holding position in ${sysName}`;
  }

  let nextDetail = "";
  if (queuedObj) {
    nextDetail = `Next queued objective: ${queuedObj.title}`;
  } else if (inGameObj && (inGameObj.title || inGameObj.name)) {
    nextDetail = `In-game objective: ${inGameObj.title || inGameObj.name}`;
  }

  return {
    state: "idle",
    label: "IDLE",
    text: idleText,
    detail: nextDetail,
    sourceLabel: "",
    isActive: false,
  };
}

function isCharacterActive(ch, live, ship, modules, shipPowered, warpPhase, flightMode, castLabel) {
  if (!ch.connected) return false;

  if (String(ch.activity_status || "").trim().toLowerCase() === "working" && String(ch.activity_text || "").trim() !== "") {
    return true;
  }

  const cname = String(ch.character_name || "").trim().toLowerCase();
  if (
    cname &&
    Array.isArray(state.runs) &&
    state.runs.some(
      (r) =>
        r &&
        r.status === "running" &&
        r.character_name &&
        String(r.character_name).trim().toLowerCase() === cname
    )
  ) {
    return true;
  }

  if (ch.in_space && Number(ship.speed) > 1) {
    return true;
  }

  if (castLabel || warpPhase) {
    return true;
  }

  if (
    ch.in_space &&
    shipPowered &&
    flightMode &&
    !["stop", "stopped", "manual", "idle", "none"].includes(flightMode.toLowerCase())
  ) {
    return true;
  }

  if (
    Array.isArray(modules) &&
    modules.some((m) => {
      if (!m || m.active !== true) return false;
      const tn = String(m.type_name || "").toLowerCase();
      return !tn.includes("headlight") && !tn.includes("mass displacement shield");
    })
  ) {
    return true;
  }

  const indModules = (live.industry && live.industry.modules) || [];
  if (
    Array.isArray(indModules) &&
    indModules.some(
      (m) =>
        m &&
        m.job &&
        !["ready", "completed", "stopped", "cancelled", "failed"].includes(
          String(m.job.state || "").toLowerCase()
        )
    )
  ) {
    return true;
  }

  return false;
}

function supportsDocumentPip() {
  return (
    typeof window !== "undefined" &&
    "documentPictureInPicture" in window &&
    typeof window.documentPictureInPicture.requestWindow === "function"
  );
}

function copyStylesToWindow(targetDoc) {
  const cssParts = [];
  for (const sheet of Array.from(document.styleSheets)) {
    try {
      const rules = sheet.cssRules;
      if (rules) {
        for (const rule of Array.from(rules)) {
          cssParts.push(rule.cssText);
        }
      }
    } catch {
      if (sheet.href) {
        const link = targetDoc.createElement("link");
        link.rel = "stylesheet";
        link.href = sheet.href;
        targetDoc.head.appendChild(link);
      }
    }
  }
  if (cssParts.length) {
    const style = targetDoc.createElement("style");
    style.textContent = cssParts.join("\n");
    targetDoc.head.appendChild(style);
  }
  const icon = document.querySelector('link[rel="icon"]');
  if (icon && icon.href) {
    const copyIcon = targetDoc.createElement("link");
    copyIcon.rel = "icon";
    if (icon.type) copyIcon.type = icon.type;
    copyIcon.href = icon.href;
    targetDoc.head.appendChild(copyIcon);
  }
}

function isPipOpen() {
  return !!(state.pip.win && !state.pip.win.closed);
}

function syncPipStreamIndicator() {
  if (!isPipOpen()) return;
  const dot = state.pip.win.document.querySelector(".pip-stream-dot");
  if (!dot) return;
  dot.className = `pip-stream-dot ${state.pip.streamState || "connecting"}`;
}

function syncPipButtons() {
  const open = isPipOpen();
  const modeNote = supportsDocumentPip()
    ? "always-on-top Picture-in-Picture window"
    : "pop-out window";

  const fleetBtn = document.getElementById("fleetPipBtn");
  if (fleetBtn) {
    const fleetActive = open && state.pip.mode === "all";
    fleetBtn.textContent = fleetActive ? "CLOSE PIP" : "POP OUT STATS";
    fleetBtn.className = fleetActive
      ? "btn btn-primary btn-xs"
      : "btn btn-ghost btn-xs";
    fleetBtn.title = fleetActive
      ? "Close the floating stats PiP window"
      : `Pop out live pilot stats in a ${modeNote}`;
  }

  for (const btn of document.querySelectorAll("[data-pip-char]")) {
    const cid = btn.getAttribute("data-pip-char");
    const active = open && state.pip.mode === "single" && String(state.pip.characterId) === String(cid);
    btn.classList.toggle("active", active);
    btn.title = active
      ? "Close this pilot's PiP window"
      : `Pop out this pilot's stats in a ${modeNote}`;
    btn.replaceChildren(
      makePipIconSvg(document),
      document.createTextNode(active ? "IN PIP" : "PIP")
    );
  }
}

function cleanupPipState() {
  state.pip.win = null;
  state.pip.isDocumentPip = false;
  syncPipButtons();
}

function closePipWindow() {
  const win = state.pip.win;
  if (win && !win.closed) {
    try {
      win.close();
    } catch {
      // Ignore close errors.
    }
  }
  cleanupPipState();
}

async function openPipWindow({ mode = "all", characterId = null } = {}) {
  const nextMode = mode === "single" ? "single" : "all";
  const nextCharId = characterId !== null && characterId !== undefined ? String(characterId) : null;

  if (isPipOpen()) {
    state.pip.mode = nextMode;
    state.pip.characterId = nextCharId;
    renderPipWindow();
    syncPipButtons();
    try {
      state.pip.win.focus();
    } catch {
      // Ignore focus errors.
    }
    return;
  }

  const chars = (state.overview && state.overview.characters) || [];
  const width = 440;
  const height =
    nextMode === "single"
      ? state.pip.compact
        ? 310
        : 420
      : Math.min(760, Math.max(420, Math.max(1, chars.length) * 350));

  let pipWin = null;
  let isDocPip = false;

  if (supportsDocumentPip()) {
    try {
      pipWin = await window.documentPictureInPicture.requestWindow({ width, height });
      isDocPip = true;
    } catch (err) {
      console.warn("Document PiP unavailable, falling back to popup:", err);
      pipWin = null;
    }
  }

  if (!pipWin) {
    pipWin = window.open(
      "",
      "ghost-reaper-stats-pip",
      `popup=yes,width=${width},height=${height},resizable=yes,scrollbars=yes`
    );
    if (!pipWin) {
      showToast("Pop-up blocked — allow pop-ups or use Chrome/Edge for always-on-top PiP");
      return;
    }
    isDocPip = false;
  }

  const pipDoc = pipWin.document;
  pipDoc.documentElement.lang = "en";
  pipDoc.head.replaceChildren();
  pipDoc.body.replaceChildren();
  copyStylesToWindow(pipDoc);
  pipDoc.body.className = state.pip.compact ? "pip-body pip-compact" : "pip-body";

  pipWin.addEventListener("pagehide", cleanupPipState, { once: true });
  pipWin.addEventListener("unload", cleanupPipState, { once: true });

  state.pip.win = pipWin;
  state.pip.isDocumentPip = isDocPip;
  state.pip.mode = nextMode;
  state.pip.characterId = nextCharId;

  renderPipWindow();
  syncPipButtons();
}

function toggleCharacterPip(characterId) {
  const cid = String(characterId);
  if (isPipOpen() && state.pip.mode === "single" && String(state.pip.characterId) === cid) {
    closePipWindow();
    return;
  }
  openPipWindow({ mode: "single", characterId: cid });
}

function toggleFleetPip() {
  if (isPipOpen() && state.pip.mode === "all") {
    closePipWindow();
    return;
  }
  openPipWindow({ mode: "all", characterId: null });
}

function buildCharacterCard(ch, ctx = {}, options = {}) {
  const doc = options.doc || document;
  const pip = options.pip === true;
  const el = (tag, attrs = {}, children = []) => createEl(doc, tag, attrs, children);
  const pairingMap = ctx.pairingMap || new Map();
  const alertsMap = ctx.alertsMap || ((state.overview && state.overview.alerts) || {});

  const live = ch.state || {};
    const viewObj = live.view || {};
    const respawnObj = live.respawn || {};
    const ship = live.ship || {};
    const vitalsObj = live.vitals || {};
    const shell = live.shell || {};
    const modulesObj = live.modules || {};
    const modules = modulesObj.modules || [];
    const sectionsObj = live.sections || {};
    const sectionsList = sectionsObj.sections || [];
    const castObj = live.cast || {};
    const dockObj = live.dock || {};
    const cargoObj = live.cargo || {};
    const cargoItems = cargoObj.items || [];
    const cargoContainers = cargoObj.containers || [];
    const fuelTanks = vitalsObj.fuel_tanks || [];
    const nestEntries = live.nest || [];
    const shipsNearby = (live.ships && live.ships.ships) || [];
    const objectives = (live.objectives && live.objectives.objectives) || [];
    const errors = live.errors || {};
    const charAlertState = alertsMap[String(ch.character_id)] || null;
    const activeCharAlerts = (charAlertState && charAlertState.alerts) || [];
    const highestCharTier = (charAlertState && charAlertState.highest_tier) || "";
    const autoSteerEnabled = charAlertState ? charAlertState.auto_steer !== false : true;
    const pairing = pairingMap.get(String(ch.character_id)) || null;
    const isNotPaired = Object.values(errors).some((m) => String(m).includes("not_paired"));
    const isDisconnected = pairing && pairing.status === "disconnected";
    const isPairingPending = pairing && pairing.status === "pending";
    const isPaired = pairing && pairing.status === "paired" && !isNotPaired;
    const pairingErr = !isPaired && !isPairingPending && !isDisconnected ? parsePairingError(pairing) : null;
    const cooldownSec = pairingErr && pairingErr.isCooldown ? pairingErr.remainingSec : 0;
    const isCoolingDown = cooldownSec > 0;
    const missingScopes = isPaired ? getMissingPairScopes(pairing) : [];
    const hasScopeError = Object.values(errors).some((m) => {
      const lower = String(m).toLowerCase();
      return (
        lower.includes("missing_scope") ||
        lower.includes("insufficient_scope") ||
        lower.includes("scope_denied")
      );
    });
    const hasTooFewScopes = isPaired && (missingScopes.length > 0 || hasScopeError);

    const viewName = viewObj.view ? String(viewObj.view) : null;
    const respawnState = respawnObj.phase
      ? String(respawnObj.phase)
      : respawnObj.state
        ? String(respawnObj.state)
        : null;
    const shipPowered =
      modulesObj.ship_powered === true || (ch.power_output !== null && ch.power_output > 0);
    const warpPhase = ship.warp_phase ? String(ship.warp_phase) : null;
    const castLabel = getActiveCastLabel(castObj, warpPhase);
    const flightMode = ship.mode_name ? String(ship.mode_name) : null;
    const isDocked = dockObj.docked === true || vitalsObj.docked_point_id != null;
    const isDocking = !isDocked && dockObj.docking_mode === true;
    const mdsActive = modules.some(
      (m) => m && m.active === true && String(m.type_name || "").toLowerCase().includes("mass displacement shield")
    );
    const maxLoadRatio = sectionsList.reduce((best, s) => {
      const lim = Number(s && s.limit_t);
      const load = Number(s && s.load_t);
      if (lim > 0 && Number.isFinite(load)) {
        return Math.max(best, load / lim);
      }
      return best;
    }, 0);
    const hasLoadMark = sectionsList.some((s) => s && s.load_mark && String(s.load_mark).trim() !== "");

    const hullHp = ch.hull_hp || 0;
    const hullRem = Math.max(0, hullHp - (ch.hull_damage || 0));
    const hullPct = pct(hullRem, hullHp);
    const hullTone = hullPct < 50 ? "danger" : hullPct < 80 ? "warn" : "ok";

    const fuelPct = pct(ch.fuel, ch.fuel_capacity);
    const fuelTone = fuelPct < 15 ? "danger" : fuelPct < 35 ? "warn" : "accent";

    const capPct = pct(ch.capacitor, ch.capacitor_capacity);
    const capTone = ch.capacitor_capacity > 0 && capPct < 25 ? "warn" : "";

    const cargoPct = pct(ch.cargo_used, ch.cargo_capacity);
    const powerPct = pct(ch.power_load, ch.power_output);
    const shellVit = ch.shell_vitality ?? shell.vitality;
    const shellTone = shellVit !== null && shellVit < 50 ? "danger" : shellVit < 85 ? "warn" : "ok";

    const badges = [
      el("span", {
        class: `badge ${ch.connected ? "badge-ok" : "badge-muted"}`,
        text: ch.connected ? "ONLINE" : "OFFLINE",
      }),
    ];

    if (isPairingPending) {
      badges.push(el("span", { class: "badge badge-warn", text: "AWAITING IN-GAME ALLOW" }));
    } else if (isDisconnected) {
      badges.push(el("span", { class: "badge badge-muted", text: "DISCONNECTED" }));
    } else if (isCoolingDown) {
      badges.push(
        el("span", {
          class: "badge badge-warn",
          "data-cooldown-expires": String(pairingErr.expiresAtMs),
          text: `COOLDOWN ${fmtCountdown(cooldownSec)}`,
        })
      );
    } else if (isNotPaired) {
      badges.push(el("span", { class: "badge badge-accent", text: "NOT PAIRED" }));
    } else if (isPaired) {
      if (hasTooFewScopes) {
        const missingNote =
          missingScopes.length > 0
            ? `Missing scopes: ${missingScopes.join(", ")}`
            : "One or more required scopes were denied or missing";
        badges.push(
          el("span", {
            class: "badge badge-danger",
            title: `${missingNote}. Program: ${pairing.program_name || "ghost-reaper"}. Granted: ${pairing.scopes || "none"}. Click RE-PAIR to grant all required scopes.`,
            text: "TOO FEW SCOPES",
          })
        );
      } else {
        badges.push(
          el("span", {
            class: "badge badge-info",
            title: `Program: ${pairing.program_name || "ghost-reaper"} | Scopes: ${pairing.scopes || "default"}`,
            text: "PAIRED",
          })
        );
      }
    }

    if (live.client_hung === true) {
      badges.push(
        el("span", {
          class: "badge badge-danger",
          title: "Client main thread appears deadlocked (game_tick_at stalled behind heartbeat)",
          text: "CLIENT HUNG",
        })
      );
    }

    if (respawnState && respawnState !== "none") {
      badges.push(
        el("span", { class: "badge badge-danger", text: `RESPAWN: ${respawnState.toUpperCase()}` })
      );
    } else if (viewName === "charsel") {
      badges.push(el("span", { class: "badge badge-warn", text: "CHARACTER SELECT" }));
    } else if (viewName && viewName !== "inflight") {
      badges.push(
        el("span", {
          class: "badge badge-warn",
          text: `VIEW: ${viewName.replace(/_/g, " ").toUpperCase()}`,
        })
      );
    }

    if (ch.berthed) badges.push(el("span", { class: "badge badge-info", text: "BERTHED" }));
    else if (isDocked) badges.push(el("span", { class: "badge badge-info", text: "DOCKED" }));
    else if (isDocking) badges.push(el("span", { class: "badge badge-warn", text: "DOCKING" }));
    else if (ch.in_space) badges.push(el("span", { class: "badge badge-muted", text: "IN SPACE" }));

    if (ch.in_space && !isNotPaired) {
      badges.push(
        el("span", {
          class: `badge ${shipPowered ? "badge-ok" : "badge-warn"}`,
          text: shipPowered ? "POWERED" : "POWER OFF",
        })
      );
    }

    if (mdsActive) {
      badges.push(
        el("span", {
          class: "badge badge-ok",
          title: "Mass Displacement Shield active (requires power & fuel to persist)",
          text: "MDS ACTIVE",
        })
      );
    }

    if (castLabel) {
      badges.push(el("span", { class: "badge badge-accent", text: castLabel }));
    } else if (ch.in_space && flightMode && shipPowered) {
      badges.push(el("span", { class: "badge badge-muted", text: `MODE: ${flightMode.toUpperCase()}` }));
    }

    if (hasLoadMark || maxLoadRatio >= 0.85) {
      const loadCls = hasLoadMark || maxLoadRatio >= 1.0 ? "badge-danger" : "badge-warn";
      badges.push(
        el("span", {
          class: `badge ${loadCls}`,
          title: `Max section joint load ${(maxLoadRatio * 100).toFixed(0)}%`,
          text: `LOAD ${(maxLoadRatio * 100).toFixed(0)}%`,
        })
      );
    }

    if (sectionsObj.exterior_limit > 0 && sectionsObj.exterior_modules >= sectionsObj.exterior_limit) {
      badges.push(
        el("span", {
          class: "badge badge-warn",
          text: `EXT FULL ${sectionsObj.exterior_modules}/${sectionsObj.exterior_limit}`,
        })
      );
    }

    if (ch.warp_scrambled) {
      badges.push(el("span", { class: "badge badge-warn", text: "WARP SCRAMBLED" }));
    }
    if (ch.hostiles_count > 0) {
      badges.push(
        el("span", { class: "badge badge-danger", text: `${ch.hostiles_count} HOSTILE` })
      );
    }
    if (ch.temp_state) {
      const tCls =
        ch.temp_state === "critical" || ch.temp_state === "overheated"
          ? "badge-danger"
          : ch.temp_state === "warm"
            ? "badge-warn"
            : "badge-info";
      badges.push(
        el("span", {
          class: `badge ${tCls}`,
          text: `${fmtNum(ch.temp_internal, 1)}K ${ch.temp_state.toUpperCase()}`,
        })
      );
    }

    const isExpanded = state.expandedCharacters.has(ch.character_id);
    const toggleBtn = el("button", {
      class: "btn btn-xs",
      type: "button",
      "aria-expanded": isExpanded ? "true" : "false",
      text: isExpanded ? "HIDE DETAILS" : "INSPECT MODULES & CARGO",
      onclick: () => {
        if (state.expandedCharacters.has(ch.character_id)) {
          state.expandedCharacters.delete(ch.character_id);
        } else {
          state.expandedCharacters.add(ch.character_id);
        }
        renderCharacters(state.overview.characters || [], state.overview.pairings || []);
      },
    });

    const footerActions = [];
    const pairTitle =
      "Requests ARMY OF ONE scopes including wallet (needed for headless power-on and agent actions). Approve or deny in-game.";
    if (ch.connected && (isNotPaired || isDisconnected || isPairingPending || !isPaired)) {
      footerActions.push(
        el("button", {
          class: "btn btn-primary btn-xs",
          type: "button",
          title: pairTitle,
          disabled: isPairingPending || isCoolingDown ? "disabled" : null,
          "data-cooldown-btn-expires": isCoolingDown ? String(pairingErr.expiresAtMs) : null,
          text: isPairingPending
            ? "WAITING FOR ALLOW..."
            : isCoolingDown
              ? `COOLDOWN (${fmtCountdown(cooldownSec)})`
              : "PAIR",
          onclick: () => requestCharacterPairing(ch, true),
        })
      );
    } else if (ch.connected && isPaired) {
      footerActions.push(
        el("button", {
          class: "btn btn-primary btn-xs",
          type: "button",
          title: pairTitle,
          text: "RE-PAIR",
          onclick: () => requestCharacterPairing(ch, true),
        })
      );
      footerActions.push(
        el("button", {
          class: "btn btn-ghost btn-xs",
          type: "button",
          title: "Pause Ghost Reaper telemetry for this character locally (revoke token in EVE Frontier Settings to remove game access).",
          text: "DISCONNECT",
          onclick: () => disconnectCharacterPairing(ch),
        })
      );
    }
    footerActions.push(
      el("button", {
        class: `btn btn-xs ${autoSteerEnabled ? "btn-ghost" : "badge-warn"}`,
        type: "button",
        title: "Toggle imperative alert steering interrupts for this pilot",
        text: autoSteerEnabled ? "AUTO-STEER: ON" : "AUTO-STEER: OFF",
        onclick: () => toggleCharacterAutoSteer(ch.character_id, !autoSteerEnabled),
      })
    );
    footerActions.push(toggleBtn);

    const activity = resolveCharacterActivity(ch, {
      live,
      ship,
      modules,
      shipPowered,
      warpPhase,
      flightMode,
      castLabel,
      isDocked,
      isDocking,
      respawnState,
      viewName,
      isNotPaired,
      mdsActive,
    });

    const activityBox = el("div", { class: `char-activity ${activity.state}` }, [
      el("div", { class: "char-activity-head" }, [
        el("div", { class: "char-activity-status" }, [
          el("span", { class: "char-activity-dot", "aria-hidden": "true" }),
          el("span", { class: "char-activity-label", text: activity.label }),
          activity.sourceLabel
            ? el("span", { class: "char-activity-source tech", text: `· ${activity.sourceLabel}` })
            : null,
        ]),
        !pip
          ? el("button", {
              class: "btn btn-ghost btn-xs char-activity-edit-btn",
              type: "button",
              title: "Set or clear explicit rider activity status",
              text: "EDIT",
              onclick: (ev) => openRiderActivityDialog(ch, ev.currentTarget),
            })
          : null,
      ]),
      el("div", { class: "char-activity-text", text: activity.text }),
      activity.detail ? el("div", { class: "char-activity-detail small", text: activity.detail }) : null,
    ]);

    const alertRail = activeCharAlerts.length
      ? el(
          "div",
          { class: "alert-icon-rail", role: "group", "aria-label": "Active hazard alerts" },
          activeCharAlerts.map((al) => {
            const skillNote = al.skill ? ` | Skill: ${al.skill}` : "";
            const ackNote = al.acked ? ` | ACKED (${al.ack_by || "agent"}) until ${fmtUtc(al.ack_until)}` : "";
            const reflexNote =
              charAlertState && charAlertState.last_reflex && charAlertState.last_reflex.summary
                ? ` | Last Reflex: ${charAlertState.last_reflex.summary}`
                : "";
            return el(
              "button",
              {
                class: `alert-chip alert-${al.tier}${al.acked ? " alert-acked" : ""}`,
                type: "button",
                title: `[${al.tier.toUpperCase()}] ${al.title}: ${al.detail}${skillNote}${ackNote}${reflexNote}. Click to ${al.acked ? "release" : "acknowledge (180s)"}.`,
                onclick: () => ackOrReleaseAlert(ch.character_id, al.hazard, !!al.acked),
              },
              [
                makeAlertIconSvg(al.hazard, doc),
                el("span", { class: "alert-chip-tier", text: al.tier.toUpperCase() }),
                el("span", { text: al.hazard.toUpperCase() }),
                al.acked ? el("span", { class: "alert-chip-ack", text: "ACK" }) : null,
              ]
            );
          })
        )
      : null;

    const lastReflex = charAlertState && charAlertState.last_reflex && charAlertState.last_reflex.ran
      ? charAlertState.last_reflex
      : null;
    const reflexBox = lastReflex
      ? el("div", { class: "char-reflex-note" }, [
          el("strong", { text: `LAST REFLEX (${fmtUtc(lastReflex.at)}): ` }),
          el("span", { text: lastReflex.summary || lastReflex.outcome || "executed" }),
        ])
      : null;

    const syncObj = live.sync && typeof live.sync === "object" ? live.sync : null;
    const syncHz =
      ch.sync_hz !== null && ch.sync_hz !== undefined
        ? Number(ch.sync_hz)
        : syncObj && syncObj.hz !== null && syncObj.hz !== undefined
          ? Number(syncObj.hz)
          : null;
    const liveSyncTag =
      ch.connected && !isNotPaired && !isDisconnected && syncHz !== null && Number.isFinite(syncHz)
        ? el("span", {
            class: `badge ${syncHzBadgeClass(syncHz)} tech char-sync-tag`,
            title: formatSyncTooltip(syncObj, syncHz),
            text: fmtHz(syncHz),
          })
        : null;

    const isThisCharInPip =
      isPipOpen() &&
      state.pip.mode === "single" &&
      String(state.pip.characterId) === String(ch.character_id);
    const headerRight = !pip
      ? el("div", { class: "char-header-right" }, [
          el("span", { class: "tech muted small", text: `#${ch.character_id}` }),
          el(
            "button",
            {
              class: `btn btn-ghost btn-xs char-pip-btn${isThisCharInPip ? " active" : ""}`,
              type: "button",
              "data-pip-char": String(ch.character_id),
              title: isThisCharInPip
                ? "Close this pilot's PiP window"
                : `Pop out this pilot's stats in a ${supportsDocumentPip() ? "always-on-top Picture-in-Picture window" : "pop-out window"}`,
              onclick: () => toggleCharacterPip(ch.character_id),
            },
            [makePipIconSvg(doc), isThisCharInPip ? "IN PIP" : "PIP"]
          ),
        ])
      : el("span", { class: "tech muted small", text: `#${ch.character_id}` });

    const cardChildren = [
      el("div", { class: "char-header" }, [
        el("div", {}, [
          el("div", { class: "char-name-row" }, [
            el("h3", { class: "char-name", text: ch.character_name }),
            liveSyncTag,
          ]),
          el("div", {
            class: "char-meta tech",
            text: `${ch.solar_system_name || "Unknown System"} (${ch.solar_system_id || "--"}) · ${ch.ship_name || ch.ship_type || "No Ship"}`,
          }),
        ]),
        headerRight,
      ]),
      alertRail,
      reflexBox,
      activityBox,
      el("div", { class: "badge-row char-badges" }, badges),
      el("div", { class: "metrics-grid" }, [
        makeBar("Hull", `${fmtNum(hullRem, 0)} / ${fmtNum(hullHp, 0)}`, hullPct, hullTone, doc),
        makeBar(
          "Fuel",
          `${fmtNum(ch.fuel, 1)} / ${fmtNum(ch.fuel_capacity, 1)}${
            fmtDurationMins(vitalsObj.fuel_minutes_left) ? ` (~${fmtDurationMins(vitalsObj.fuel_minutes_left)})` : ""
          }${Number(vitalsObj.fuel_offline || 0) > 0 ? ` (+${fmtNum(vitalsObj.fuel_offline, 0)} off)` : ""}`,
          fuelPct,
          fuelTone,
          doc
        ),
        makeBar(
          "Capacitor",
          `${fmtNum(ch.capacitor, 1)} / ${fmtNum(ch.capacitor_capacity, 1)}`,
          capPct,
          capTone,
          doc
        ),
        makeBar(
          "Power",
          `${fmtNum(ch.power_load, 2)} / ${fmtNum(ch.power_output, 2)} MW`,
          powerPct,
          powerPct > 95 ? "warn" : "",
          doc
        ),
        makeBar(
          "Cargo",
          `${fmtNum(ch.cargo_used, 2)} / ${fmtNum(ch.cargo_capacity, 1)} m³`,
          cargoPct,
          cargoPct > 90 ? "warn" : "",
          doc
        ),
        makeBar(
          `Shell (${ch.shell_condition || "--"})`,
          shellVit !== null && shellVit !== undefined ? `${shellVit}%` : "--",
          shellVit || 0,
          shellTone,
          doc
        ),
      ]),
      el("div", { class: "char-footer" }, [
        el("span", {
          class: "tech",
          text: `STATE ${
            respawnState && respawnState !== "none"
              ? `RESPAWN(${respawnState})`
              : viewName === "charsel"
                ? "CHARSEL"
                : ch.berthed
                  ? "BERTHED"
                  : ch.in_space
                    ? shipPowered
                      ? (flightMode || "INFLIGHT").toUpperCase()
                      : "UNPOWERED"
                    : (viewName || "IDLE").toUpperCase()
          } · SPEED ${fmtNum(ship.speed, 1)} / ${fmtNum(ship.max_speed, 1)} m/s · SEEN ${fmtUtc(ch.last_seen_at)}`,
        }),
        !pip ? el("div", { class: "badge-row" }, footerActions) : null,
      ]),
    ];

    if (!pip && pairingErr && (!pairingErr.isCooldown || isCoolingDown)) {
      cardChildren.push(
        el("div", {
          class: isCoolingDown ? "banner small" : "form-error small",
          "data-cooldown-msg-expires": isCoolingDown ? String(pairingErr.expiresAtMs) : null,
          text: pairingErr.friendlyMessage,
        })
      );
    }

    if (!pip && isExpanded) {
      const detailSections = [];

      if (sectionsList.length) {
        const extMeta =
          sectionsObj.exterior_limit > 0
            ? ` · Ext ${sectionsObj.exterior_modules || 0}/${sectionsObj.exterior_limit} · Int ${sectionsObj.interior_modules || 0}`
            : "";
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: `ASSEMBLY SECTIONS (${sectionsList.length})${extMeta}` }),
            el(
              "div",
              { class: "chip-list" },
              sectionsList.map((s) => {
                const rootTag = s.root ? " [ROOT]" : "";
                const loadTxt =
                  s.limit_t > 0
                    ? ` · Load ${fmtNum(s.load_t, 0)}/${fmtNum(s.limit_t, 0)}t`
                    : "";
                return el("span", {
                  class: "chip tech",
                  text: `${s.name || "Section"} (${s.type_name || "?"})${rootTag}${loadTxt}`,
                });
              })
            ),
          ])
        );
      }

      if (fuelTanks.length) {
        const burnMeta =
          vitalsObj.fuel_burn_per_minute > 0
            ? ` · ${fmtNum(vitalsObj.fuel_burn_per_minute, 2)}/min`
            : "";
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: `FUEL BAYS (${fuelTanks.length})${burnMeta}` }),
            el(
              "div",
              { class: "chip-list" },
              fuelTanks.map((t) =>
                el("span", {
                  class: "chip tech",
                  text: `Bay #${String(t.module_id).slice(-4)}: ${fmtNum(t.fuel, 1)}/${fmtNum(t.capacity, 0)} [${t.online ? "ON" : "OFF"}]`,
                })
              )
            ),
          ])
        );
      }

      const modChips = modules.length
        ? modules.map((m) =>
            el("span", {
              class: "chip tech",
              text: `${m.type_name || "Module"} [${m.active ? "ACTIVE" : m.online ? "ON" : "OFF"}]`,
            })
          )
        : [el("span", { class: "muted", text: "No modules reported" })];
      detailSections.push(
        el("div", { class: "details-section" }, [
          el("h4", { text: `FITTED MODULES (${modules.length})` }),
          el("div", { class: "chip-list" }, modChips),
        ])
      );

      if (cargoContainers.length) {
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: `CARGO BAYS (${cargoContainers.length})` }),
            el(
              "div",
              { class: "chip-list" },
              cargoContainers.map((c) =>
                el("span", {
                  class: "chip tech",
                  text: `${c.name || "Bay"}: ${fmtNum(c.used, 1)}/${fmtNum(c.capacity, 1)} m³`,
                })
              )
            ),
          ])
        );
      }

      const cargoChips = cargoItems.length
        ? cargoItems.map((i) =>
            el("span", {
              class: "chip tech",
              text: `${i.type_name || i.type_id} × ${i.quantity}`,
            })
          )
        : [el("span", { class: "muted", text: "Cargo hold empty" })];
      detailSections.push(
        el("div", { class: "details-section" }, [
          el("h4", { text: `CARGO ITEMS (${cargoItems.length})` }),
          el("div", { class: "chip-list" }, cargoChips),
        ])
      );

      if (nestEntries.length) {
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: `SHELL STABLE / NEST (${nestEntries.length})` }),
            el(
              "div",
              { class: "chip-list" },
              nestEntries.map((n) => {
                const shells = (n.data && (n.data.shells || n.data.items)) || [];
                return el("span", {
                  class: "chip tech",
                  text: `${n.type_name || "Nest"}: ${Array.isArray(shells) ? shells.length : 0} shell(s)`,
                });
              })
            ),
          ])
        );
      }

      if (shipsNearby.length) {
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: `SHIPS ON GRID (${shipsNearby.length})` }),
            el(
              "div",
              { class: "chip-list" },
              shipsNearby.map((s) => {
                const flags = [];
                if (s.attacking_me) flags.push("ATTACKING");
                else if (s.targeting_me) flags.push("LOCKING");
                else if (s.npc || s.is_npc) flags.push("NPC");
                const tagText = flags.length ? ` [${flags.join(",")}]` : "";
                return el("span", {
                  class: "chip tech",
                  text: `${s.name || s.type_name || "Ship"} (${fmtNum(s.distance, 0)}m)${tagText}`,
                });
              })
            ),
          ])
        );
      }

      if (objectives.length) {
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: `ACTIVE OBJECTIVES (${objectives.length})` }),
            el(
              "div",
              { class: "chip-list" },
              objectives.slice(0, 6).map((o) =>
                el("span", {
                  class: "chip",
                  text: o.title || o.name || o.text || "Objective",
                })
              )
            ),
          ])
        );
      }

      const errEntries = Object.entries(errors);
      if (errEntries.length) {
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: "TELEMETRY COMMAND WARNINGS" }),
            ...errEntries.map(([k, msg]) =>
              el("div", { class: "tech small", style: "color: var(--danger)", text: `${k}: ${msg}` })
            ),
          ])
        );
      }

      cardChildren.push(el("div", { class: "details-box" }, detailSections));
    }

    const isActive =
      activity.isActive ||
      isCharacterActive(
        ch,
        live,
        ship,
        modules,
        shipPowered,
        warpPhase,
        flightMode,
        castLabel
      );
    let cardClass = !ch.connected
      ? "char-card offline"
      : isActive
        ? "char-card active"
        : "char-card inactive";
    if (highestCharTier) {
      cardClass += ` alert-tier-${highestCharTier}`;
    }
    const cardAttrs = { class: cardClass, "data-alert-char": String(ch.character_id) };
    if (ch.connected && isActive && highestCharTier !== "black") {
      cardAttrs.style = `animation-delay: -${((Date.now() % 1800) / 1000).toFixed(3)}s`;
    }
    return { card: el("article", cardAttrs, cardChildren), activityState: activity.state };
}

function renderPipWindow() {
  if (!state.pip.win) return;
  if (state.pip.win.closed) {
    cleanupPipState();
    return;
  }

  const pipWin = state.pip.win;
  const doc = pipWin.document;
  const d = (tag, attrs = {}, children = []) => createEl(doc, tag, attrs, children);

  doc.body.className = state.pip.compact ? "pip-body pip-compact" : "pip-body";

  const ov = state.overview || {};
  const sortedCharacters = [...(ov.characters || [])].sort((a, b) =>
    compareCharacterIds(a.character_id, b.character_id)
  );
  const pairingMap = new Map();
  for (const p of ov.pairings || []) {
    pairingMap.set(String(p.character_id), p);
  }
  const alertsMap = ov.alerts || {};

  let targets = sortedCharacters;
  if (state.pip.mode === "single" && state.pip.characterId) {
    targets = sortedCharacters.filter(
      (c) => String(c.character_id) === String(state.pip.characterId)
    );
  }

  if (state.pip.mode === "single" && targets.length === 1) {
    doc.title = `${targets[0].character_name} — Ghost Reaper PiP`;
  } else {
    doc.title = `Fleet Stats (${sortedCharacters.length}) — Ghost Reaper PiP`;
  }

  const prevScroll = pipWin.scrollY || 0;

  const switcherChildren = [];
  if (sortedCharacters.length > 1) {
    switcherChildren.push(
      d("button", {
        class: `btn btn-ghost btn-xs pip-switch-btn${state.pip.mode === "all" ? " active" : ""}`,
        type: "button",
        text: "ALL",
        onclick: () => {
          state.pip.mode = "all";
          state.pip.characterId = null;
          renderPipWindow();
          syncPipButtons();
        },
      })
    );
    for (const c of sortedCharacters) {
      const isActiveChar =
        state.pip.mode === "single" && String(state.pip.characterId) === String(c.character_id);
      switcherChildren.push(
        d("button", {
          class: `btn btn-ghost btn-xs pip-switch-btn${isActiveChar ? " active" : ""}`,
          type: "button",
          text: c.character_name,
          onclick: () => {
            state.pip.mode = "single";
            state.pip.characterId = String(c.character_id);
            renderPipWindow();
            syncPipButtons();
          },
        })
      );
    }
  } else {
    switcherChildren.push(
      d("span", {
        class: "tech muted small",
        text: "GHOST REAPER · PIP",
      })
    );
  }

  const bar = d("div", { class: "pip-bar" }, [
    d("div", { class: "pip-bar-left" }, [
      d("span", {
        class: `pip-stream-dot ${state.pip.streamState || "connecting"}`,
        title: `Live stream: ${state.pip.streamState || "connecting"}`,
      }),
      d("div", { class: "pip-switcher" }, switcherChildren),
    ]),
    d("div", { class: "pip-bar-right" }, [
      d("button", {
        class: "btn btn-ghost btn-xs pip-switch-btn",
        type: "button",
        title: state.pip.compact ? "Show badges and footer telemetry" : "Hide badges and footer telemetry",
        text: state.pip.compact ? "FULL" : "COMPACT",
        onclick: () => {
          state.pip.compact = !state.pip.compact;
          localStorage.setItem("ghostReaperPipCompact", state.pip.compact ? "1" : "0");
          renderPipWindow();
        },
      }),
      d("button", {
        class: "btn btn-ghost btn-xs pip-switch-btn",
        type: "button",
        title: "Focus main Ghost Reaper dashboard tab",
        text: "TAB",
        onclick: () => window.focus(),
      }),
      d("button", {
        class: "btn btn-ghost btn-xs pip-switch-btn",
        type: "button",
        "aria-label": "Close PiP window",
        title: "Close PiP window",
        text: "✕",
        onclick: () => closePipWindow(),
      }),
    ]),
  ]);

  const cardsWrap = d("div", { class: "pip-cards" });
  if (!targets.length) {
    const emptyChildren = [d("div", { text: "No matching pilot telemetry yet." })];
    if (state.pip.mode === "single" && sortedCharacters.length > 0) {
      emptyChildren.push(
        d("button", {
          class: "btn btn-xs",
          type: "button",
          text: "SHOW ALL PILOTS",
          onclick: () => {
            state.pip.mode = "all";
            state.pip.characterId = null;
            renderPipWindow();
            syncPipButtons();
          },
        })
      );
    }
    cardsWrap.appendChild(d("div", { class: "pip-empty" }, emptyChildren));
  } else {
    const ctx = { pairingMap, alertsMap };
    for (const ch of targets) {
      cardsWrap.appendChild(buildCharacterCard(ch, ctx, { doc, pip: true }).card);
    }
  }

  doc.body.replaceChildren(bar, cardsWrap);
  if (prevScroll > 0) {
    try {
      pipWin.scrollTo(0, prevScroll);
    } catch {
      // Ignore scroll restore errors.
    }
  }
}

function renderCharacters(characters, pairings = []) {
  const grid = document.getElementById("charactersGrid");
  const empty = document.getElementById("charactersEmpty");
  const summaryEl = document.getElementById("charactersActivitySummary");
  grid.replaceChildren();

  if (!characters.length) {
    if (summaryEl) summaryEl.textContent = "0 WORKING · 0 IDLE";
    empty.classList.remove("hidden");
    renderPipWindow();
    syncPipButtons();
    return;
  }
  empty.classList.add("hidden");

  let workingCount = 0;
  let idleCount = 0;
  let offlineCount = 0;

  const sortedCharacters = [...characters].sort((a, b) =>
    compareCharacterIds(a.character_id, b.character_id)
  );

  const pairingMap = new Map();
  for (const p of pairings) {
    pairingMap.set(String(p.character_id), p);
  }
  const alertsMap = (state.overview && state.overview.alerts) || {};
  const ctx = { pairingMap, alertsMap };

  for (const ch of sortedCharacters) {
    const { card, activityState } = buildCharacterCard(ch, ctx, { doc: document, pip: false });
    if (activityState === "offline") offlineCount++;
    else if (activityState === "idle") idleCount++;
    else workingCount++;
    grid.appendChild(card);
  }

  if (summaryEl) {
    const parts = [`${workingCount} WORKING`, `${idleCount} IDLE`];
    if (offlineCount > 0) parts.push(`${offlineCount} OFFLINE`);
    summaryEl.textContent = parts.join(" · ");
  }

  renderPipWindow();
  syncPipButtons();
}

function renderMemories() {
  const list = document.getElementById("memoriesList");
  const empty = document.getElementById("memoriesEmpty");
  list.replaceChildren();

  if (!state.memories.length) {
    empty.classList.remove("hidden");
    return;
  }
  empty.classList.add("hidden");

  for (const mem of state.memories) {
    const catTone =
      mem.category === "threat" || mem.category === "incident"
        ? "badge-danger"
        : mem.category === "infrastructure" || mem.category === "goal"
          ? "badge-accent"
          : mem.category === "intel"
            ? "badge-ok"
            : "badge-muted";

    const tagNodes = (mem.tags || []).map((t) =>
      el("span", { class: "chip tech", text: `#${t}` })
    );

    const metaParts = [];
    if (mem.character_name) metaParts.push(`SCOPE: ${mem.character_name}`);
    if (mem.solar_system_name || mem.solar_system_id) {
      metaParts.push(`SYSTEM: ${mem.solar_system_name || ""} (${mem.solar_system_id || "--"})`);
    }
    if (mem.key) metaParts.push(`KEY: ${mem.key}`);
    metaParts.push(`UPDATED: ${fmtUtc(mem.updated_at)}`);

    const card = el("article", { class: "memory-card" }, [
      el("div", { class: "memory-card-top" }, [
        el("h3", { class: "memory-title", text: mem.title }),
        el("div", { class: "badge-row" }, [
          el("span", { class: `badge ${catTone}`, text: mem.category.toUpperCase() }),
          el("span", { class: "badge badge-muted", text: mem.confidence.toUpperCase() }),
        ]),
      ]),
      el("p", { class: "memory-content", text: mem.content }),
      tagNodes.length ? el("div", { class: "chip-list" }, tagNodes) : null,
      el("div", { class: "memory-meta" }, [
        el("span", { class: "tech", text: metaParts.join(" · ") }),
        el("div", { class: "badge-row" }, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "EDIT",
            onclick: () => populateMemoryForm(mem),
          }),
          el("button", {
            class: "btn btn-xs btn-danger",
            type: "button",
            text: "DELETE",
            onclick: (ev) => openDeleteDialog(mem, ev.currentTarget),
          }),
        ]),
      ]),
    ]);
    list.appendChild(card);
  }
}

const INTEL_TAB_META = {
  systems: {
    title: "DISCOVERED SOLAR SYSTEMS",
    extraParam: "has_rifts",
    extraOptions: [
      { value: "all", label: "All systems" },
      { value: "true", label: "Active Rifts only" },
    ],
    showSafetyFilter: true,
    showOrbitalFilter: false,
  },
  orbitals: {
    title: "ORBITALS, SITES & LOCATIONS",
    extraParam: "kind",
    extraOptions: [
      { value: "all", label: "All kinds" },
      { value: "Sun", label: "Sun" },
      { value: "Planet", label: "Planet" },
      { value: "Moon", label: "Moon" },
      { value: "Lagrange Point", label: "Lagrange Point" },
      { value: "Stargate", label: "Stargate" },
      { value: "Site", label: "Site" },
      { value: "Docking Interaction Points", label: "Access Dock" },
    ],
    showSafetyFilter: true,
    showOrbitalFilter: true,
  },
  resources: {
    title: "RESOURCES BY ORBITAL & SYSTEM",
    extraParam: "category",
    extraOptions: [
      { value: "all", label: "All categories" },
      { value: "ore", label: "ore" },
      { value: "salvage", label: "salvage" },
      { value: "wreck", label: "wreck" },
      { value: "crude", label: "crude" },
      { value: "ice", label: "ice" },
      { value: "gas", label: "gas" },
      { value: "other", label: "other" },
    ],
    showSafetyFilter: false,
    showOrbitalFilter: true,
  },
  npcs: {
    title: "NPCS BY ORBITAL & SYSTEM",
    extraParam: "disposition",
    extraOptions: [
      { value: "all", label: "All dispositions" },
      { value: "hostile", label: "hostile" },
      { value: "passive", label: "passive" },
      { value: "neutral", label: "neutral" },
      { value: "friendly", label: "friendly" },
      { value: "unknown", label: "unknown" },
    ],
    showSafetyFilter: true,
    showOrbitalFilter: true,
  },
  rifts: {
    title: "SIGHTED RIFTS (FLEET-WIDE VISIBILITY)",
    extraParam: "status",
    extraOptions: [
      { value: "all", label: "All rift statuses" },
      { value: "active", label: "active" },
      { value: "collapsed", label: "collapsed" },
      { value: "expired", label: "expired" },
      { value: "unverified", label: "unverified" },
    ],
    showSafetyFilter: true,
    showOrbitalFilter: true,
  },
  structures: {
    title: "KNOWN STRUCTURES",
    extraParam: "owned",
    extraOptions: [
      { value: "all", label: "All structures" },
      { value: "owned", label: "Owned only" },
      { value: "visible", label: "Visible only" },
    ],
    showSafetyFilter: true,
    showOrbitalFilter: true,
  },
  safety: {
    title: "SAFETY ASSESSMENTS (NPCS, ORBITALS, LOCATIONS, STRUCTURES, RIFTS, SYSTEMS)",
    extraParam: "entity_type",
    extraOptions: [
      { value: "all", label: "All entity types" },
      { value: "npc", label: "NPC" },
      { value: "orbital", label: "Orbital" },
      { value: "location", label: "Location / Site" },
      { value: "structure", label: "Structure" },
      { value: "rift", label: "Rift" },
      { value: "system", label: "System" },
    ],
    showSafetyFilter: true,
    showOrbitalFilter: true,
  },
};

function makeSafetyBadge(status) {
  const s = String(status || "unknown").toLowerCase();
  const cls =
    s === "dangerous"
      ? "badge-danger"
      : s === "caution"
        ? "badge-warn"
        : s === "safe"
          ? "badge-ok"
          : "badge-muted";
  return el("span", { class: `badge ${cls}`, text: s.toUpperCase() });
}

function makeRiftStatusBadge(status) {
  const s = String(status || "active").toLowerCase();
  const cls =
    s === "active"
      ? "badge-warn"
      : s === "collapsed" || s === "expired"
        ? "badge-muted"
        : "badge-info";
  return el("span", { class: `badge ${cls}`, text: s.toUpperCase() });
}

function drillDownIntel(targetTab, { system = "", orbital = "" } = {}) {
  state.intel.activeSubTab = targetTab;
  state.intel.page = 1;
  state.intel.sortBy = "last_seen_at";
  state.intel.sortDir = "desc";
  if (system) state.intel.system = system;
  if (orbital) state.intel.orbital = orbital;
  state.intel.extra = "all";
  state.intel.safety = "all";
  syncIntelFilterControlsFromState();
  loadIntelTab();
}

function syncIntelFilterControlsFromState() {
  const meta = INTEL_TAB_META[state.intel.activeSubTab] || INTEL_TAB_META.systems;
  for (const btn of document.querySelectorAll(".intel-subtab")) {
    const active = btn.dataset.intelTab === state.intel.activeSubTab;
    btn.classList.toggle("active", active);
    btn.setAttribute("aria-selected", active ? "true" : "false");
  }
  const sysSel = document.getElementById("intelFilterSystem");
  if (sysSel) sysSel.value = state.intel.system || "all";
  const orbInp = document.getElementById("intelFilterOrbital");
  if (orbInp) {
    orbInp.value = state.intel.orbital || "";
    orbInp.disabled = !meta.showOrbitalFilter;
  }
  const safSel = document.getElementById("intelFilterSafety");
  if (safSel) {
    safSel.value = state.intel.safety || "all";
    safSel.disabled = !meta.showSafetyFilter;
  }
  const searchInp = document.getElementById("intelSearch");
  if (searchInp) searchInp.value = state.intel.q || "";

  const extraSel = document.getElementById("intelFilterExtra");
  if (extraSel) {
    extraSel.replaceChildren(
      ...meta.extraOptions.map((o) => el("option", { value: o.value, text: o.label }))
    );
    extraSel.value = state.intel.extra || "all";
  }
  const titleEl = document.getElementById("intelTableTitle");
  if (titleEl) titleEl.textContent = meta.title;
}

async function loadIntelSummary() {
  try {
    const data = await fetchJSON("/api/intel/summary");
    state.intel.summary = data;
    renderIntelSummary();
  } catch (err) {
    console.error("Failed to load intel summary:", err);
  }
}

function renderIntelSummary() {
  const sum = state.intel.summary;
  if (!sum) return;
  const c = sum.counts || {};
  const setText = (id, val) => {
    const node = document.getElementById(id);
    if (node) node.textContent = String(val ?? 0);
  };
  setText("intelKpiSystems", c.systems || 0);
  setText("intelKpiOrbitals", c.orbitals || 0);
  setText("intelKpiResources", c.resources || 0);
  setText("intelKpiNpcs", c.npcs || 0);
  setText("intelKpiRifts", c.rifts_active || 0);
  setText("intelKpiStructures", c.structures || 0);
  setText("intelKpiDangerous", c.dangerous_count || 0);
  setText("intelKpiSafe", c.safe_count || 0);

  setText("intelTabCountSystems", c.systems || 0);
  setText("intelTabCountOrbitals", c.orbitals || 0);
  setText("intelTabCountResources", c.resources || 0);
  setText("intelTabCountNpcs", c.npcs || 0);
  setText("intelTabCountRifts", `${c.rifts_active || 0}/${c.rifts_total || 0}`);
  setText("intelTabCountStructures", c.structures || 0);
  setText(
    "intelTabCountSafety",
    (c.dangerous_count || 0) + (c.caution_count || 0) + (c.safe_count || 0)
  );

  const sysSel = document.getElementById("intelFilterSystem");
  if (sysSel && Array.isArray(sum.systems_list)) {
    const prev = state.intel.system || "all";
    const opts = [el("option", { value: "all", text: "All systems" })];
    for (const s of sum.systems_list) {
      opts.push(el("option", { value: s.id, text: `${s.name} (${s.id})` }));
    }
    sysSel.replaceChildren(...opts);
    sysSel.value = Array.from(sysSel.options).some((o) => o.value === prev) ? prev : "all";
  }

  const banner = document.getElementById("intelRiftBanner");
  const activeRifts = sum.active_rifts || [];
  if (banner) {
    banner.replaceChildren();
    if (activeRifts.length > 0) {
      banner.classList.remove("hidden");
      const preview = activeRifts
        .slice(0, 3)
        .map((r) => {
          const sys = r.solar_system_name || r.solar_system_id;
          const orb = r.orbital_name ? ` @ ${r.orbital_name}` : "";
          const dest = r.destination_system_name ? ` → ${r.destination_system_name}` : "";
          return `${r.rift_name} (${sys}${orb}${dest})`;
        })
        .join(" · ");
      const more = activeRifts.length > 3 ? ` (+${activeRifts.length - 3} more)` : "";
      banner.appendChild(
        el("span", {
          text: `ACTIVE RIFTS (${c.rifts_active || activeRifts.length}): ${preview}${more}`,
        })
      );
      banner.appendChild(
        el("button", {
          class: "btn btn-xs",
          type: "button",
          text: "VIEW RIFTS",
          onclick: () => drillDownIntel("rifts"),
        })
      );
    } else {
      banner.classList.add("hidden");
    }
  }
}

async function loadIntelTab() {
  const st = state.intel;
  const tab = st.activeSubTab || "systems";
  const meta = INTEL_TAB_META[tab] || INTEL_TAB_META.systems;
  const params = new URLSearchParams();
  params.set("page", String(st.page || 1));
  params.set("page_size", String(st.pageSize || 25));
  if (st.sortBy) params.set("sort_by", st.sortBy);
  if (st.sortDir) params.set("sort_dir", st.sortDir);
  if (st.q) params.set("q", st.q);
  if (st.system && st.system !== "all") params.set("system", st.system);
  if (meta.showOrbitalFilter && st.orbital) params.set("orbital", st.orbital);
  if (meta.showSafetyFilter && st.safety && st.safety !== "all") params.set("safety", st.safety);
  if (meta.extraParam && st.extra && st.extra !== "all") params.set(meta.extraParam, st.extra);

  try {
    const data = await fetchJSON(`/api/intel/${tab}?${params.toString()}`);
    state.intel.pageData = data;
    state.intel.page = data.page || 1;
    state.intel.sortBy = data.sort_by || st.sortBy;
    state.intel.sortDir = data.sort_dir || st.sortDir;
    renderIntelTable();
  } catch (err) {
    console.error("Failed to load intel tab:", err);
  }
}

function getIntelColumns(tab) {
  switch (tab) {
    case "systems":
      return [
        { key: "solar_system_name", label: "System" },
        { key: "solar_system_id", label: "ID" },
        { key: "region_name", label: "Region" },
        { key: "spectral_class", label: "Star" },
        { key: "resource_potential", label: "Resources" },
        { key: "infestation_index", label: "Infestation" },
        { key: "orbitals_count", label: "Orbitals", num: true },
        { key: "resources_count", label: "Res", num: true },
        { key: "npcs_count", label: "NPCs", num: true },
        { key: "rifts_count", label: "Rifts", num: true },
        { key: "safety_status", label: "Safety" },
        { key: "last_seen_at", label: "Last Seen (UTC)" },
        { key: "_actions", label: "Actions", sortable: false },
      ];
    case "orbitals":
      return [
        { key: "orbital_name", label: "Orbital / Location" },
        { key: "orbital_kind", label: "Kind" },
        { key: "solar_system_name", label: "System" },
        { key: "resources_count", label: "Resources", num: true },
        { key: "npcs_count", label: "NPCs", num: true },
        { key: "rifts_count", label: "Rifts", num: true },
        { key: "safety_status", label: "Safety" },
        { key: "safety_notes", label: "Safety Notes", sortable: false },
        { key: "last_seen_at", label: "Last Seen (UTC)" },
        { key: "_actions", label: "Actions", sortable: false },
      ];
    case "resources":
      return [
        { key: "resource_name", label: "Resource" },
        { key: "resource_category", label: "Category" },
        { key: "source_object_type", label: "Source Object" },
        { key: "solar_system_name", label: "System" },
        { key: "orbital_name", label: "Orbital / Location" },
        { key: "observed_count", label: "Sightings", num: true },
        { key: "seen_by", label: "Seen By" },
        { key: "last_seen_at", label: "Last Seen (UTC)" },
      ];
    case "npcs":
      return [
        { key: "npc_type", label: "NPC Type" },
        { key: "disposition", label: "Disposition" },
        { key: "safety_status", label: "Safety" },
        { key: "solar_system_name", label: "System" },
        { key: "orbital_name", label: "Orbital / Location" },
        { key: "sightings_count", label: "Sightings", num: true },
        { key: "max_seen_together", label: "Max Pack", num: true },
        { key: "attacked_player", label: "Hostile Act" },
        { key: "safety_notes", label: "Notes", sortable: false },
        { key: "last_seen_at", label: "Last Seen (UTC)" },
        { key: "_actions", label: "Actions", sortable: false },
      ];
    case "rifts":
      return [
        { key: "rift_name", label: "Rift" },
        { key: "rift_type", label: "Type" },
        { key: "status", label: "Status" },
        { key: "solar_system_name", label: "System" },
        { key: "orbital_name", label: "Orbital / Location" },
        { key: "destination_system_name", label: "Destination" },
        { key: "safety_status", label: "Safety" },
        { key: "seen_by", label: "Seen By" },
        { key: "last_seen_at", label: "Last Seen (UTC)" },
        { key: "_actions", label: "Actions", sortable: false },
      ];
    case "structures":
      return [
        { key: "name", label: "Structure" },
        { key: "type_name", label: "Type" },
        { key: "solar_system_name", label: "System" },
        { key: "orbital_name", label: "Orbital" },
        { key: "owner_character", label: "Owner" },
        { key: "is_owned", label: "Ownership" },
        { key: "safety_status", label: "Safety" },
        { key: "last_seen_at", label: "Last Seen (UTC)" },
        { key: "_actions", label: "Actions", sortable: false },
      ];
    default: // safety
      return [
        { key: "entity_type", label: "Entity Type" },
        { key: "name", label: "Name" },
        { key: "sub_kind", label: "Kind / Disposition" },
        { key: "solar_system_name", label: "System" },
        { key: "orbital_name", label: "Orbital / Location" },
        { key: "safety_status", label: "Safety" },
        { key: "safety_source", label: "Source" },
        { key: "safety_notes", label: "Notes", sortable: false },
        { key: "last_seen_at", label: "Last Seen (UTC)" },
        { key: "_actions", label: "Actions", sortable: false },
      ];
  }
}

function renderIntelTable() {
  const data = state.intel.pageData;
  const thead = document.getElementById("intelTableHead");
  const tbody = document.getElementById("intelTableBody");
  const metaEl = document.getElementById("intelTableMeta");
  const pageInfo = document.getElementById("intelPageInfo");
  const pageCounter = document.getElementById("intelPageCounter");
  const firstBtn = document.getElementById("intelFirstPageBtn");
  const prevBtn = document.getElementById("intelPrevPageBtn");
  const nextBtn = document.getElementById("intelNextPageBtn");
  const lastBtn = document.getElementById("intelLastPageBtn");
  if (!thead || !tbody) return;

  const tab = (data && data.type) || state.intel.activeSubTab || "systems";
  const cols = getIntelColumns(tab);
  const sortBy = (data && data.sort_by) || state.intel.sortBy;
  const sortDir = (data && data.sort_dir) || state.intel.sortDir;

  thead.replaceChildren(
    el(
      "tr",
      {},
      cols.map((col) => {
        const isSortable = col.sortable !== false;
        const isSorted = isSortable && sortBy === col.key;
        const thAttrs = { class: col.num ? "num" : "" };
        if (isSorted) {
          thAttrs["aria-sort"] = sortDir === "asc" ? "ascending" : "descending";
        }
        if (!isSortable) {
          return el("th", thAttrs, [col.label]);
        }
        const arrow = isSorted ? (sortDir === "asc" ? " ▲" : " ▼") : "";
        return el("th", thAttrs, [
          el("button", {
            class: `sort-btn ${isSorted ? "active" : ""}`.trim(),
            type: "button",
            text: `${col.label}${arrow}`,
            onclick: () => {
              if (state.intel.sortBy === col.key) {
                state.intel.sortDir = state.intel.sortDir === "asc" ? "desc" : "asc";
              } else {
                state.intel.sortBy = col.key;
                state.intel.sortDir = col.num || col.key === "last_seen_at" ? "desc" : "asc";
              }
              state.intel.page = 1;
              loadIntelTab();
            },
          }),
        ]);
      })
    )
  );

  tbody.replaceChildren();
  const items = (data && data.items) || [];
  const total = (data && data.total) || 0;
  const page = (data && data.page) || 1;
  const pageSize = (data && data.page_size) || state.intel.pageSize || 25;
  const totalPages = (data && data.total_pages) || 1;

  if (metaEl) {
    metaEl.textContent = `${total} total · sorted by ${sortBy} (${sortDir.toUpperCase()})`;
  }
  if (pageInfo) {
    const start = total === 0 ? 0 : (page - 1) * pageSize + 1;
    const end = Math.min(total, page * pageSize);
    pageInfo.textContent = `Showing ${start}–${end} of ${total}`;
  }
  if (pageCounter) {
    pageCounter.textContent = `Page ${page} / ${totalPages}`;
  }
  if (firstBtn) firstBtn.disabled = page <= 1;
  if (prevBtn) prevBtn.disabled = page <= 1;
  if (nextBtn) nextBtn.disabled = page >= totalPages;
  if (lastBtn) lastBtn.disabled = page >= totalPages;

  if (!items.length) {
    tbody.appendChild(
      el("tr", {}, [
        el("td", {
          colspan: String(cols.length),
          class: "muted",
          text: `No ${tab} records match the current filters.`,
        }),
      ])
    );
    return;
  }

  for (const row of items) {
    const cells = [];
    if (tab === "systems") {
      const sysId = row.solar_system_id;
      const sysName = row.solar_system_name || sysId;
      cells.push(
        el("td", {}, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: sysName,
            onclick: () => drillDownIntel("orbitals", { system: sysId }),
          }),
        ]),
        el("td", { class: "tech small", text: sysId }),
        el("td", { class: "small", text: row.region_name || "--" }),
        el("td", { class: "tech small", text: row.spectral_class || "--" }),
        el("td", { class: "small", text: row.resource_label || "--" }),
        el("td", { class: "small", text: row.infestation_label || "--" }),
        el("td", { class: "num tech" }, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: String(row.orbitals_count || 0),
            onclick: () => drillDownIntel("orbitals", { system: sysId }),
          }),
        ]),
        el("td", { class: "num tech" }, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: String(row.resources_count || 0),
            onclick: () => drillDownIntel("resources", { system: sysId }),
          }),
        ]),
        el("td", { class: "num tech" }, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: String(row.npcs_count || 0),
            onclick: () => drillDownIntel("npcs", { system: sysId }),
          }),
        ]),
        el("td", { class: "num tech" }, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: String(row.rifts_count || 0),
            onclick: () => drillDownIntel("rifts", { system: sysId }),
          }),
        ]),
        el("td", {}, [makeSafetyBadge(row.safety_status)]),
        el("td", { class: "tech small", text: fmtUtc(row.last_seen_at) }),
        el("td", {}, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "RATE",
            onclick: (ev) =>
              openIntelSafetyDialog(
                {
                  entityType: "system",
                  entityId: sysId,
                  label: `System ${sysName} (${sysId})`,
                  safetyStatus: row.safety_status,
                  safetyNotes: row.safety_notes,
                },
                ev.currentTarget
              ),
          }),
        ])
      );
    } else if (tab === "orbitals") {
      const orbKey = row.orbital_name || row.orbital_id;
      const sysId = row.solar_system_id;
      cells.push(
        el("td", { text: row.orbital_name || row.orbital_id }),
        el("td", {}, [el("span", { class: "badge badge-muted", text: row.orbital_kind || "Orbital" })]),
        el("td", { class: "tech small", text: `${row.solar_system_name || "--"} (${sysId})` }),
        el("td", { class: "num tech" }, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: String(row.resources_count || 0),
            onclick: () => drillDownIntel("resources", { system: sysId, orbital: orbKey }),
          }),
        ]),
        el("td", { class: "num tech" }, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: String(row.npcs_count || 0),
            onclick: () => drillDownIntel("npcs", { system: sysId, orbital: orbKey }),
          }),
        ]),
        el("td", { class: "num tech" }, [
          el("button", {
            class: "inline-link-btn",
            type: "button",
            text: String(row.rifts_count || 0),
            onclick: () => drillDownIntel("rifts", { system: sysId, orbital: orbKey }),
          }),
        ]),
        el("td", {}, [makeSafetyBadge(row.safety_status)]),
        el("td", { class: "small muted", text: row.safety_notes || "--" }),
        el("td", { class: "tech small", text: fmtUtc(row.last_seen_at) }),
        el("td", {}, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "RATE",
            onclick: (ev) =>
              openIntelSafetyDialog(
                {
                  entityType: "orbital",
                  entityId: String(row.id),
                  label: `${row.orbital_kind}: ${row.orbital_name} in ${row.solar_system_name || sysId}`,
                  safetyStatus: row.safety_status,
                  safetyNotes: row.safety_notes,
                },
                ev.currentTarget
              ),
          }),
        ])
      );
    } else if (tab === "resources") {
      cells.push(
        el("td", { text: row.resource_name }),
        el("td", {}, [el("span", { class: "badge badge-info", text: (row.resource_category || "ore").toUpperCase() })]),
        el("td", { class: "small", text: row.source_object_type || "--" }),
        el("td", { class: "tech small", text: `${row.solar_system_name || "--"} (${row.solar_system_id})` }),
        el("td", { class: "small", text: row.orbital_name || "--" }),
        el("td", { class: "num tech", text: String(row.observed_count || 1) }),
        el("td", { class: "small muted", text: row.seen_by || "--" }),
        el("td", { class: "tech small", text: fmtUtc(row.last_seen_at) })
      );
    } else if (tab === "npcs") {
      cells.push(
        el("td", { text: row.npc_type }),
        el("td", {}, [
          el("span", {
            class: `badge ${row.disposition === "hostile" ? "badge-danger" : row.disposition === "friendly" ? "badge-ok" : "badge-muted"}`,
            text: String(row.disposition || "unknown").toUpperCase(),
          }),
        ]),
        el("td", {}, [makeSafetyBadge(row.safety_status)]),
        el("td", { class: "tech small", text: `${row.solar_system_name || "--"} (${row.solar_system_id})` }),
        el("td", { class: "small", text: row.orbital_name || "--" }),
        el("td", { class: "num tech", text: String(row.sightings_count || 1) }),
        el("td", { class: "num tech", text: String(row.max_seen_together || 1) }),
        el("td", {}, [
          el("span", {
            class: `badge ${row.attacked_player ? "badge-danger" : "badge-muted"}`,
            text: row.attacked_player ? "YES" : "NO",
          }),
        ]),
        el("td", { class: "small muted", text: row.safety_notes || "--" }),
        el("td", { class: "tech small", text: fmtUtc(row.last_seen_at) }),
        el("td", {}, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "RATE",
            onclick: (ev) =>
              openIntelSafetyDialog(
                {
                  entityType: "npc",
                  entityId: String(row.id),
                  label: `NPC ${row.npc_type} (${row.solar_system_name || row.solar_system_id}${row.orbital_name ? " @ " + row.orbital_name : ""})`,
                  safetyStatus: row.safety_status,
                  safetyNotes: row.safety_notes,
                },
                ev.currentTarget
              ),
          }),
        ])
      );
    } else if (tab === "rifts") {
      cells.push(
        el("td", { text: row.rift_name }),
        el("td", { class: "small", text: row.rift_type || "Rift" }),
        el("td", {}, [makeRiftStatusBadge(row.status)]),
        el("td", { class: "tech small", text: `${row.solar_system_name || "--"} (${row.solar_system_id})` }),
        el("td", { class: "small", text: row.orbital_name || "--" }),
        el("td", { class: "small", text: row.destination_system_name || row.destination_system_id || "--" }),
        el("td", {}, [makeSafetyBadge(row.safety_status)]),
        el("td", { class: "small muted", text: row.seen_by || "--" }),
        el("td", { class: "tech small", text: fmtUtc(row.last_seen_at) }),
        el("td", {}, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "UPDATE",
            onclick: (ev) =>
              openIntelSafetyDialog(
                {
                  entityType: "rift",
                  entityId: String(row.id),
                  label: `Rift ${row.rift_name} in ${row.solar_system_name || row.solar_system_id}`,
                  safetyStatus: row.safety_status,
                  safetyNotes: row.safety_notes,
                  riftStatus: row.status,
                  destSystem: row.destination_system_name || row.destination_system_id || "",
                },
                ev.currentTarget
              ),
          }),
        ])
      );
    } else if (tab === "structures") {
      cells.push(
        el("td", { text: row.name || row.structure_id }),
        el("td", { text: row.type_name || "--" }),
        el("td", { class: "tech small", text: `${row.solar_system_name || "--"} (${row.solar_system_id || "--"})` }),
        el("td", { class: "small", text: row.orbital_name || "--" }),
        el("td", { text: row.owner_character || "--" }),
        el("td", {}, [
          el("span", {
            class: `badge ${row.is_owned ? "badge-ok" : "badge-muted"}`,
            text: row.is_owned ? "OWNED" : "VISIBLE",
          }),
        ]),
        el("td", {}, [makeSafetyBadge(row.safety_status)]),
        el("td", { class: "tech small", text: fmtUtc(row.last_seen_at) }),
        el("td", {}, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "RATE",
            onclick: (ev) =>
              openIntelSafetyDialog(
                {
                  entityType: "structure",
                  entityId: row.structure_id,
                  label: `Structure ${row.name || row.structure_id}`,
                  safetyStatus: row.safety_status,
                  safetyNotes: row.safety_notes,
                },
                ev.currentTarget
              ),
          }),
        ])
      );
    } else {
      cells.push(
        el("td", {}, [el("span", { class: "badge badge-accent", text: String(row.entity_type || "").toUpperCase() })]),
        el("td", { text: row.name }),
        el("td", { class: "small", text: row.sub_kind || "--" }),
        el("td", { class: "tech small", text: `${row.solar_system_name || "--"} (${row.solar_system_id || "--"})` }),
        el("td", { class: "small", text: row.orbital_name || "--" }),
        el("td", {}, [makeSafetyBadge(row.safety_status)]),
        el("td", { class: "tech small", text: String(row.safety_source || "auto").toUpperCase() }),
        el("td", { class: "small muted", text: row.safety_notes || "--" }),
        el("td", { class: "tech small", text: fmtUtc(row.last_seen_at) }),
        el("td", {}, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "RATE",
            onclick: (ev) =>
              openIntelSafetyDialog(
                {
                  entityType: row.entity_type,
                  entityId: row.entity_id,
                  label: `${String(row.entity_type).toUpperCase()}: ${row.name}`,
                  safetyStatus: row.safety_status,
                  safetyNotes: row.safety_notes,
                },
                ev.currentTarget
              ),
          }),
        ])
      );
    }
    tbody.appendChild(el("tr", {}, cells));
  }
}

function openIntelSafetyDialog(target, triggerEl) {
  state.intel.safetyTarget = target;
  state.intel.safetyTriggerEl = triggerEl || null;
  const dialog = document.getElementById("intelSafetyDialog");
  const subj = document.getElementById("intelSafetySubject");
  const statusSel = document.getElementById("intelSafetyStatus");
  const riftFields = document.getElementById("intelSafetyRiftFields");
  const riftStatusSel = document.getElementById("intelRiftEditStatus");
  const riftDestInp = document.getElementById("intelRiftEditDestSystem");
  const notesEl = document.getElementById("intelSafetyNotes");
  const errEl = document.getElementById("intelSafetyError");

  subj.textContent = target.label || "";
  statusSel.value = target.safetyStatus || "unknown";
  notesEl.value = target.safetyNotes || "";
  errEl.classList.add("hidden");

  if (target.entityType === "rift") {
    riftFields.classList.remove("hidden");
    riftStatusSel.value = target.riftStatus || "active";
    riftDestInp.value = target.destSystem || "";
  } else {
    riftFields.classList.add("hidden");
  }

  dialog.showModal();
  statusSel.focus();
}

function closeIntelSafetyDialog() {
  const dialog = document.getElementById("intelSafetyDialog");
  if (dialog && dialog.open) dialog.close();
  state.intel.safetyTarget = null;
  if (state.intel.safetyTriggerEl && document.contains(state.intel.safetyTriggerEl)) {
    state.intel.safetyTriggerEl.focus();
  }
  state.intel.safetyTriggerEl = null;
}

function syncIntelRecordFormFields() {
  const recTypeEl = document.getElementById("intelRecType");
  const pLabel = document.getElementById("intelRecPrimaryLabel");
  const sLabel = document.getElementById("intelRecSecondaryLabel");
  const sSelect = document.getElementById("intelRecSecondarySelect");
  const eLabel = document.getElementById("intelRecExtraLabel");
  if (!recTypeEl || !sSelect) return;

  const t = recTypeEl.value;
  if (t === "orbitals") {
    pLabel.textContent = "Orbital / Location Name (required)";
    sLabel.textContent = "Kind";
    eLabel.textContent = "Discovered By (optional)";
    sSelect.replaceChildren(
      ...["Site", "Location", "Planet", "Moon", "Lagrange Point", "Stargate", "Docking Interaction Points", "Orbital"].map(
        (k) => el("option", { value: k, text: k })
      )
    );
  } else if (t === "resources") {
    pLabel.textContent = "Resource Name (required, e.g. Bitumen)";
    sLabel.textContent = "Category";
    eLabel.textContent = "Source Object Type (optional)";
    sSelect.replaceChildren(
      ...["ore", "salvage", "wreck", "crude", "ice", "gas", "other"].map((k) =>
        el("option", { value: k, text: k })
      )
    );
  } else if (t === "npcs") {
    pLabel.textContent = "NPC Type (required, e.g. Mycena)";
    sLabel.textContent = "Disposition";
    eLabel.textContent = "Seen By (optional)";
    sSelect.replaceChildren(
      ...["hostile", "passive", "neutral", "friendly", "unknown"].map((k) =>
        el("option", { value: k, text: k })
      )
    );
  } else if (t === "rifts") {
    pLabel.textContent = "Rift Name / ID (required)";
    sLabel.textContent = "Rift Status";
    eLabel.textContent = "Destination System (optional)";
    sSelect.replaceChildren(
      ...["active", "collapsed", "expired", "unverified"].map((k) =>
        el("option", { value: k, text: k })
      )
    );
  } else {
    pLabel.textContent = "Structure Name (required)";
    sLabel.textContent = "Ownership";
    eLabel.textContent = "Structure Type (optional)";
    sSelect.replaceChildren(
      el("option", { value: "visible", text: "Visible" }),
      el("option", { value: "owned", text: "Owned" })
    );
  }
}

function setupIntelControls() {
  const subTabs = document.querySelectorAll(".intel-subtab");
  subTabs.forEach((btn) => {
    btn.addEventListener("click", () => {
      state.intel.activeSubTab = btn.dataset.intelTab || "systems";
      state.intel.page = 1;
      state.intel.sortBy = "last_seen_at";
      state.intel.sortDir = "desc";
      state.intel.extra = "all";
      syncIntelFilterControlsFromState();
      loadIntelTab();
    });
  });

  let intelTimer = null;
  const scheduleReload = () => {
    clearTimeout(intelTimer);
    intelTimer = setTimeout(() => {
      state.intel.page = 1;
      loadIntelTab();
    }, 200);
  };

  const searchInp = document.getElementById("intelSearch");
  if (searchInp) {
    searchInp.addEventListener("input", () => {
      state.intel.q = searchInp.value.trim();
      scheduleReload();
    });
  }
  const sysSel = document.getElementById("intelFilterSystem");
  if (sysSel) {
    sysSel.addEventListener("change", () => {
      state.intel.system = sysSel.value || "all";
      state.intel.page = 1;
      loadIntelTab();
    });
  }
  const orbInp = document.getElementById("intelFilterOrbital");
  if (orbInp) {
    orbInp.addEventListener("input", () => {
      state.intel.orbital = orbInp.value.trim();
      scheduleReload();
    });
  }
  const safSel = document.getElementById("intelFilterSafety");
  if (safSel) {
    safSel.addEventListener("change", () => {
      state.intel.safety = safSel.value || "all";
      state.intel.page = 1;
      loadIntelTab();
    });
  }
  const extraSel = document.getElementById("intelFilterExtra");
  if (extraSel) {
    extraSel.addEventListener("change", () => {
      state.intel.extra = extraSel.value || "all";
      state.intel.page = 1;
      loadIntelTab();
    });
  }
  const clearBtn = document.getElementById("intelClearFiltersBtn");
  if (clearBtn) {
    clearBtn.addEventListener("click", () => {
      state.intel.q = "";
      state.intel.system = "all";
      state.intel.orbital = "";
      state.intel.safety = "all";
      state.intel.extra = "all";
      state.intel.page = 1;
      syncIntelFilterControlsFromState();
      loadIntelTab();
    });
  }

  const pageSizeSel = document.getElementById("intelPageSize");
  if (pageSizeSel) {
    pageSizeSel.addEventListener("change", () => {
      state.intel.pageSize = Number(pageSizeSel.value) || 25;
      state.intel.page = 1;
      loadIntelTab();
    });
  }
  const bindPageBtn = (id, calc) => {
    const btn = document.getElementById(id);
    if (!btn) return;
    btn.addEventListener("click", () => {
      const totalPages = (state.intel.pageData && state.intel.pageData.total_pages) || 1;
      state.intel.page = Math.max(1, Math.min(totalPages, calc(state.intel.page, totalPages)));
      loadIntelTab();
    });
  };
  bindPageBtn("intelFirstPageBtn", () => 1);
  bindPageBtn("intelPrevPageBtn", (p) => p - 1);
  bindPageBtn("intelNextPageBtn", (p) => p + 1);
  bindPageBtn("intelLastPageBtn", (_p, tp) => tp);

  // Collapsible Record Intel Form
  const addToggle = document.getElementById("intelAddToggleBtn");
  const recPanel = document.getElementById("intelRecordPanel");
  const recClose = document.getElementById("intelRecordCloseBtn");
  const recType = document.getElementById("intelRecType");
  const recForm = document.getElementById("intelRecordForm");
  if (addToggle && recPanel) {
    addToggle.addEventListener("click", () => {
      recPanel.classList.toggle("hidden");
      if (!recPanel.classList.contains("hidden")) {
        const cur = state.intel.activeSubTab;
        if (["orbitals", "resources", "npcs", "rifts", "structures"].includes(cur) && recType) {
          recType.value = cur;
        }
        syncIntelRecordFormFields();
      }
    });
  }
  if (recClose && recPanel) {
    recClose.addEventListener("click", () => recPanel.classList.add("hidden"));
  }
  if (recType) {
    recType.addEventListener("change", syncIntelRecordFormFields);
    syncIntelRecordFormFields();
  }
  if (recForm) {
    recForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const errEl = document.getElementById("intelRecError");
      const btn = document.getElementById("intelRecSubmitBtn");
      errEl.classList.add("hidden");

      const t = document.getElementById("intelRecType").value;
      const sysId = document.getElementById("intelRecSystemId").value.trim();
      const sysName = document.getElementById("intelRecSystemName").value.trim();
      const orbName = document.getElementById("intelRecOrbitalName").value.trim();
      const primary = document.getElementById("intelRecPrimaryInput").value.trim();
      const secondary = document.getElementById("intelRecSecondarySelect").value;
      const extra = document.getElementById("intelRecExtraInput").value.trim();
      const safety = document.getElementById("intelRecSafety").value;
      const notes = document.getElementById("intelRecNotes").value.trim();

      let payload = {
        solar_system_id: sysId,
        solar_system_name: sysName,
        orbital_id: orbName,
        orbital_name: orbName,
      };
      if (t === "orbitals") {
        payload = {
          ...payload,
          orbital_id: primary,
          orbital_name: primary,
          orbital_kind: secondary,
          safety_status: safety,
          safety_notes: notes,
          safety_source: "operator",
          discovered_by: extra,
        };
      } else if (t === "resources") {
        payload = {
          ...payload,
          resource_name: primary,
          resource_category: secondary,
          source_object_type: extra,
          notes,
        };
      } else if (t === "npcs") {
        payload = {
          ...payload,
          npc_type: primary,
          disposition: secondary,
          safety_status: safety,
          safety_notes: notes,
          safety_source: "operator",
          seen_by: extra,
        };
      } else if (t === "rifts") {
        payload = {
          ...payload,
          rift_name: primary,
          status: secondary,
          destination_system_name: extra,
          safety_status: safety,
          safety_notes: notes,
          safety_source: "operator",
        };
      } else {
        payload = {
          ...payload,
          name: primary,
          is_owned: secondary === "owned",
          type_name: extra || "Structure",
          safety_status: safety,
          safety_notes: notes,
          safety_source: "operator",
        };
      }

      btn.disabled = true;
      try {
        await fetchJSON(`/api/intel/${t}`, {
          method: "POST",
          body: JSON.stringify(payload),
        });
        showToast(`SAVED ${t.toUpperCase()} INTEL`);
        recForm.reset();
        recPanel.classList.add("hidden");
        state.intel.activeSubTab = t;
        state.intel.page = 1;
        syncIntelFilterControlsFromState();
        await Promise.all([loadIntelSummary(), loadIntelTab(), loadOverview()]);
      } catch (err) {
        errEl.textContent = err.message;
        errEl.classList.remove("hidden");
      } finally {
        btn.disabled = false;
      }
    });
  }

  // Safety & Rift Edit Dialog
  const sDialog = document.getElementById("intelSafetyDialog");
  const sClose = document.getElementById("intelSafetyClose");
  const sCancel = document.getElementById("intelSafetyCancel");
  const sForm = document.getElementById("intelSafetyForm");
  if (sClose) sClose.addEventListener("click", closeIntelSafetyDialog);
  if (sCancel) sCancel.addEventListener("click", closeIntelSafetyDialog);
  if (sDialog) {
    sDialog.addEventListener("cancel", (e) => {
      e.preventDefault();
      closeIntelSafetyDialog();
    });
  }
  if (sForm) {
    sForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const target = state.intel.safetyTarget;
      if (!target) return;
      const errEl = document.getElementById("intelSafetyError");
      const saveBtn = document.getElementById("intelSafetySave");
      errEl.classList.add("hidden");
      saveBtn.disabled = true;

      const payload = {
        entity_type: target.entityType,
        safety_status: document.getElementById("intelSafetyStatus").value,
        safety_notes: document.getElementById("intelSafetyNotes").value.trim(),
        safety_source: "operator",
      };
      let url = `/api/intel/safety/${encodeURIComponent(target.entityType + ":" + target.entityId)}`;
      if (target.entityType === "rift") {
        url = `/api/intel/rifts/${encodeURIComponent(target.entityId)}`;
        payload.status = document.getElementById("intelRiftEditStatus").value;
        payload.destination_system_name = document.getElementById("intelRiftEditDestSystem").value.trim();
      }
      try {
        await fetchJSON(url, {
          method: "PATCH",
          body: JSON.stringify(payload),
        });
        closeIntelSafetyDialog();
        showToast("UPDATED SAFETY RATING");
        await Promise.all([loadIntelSummary(), loadIntelTab()]);
      } catch (err) {
        errEl.textContent = err.message;
        errEl.classList.remove("hidden");
      } finally {
        saveBtn.disabled = false;
      }
    });
  }

  syncIntelFilterControlsFromState();
}

function renderEvents(events) {
  const tbody = document.getElementById("eventsBody");
  tbody.replaceChildren();
  if (!events.length) {
    tbody.appendChild(
      el("tr", {}, [el("td", { colspan: "5", class: "muted", text: "No events recorded yet." })])
    );
    return;
  }
  for (const ev of events) {
    const sevCls =
      ev.severity === "critical"
        ? "badge-danger"
        : ev.severity === "warn"
          ? "badge-warn"
          : "badge-info";
    tbody.appendChild(
      el("tr", {}, [
        el("td", { class: "tech small", text: fmtUtc(ev.occurred_at) }),
        el("td", {}, [
          el("span", { class: `badge ${sevCls}`, text: (ev.severity || "info").toUpperCase() }),
        ]),
        el("td", { class: "tech small", text: ev.event_type }),
        el("td", { class: "tech small", text: ev.character_name || "system" }),
        el("td", { text: ev.summary }),
      ])
    );
  }
}

function populateMemoryForm(mem) {
  document.getElementById("memId").value = String(mem.id);
  document.getElementById("memTitle").value = mem.title || "";
  document.getElementById("memCategory").value = mem.category || "note";
  document.getElementById("memConfidence").value = mem.confidence || "operator";
  document.getElementById("memKey").value = mem.key || "";
  document.getElementById("memCharacter").value = mem.character_name || "shared";
  document.getElementById("memSystemName").value = mem.solar_system_name || "";
  document.getElementById("memSystemId").value = mem.solar_system_id || "";
  document.getElementById("memTags").value = (mem.tags || []).join(", ");
  document.getElementById("memContent").value = mem.content || "";
  document.getElementById("memoryFormTitle").textContent = `EDIT MEMORY #${mem.id}`;
  document.getElementById("memorySubmitBtn").textContent = "UPDATE MEMORY";
  document.getElementById("memoryCancelEditBtn").classList.remove("hidden");
  document.getElementById("memTitle").focus();
}

function resetMemoryForm() {
  document.getElementById("memoryForm").reset();
  document.getElementById("memId").value = "";
  document.getElementById("memCharacter").value = "shared";
  document.getElementById("memoryFormTitle").textContent = "ADD SHARED MEMORY";
  document.getElementById("memorySubmitBtn").textContent = "SAVE MEMORY";
  document.getElementById("memoryCancelEditBtn").classList.add("hidden");
  document.getElementById("memoryFormError").classList.add("hidden");
}

function openDeleteDialog(item, triggerEl, kind = "memory") {
  state.pendingDelete = { kind, item };
  state.deleteTriggerEl = triggerEl || null;
  const dialog = document.getElementById("confirmDeleteDialog");
  const heading = document.getElementById("confirmDeleteHeading");
  const body = document.getElementById("confirmDeleteBody");
  const proceed = document.getElementById("confirmDeleteProceed");
  if (kind === "mcp") {
    heading.textContent = "CONFIRM MCP SERVER DELETION";
    body.textContent = `Delete MCP server "${item.name}" (#${item.id}) from SQLite? Agents will no longer receive it on future runs.`;
    proceed.textContent = "DELETE MCP SERVER";
  } else if (kind === "objective") {
    heading.textContent = "CONFIRM OBJECTIVE DELETION";
    body.textContent = `Delete objective "${item.title}" (#${item.id}) from SQLite?`;
    proceed.textContent = "DELETE OBJECTIVE";
  } else {
    heading.textContent = "CONFIRM MEMORY DELETION";
    body.textContent = `Delete shared memory "${item.title}" (#${item.id}) from SQLite? This action cannot be undone.`;
    proceed.textContent = "DELETE MEMORY";
  }
  dialog.showModal();
  // Cancel-first focus
  document.getElementById("confirmDeleteCancel").focus();
}

function closeDeleteDialog() {
  const dialog = document.getElementById("confirmDeleteDialog");
  if (dialog.open) dialog.close();
  state.pendingDelete = null;
  if (state.deleteTriggerEl && document.contains(state.deleteTriggerEl)) {
    state.deleteTriggerEl.focus();
  }
  state.deleteTriggerEl = null;
}

function setupDeleteDialog() {
  const dialog = document.getElementById("confirmDeleteDialog");
  const cancelBtn = document.getElementById("confirmDeleteCancel");
  const closeBtn = document.getElementById("confirmDeleteClose");
  const proceedBtn = document.getElementById("confirmDeleteProceed");

  cancelBtn.addEventListener("click", closeDeleteDialog);
  closeBtn.addEventListener("click", closeDeleteDialog);
  dialog.addEventListener("cancel", (e) => {
    e.preventDefault();
    closeDeleteDialog();
  });

  proceedBtn.addEventListener("click", async () => {
    const pending = state.pendingDelete;
    if (!pending) return;
    proceedBtn.disabled = true;
    try {
      if (pending.kind === "mcp") {
        await fetchJSON(`/api/mcps/${pending.item.id}`, { method: "DELETE" });
        closeDeleteDialog();
        showToast(`DELETED MCP SERVER "${pending.item.name}"`);
        await loadMcps();
      } else if (pending.kind === "objective") {
        await fetchJSON(`/api/objectives/${pending.item.id}`, { method: "DELETE" });
        closeDeleteDialog();
        showToast(`DELETED OBJECTIVE #${pending.item.id}`);
        await loadObjectives();
      } else {
        await fetchJSON(`/api/memories/${pending.item.id}`, { method: "DELETE" });
        closeDeleteDialog();
        showToast(`DELETED MEMORY #${pending.item.id}`);
        await Promise.all([loadMemories(), loadOverview()]);
      }
    } catch (err) {
      closeDeleteDialog();
      showToast(`DELETE FAILED: ${err.message}`);
    } finally {
      proceedBtn.disabled = false;
    }
  });
}

function openRiderActivityDialog(ch, triggerEl) {
  state.activityDialogTarget = ch;
  state.activityDialogTriggerEl = triggerEl || null;
  const dialog = document.getElementById("riderActivityDialog");
  const subj = document.getElementById("riderActivitySubject");
  const statusSel = document.getElementById("riderActivityStatus");
  const textInput = document.getElementById("riderActivityText");
  const errEl = document.getElementById("riderActivityError");
  if (!dialog) return;

  subj.textContent = `${ch.character_name} (#${ch.character_id})`;
  statusSel.value = ch.activity_status || "working";
  textInput.value = ch.activity_text || "";
  errEl.classList.add("hidden");
  dialog.showModal();
  textInput.focus();
}

function closeRiderActivityDialog() {
  const dialog = document.getElementById("riderActivityDialog");
  if (dialog && dialog.open) dialog.close();
  state.activityDialogTarget = null;
  if (state.activityDialogTriggerEl && document.contains(state.activityDialogTriggerEl)) {
    state.activityDialogTriggerEl.focus();
  }
  state.activityDialogTriggerEl = null;
}

function setupRiderActivityDialog() {
  const dialog = document.getElementById("riderActivityDialog");
  const form = document.getElementById("riderActivityForm");
  const closeBtn = document.getElementById("riderActivityClose");
  const cancelBtn = document.getElementById("riderActivityCancel");
  const clearBtn = document.getElementById("riderActivityClear");
  const saveBtn = document.getElementById("riderActivitySave");
  const statusSel = document.getElementById("riderActivityStatus");
  const textInput = document.getElementById("riderActivityText");
  const errEl = document.getElementById("riderActivityError");
  if (!dialog || !form) return;

  closeBtn.addEventListener("click", closeRiderActivityDialog);
  cancelBtn.addEventListener("click", closeRiderActivityDialog);
  dialog.addEventListener("cancel", (e) => {
    e.preventDefault();
    closeRiderActivityDialog();
  });

  clearBtn.addEventListener("click", async () => {
    const ch = state.activityDialogTarget;
    if (!ch) return;
    errEl.classList.add("hidden");
    clearBtn.disabled = true;
    saveBtn.disabled = true;
    try {
      await fetchJSON(`/api/characters/${encodeURIComponent(ch.character_id)}/activity`, {
        method: "DELETE",
      });
      closeRiderActivityDialog();
      await loadOverview();
      showToast(`CLEARED ACTIVITY FOR ${ch.character_name} (AUTO-DETECT)`);
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      clearBtn.disabled = false;
      saveBtn.disabled = false;
    }
  });

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const ch = state.activityDialogTarget;
    if (!ch) return;
    errEl.classList.add("hidden");

    const mode = statusSel.value;
    const text = textInput.value.trim();

    clearBtn.disabled = true;
    saveBtn.disabled = true;
    try {
      if (mode === "") {
        await fetchJSON(`/api/characters/${encodeURIComponent(ch.character_id)}/activity`, {
          method: "DELETE",
        });
        closeRiderActivityDialog();
        await loadOverview();
        showToast(`SET ${ch.character_name} TO AUTO-DETECT`);
      } else {
        await fetchJSON(`/api/characters/${encodeURIComponent(ch.character_id)}/activity`, {
          method: "PUT",
          body: JSON.stringify({ status: mode, text, source: "operator" }),
        });
        closeRiderActivityDialog();
        await loadOverview();
        showToast(`UPDATED ACTIVITY FOR ${ch.character_name}`);
      }
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      clearBtn.disabled = false;
      saveBtn.disabled = false;
    }
  });
}

function switchTab(target, skillsOptions) {
  state.activeTab = target;
  for (const b of document.querySelectorAll(".nav-item")) {
    const active = b.dataset.tab === target;
    b.classList.toggle("active", active);
    b.setAttribute("aria-selected", active ? "true" : "false");
  }
  for (const panel of document.querySelectorAll(".module-section")) {
    panel.classList.toggle("active", panel.id === `tab-${target}`);
  }
  if (target === "memory") loadMemories();
  if (target === "statistics") loadStatistics();
  if (target === "skills") loadSkills(skillsOptions);
  if (target === "objectives") loadObjectives();
  if (target === "intel") {
    loadIntelSummary();
    loadIntelTab();
  }
  if (target === "agents") {
    loadRunners(false);
    loadPrompts();
    loadRuns();
    loadMcps();
  }
  if (target === "mcps") {
    loadMcps();
  }
  if (typeof onRadarTabActive === "function") {
    onRadarTabActive(target === "radar");
  }
}

function setupTabs() {
  for (const btn of document.querySelectorAll(".nav-item")) {
    btn.addEventListener("click", () => {
      switchTab(btn.dataset.tab);
    });
  }
}

function setupFormsAndControls() {
  const fleetPipBtn = document.getElementById("fleetPipBtn");
  if (fleetPipBtn) {
    fleetPipBtn.addEventListener("click", toggleFleetPip);
  }
  syncPipButtons();
  window.addEventListener("pagehide", closePipWindow);

  document.getElementById("pollNowBtn").addEventListener("click", async () => {
    const btn = document.getElementById("pollNowBtn");
    btn.disabled = true;
    btn.textContent = "POLLING...";
    try {
      await fetchJSON("/api/poll", { method: "POST" });
      await loadOverview();
      showToast("TELEMETRY POLL COMPLETE");
    } catch (err) {
      showToast(`POLL FAILED: ${err.message}`);
    } finally {
      btn.disabled = false;
      btn.textContent = "POLL NOW";
    }
  });

  const checkUpdatesBtn = document.getElementById("checkUpdatesBtn");
  if (checkUpdatesBtn) {
    checkUpdatesBtn.addEventListener("click", async () => {
      checkUpdatesBtn.disabled = true;
      checkUpdatesBtn.textContent = "...";
      try {
        const res = await fetchJSON("/api/update/check", { method: "POST", body: "{}" });
        if (state.overview) state.overview.update = res;
        state.dismissedUpdateVersion = null;
        renderUpdateStatus(res);
        if (res.last_error) {
          showToast(`UPDATE CHECK FAILED: ${res.last_error}`);
        } else if (res.update_available && res.latest_version) {
          showToast(`UPDATE AVAILABLE: ${res.latest_version}`);
        } else if (res.latest_version) {
          showToast(`UP TO DATE (${res.latest_version})`);
        } else {
          showToast("NO RELEASES PUBLISHED YET");
        }
      } catch (err) {
        showToast(`UPDATE CHECK FAILED: ${err.message}`);
      } finally {
        checkUpdatesBtn.textContent = "CHECK";
        if (!(state.overview && state.overview.update && state.overview.update.enabled === false)) {
          checkUpdatesBtn.disabled = false;
        }
      }
    });
  }

  document.getElementById("memoryCancelEditBtn").addEventListener("click", resetMemoryForm);

  document.getElementById("memoryForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const errEl = document.getElementById("memoryFormError");
    const submitBtn = document.getElementById("memorySubmitBtn");
    errEl.classList.add("hidden");

    const memId = document.getElementById("memId").value.trim();
    const payload = {
      title: document.getElementById("memTitle").value.trim(),
      category: document.getElementById("memCategory").value,
      confidence: document.getElementById("memConfidence").value,
      key: document.getElementById("memKey").value.trim() || null,
      character_name: document.getElementById("memCharacter").value.trim() || "shared",
      solar_system_name: document.getElementById("memSystemName").value.trim() || null,
      solar_system_id: document.getElementById("memSystemId").value.trim() || null,
      tags: document.getElementById("memTags").value,
      content: document.getElementById("memContent").value.trim(),
    };

    submitBtn.disabled = true;
    try {
      if (memId) {
        await fetchJSON(`/api/memories/${memId}`, {
          method: "PUT",
          body: JSON.stringify(payload),
        });
        showToast(`SAVED MEMORY #${memId}`);
      } else {
        const created = await fetchJSON("/api/memories", {
          method: "POST",
          body: JSON.stringify(payload),
        });
        showToast(`SAVED MEMORY #${created.id}`);
      }
      resetMemoryForm();
      await Promise.all([loadMemories(), loadOverview()]);
    } catch (err) {
      // Preserve draft inputs on recoverable errors
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      submitBtn.disabled = false;
    }
  });

  let searchTimer = null;
  document.getElementById("memSearch").addEventListener("input", () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(loadMemories, 200);
  });
  document.getElementById("memFilterCategory").addEventListener("change", loadMemories);

  setupAgentRunnerControls();
  setupMcpControls();
  setupObjectiveControls();
  setupIntelControls();
}

/* --------------------------------------------------------------------------
 * CLI Agent Runner Tab (NDJSON Streaming)
 * -------------------------------------------------------------------------- */

function getSelectedRunnerInfo() {
  const sel = document.getElementById("agentRunnerSelect");
  const id = sel ? sel.value : "";
  return state.runners.find((r) => r.id === id) || null;
}

function updateThinkingOptions() {
  const info = getSelectedRunnerInfo();
  const modelRow = document.getElementById("agentModelRow");
  const modelSel = document.getElementById("agentModelSelect");
  const thinkField = document.getElementById("agentThinkingField");
  const thinkSel = document.getElementById("agentThinkingSelect");
  const thinkNote = document.getElementById("agentThinkingNote");
  if (!thinkSel) return;

  const prevThink = thinkSel.value;
  const models = info && Array.isArray(info.models) ? info.models : [];
  const selectedModelId = modelSel && !modelSel.disabled ? modelSel.value : "";
  const selectedModel = selectedModelId ? models.find((m) => m.id === selectedModelId) || null : null;

  const setNote = (txt) => {
    if (!thinkNote) return;
    if (txt) {
      thinkNote.textContent = txt;
      thinkNote.classList.remove("hidden");
    } else {
      thinkNote.textContent = "";
      thinkNote.classList.add("hidden");
    }
  };

  const setVisible = (visible) => {
    if (thinkField) thinkField.classList.toggle("hidden", !visible);
    if (modelRow) modelRow.classList.toggle("form-row-single", !visible);
  };

  if (!info || info.thinking_encoded_in_model || !info.supports_thinking) {
    setVisible(false);
    thinkSel.replaceChildren(el("option", { value: "", text: "(CLI default)" }));
    thinkSel.value = "";
    thinkSel.disabled = true;
    setNote("");
    return;
  }

  if (selectedModel && (selectedModel.supports_thinking === false || Boolean(selectedModel.encoded_thinking))) {
    setVisible(false);
    thinkSel.replaceChildren(el("option", { value: "", text: "(CLI default)" }));
    thinkSel.value = "";
    thinkSel.disabled = true;
    setNote("");
    return;
  }

  const levels =
    selectedModel && Array.isArray(selectedModel.thinking_levels) && selectedModel.thinking_levels.length
      ? selectedModel.thinking_levels
      : Array.isArray(info.thinking_levels)
        ? info.thinking_levels
        : [];

  if (!levels.length) {
    setVisible(false);
    thinkSel.replaceChildren(el("option", { value: "", text: "(CLI default)" }));
    thinkSel.value = "";
    thinkSel.disabled = true;
    setNote("");
    return;
  }

  setVisible(true);
  thinkSel.disabled = false;
  const defLabel =
    selectedModel && selectedModel.default_thinking
      ? `(Model default: ${String(selectedModel.default_thinking).toUpperCase()})`
      : "(CLI default)";
  thinkSel.replaceChildren(el("option", { value: "", text: defLabel }));
  for (const lvl of levels) {
    thinkSel.appendChild(el("option", { value: lvl, text: String(lvl).toUpperCase() }));
  }
  if (prevThink && levels.includes(prevThink)) {
    thinkSel.value = prevThink;
  }
  const parts = [];
  if (info.thinking_source) parts.push(`Detected via ${info.thinking_source}`);
  if (info.thinking_note) parts.push(info.thinking_note);
  setNote(parts.join(" · "));
}

function updateRunnerOptions() {
  updateRunnerPermissionNote();
  const info = getSelectedRunnerInfo();
  const modelSel = document.getElementById("agentModelSelect");
  const modelNote = document.getElementById("agentModelNote");
  if (!modelSel) {
    updateThinkingOptions();
    return;
  }

  const prevModel = modelSel.value;
  const setModelNote = (txt) => {
    if (!modelNote) return;
    if (txt) {
      modelNote.textContent = txt;
      modelNote.classList.remove("hidden");
    } else {
      modelNote.textContent = "";
      modelNote.classList.add("hidden");
    }
  };

  if (!info || !info.supports_model) {
    modelSel.replaceChildren(el("option", { value: "", text: "(Not supported via CLI)" }));
    modelSel.value = "";
    modelSel.disabled = true;
    setModelNote("");
    updateThinkingOptions();
    return;
  }

  const models = Array.isArray(info.models) ? info.models : [];
  if (!models.length) {
    modelSel.replaceChildren(el("option", { value: "", text: "(No models detected — CLI default)" }));
    modelSel.value = "";
    modelSel.disabled = true;
    setModelNote("No models returned by CLI probe; CLI default will be used.");
    updateThinkingOptions();
    return;
  }

  modelSel.disabled = false;
  const defModel = models.find((m) => m.is_default);
  const defText = defModel ? `(CLI default — ${defModel.label || defModel.id})` : "(CLI default)";
  modelSel.replaceChildren(el("option", { value: "", text: defText }));

  const groups = new Map();
  const ungrouped = [];
  for (const m of models) {
    const optText = m.label && m.label !== m.id ? `${m.label} [${m.id}]` : m.id;
    const optEl = el("option", { value: m.id, text: optText });
    if (m.group) {
      if (!groups.has(m.group)) groups.set(m.group, []);
      groups.get(m.group).push(optEl);
    } else {
      ungrouped.push(optEl);
    }
  }
  for (const optEl of ungrouped) {
    modelSel.appendChild(optEl);
  }
  for (const [grpLabel, optEls] of groups.entries()) {
    modelSel.appendChild(el("optgroup", { label: grpLabel }, optEls));
  }

  if (prevModel && models.some((m) => m.id === prevModel)) {
    modelSel.value = prevModel;
  } else {
    modelSel.value = "";
  }
  const srcTxt = info.models_source ? ` via ${info.models_source}` : "";
  const encTxt = info.thinking_encoded_in_model ? " · thinking encoded in model" : "";
  setModelNote(`${models.length} model${models.length === 1 ? "" : "s"} detected${srcTxt}${encTxt}`);
  updateThinkingOptions();
  renderAgentMcpSummary();
}

function updateRunnerPermissionNote() {
  const noteEl = document.getElementById("agentPermNote");
  const cb = document.getElementById("agentSkipPermCheckbox");
  if (!noteEl || !cb) return;
  const info = getSelectedRunnerInfo();
  if (!info) {
    noteEl.textContent = "Select a CLI runner above.";
    return;
  }
  const flagTxt = info.skip_permissions_flag ? `Flag when checked: ${info.skip_permissions_flag}` : "No extra flag";
  const prefix = info.permission_note ? `${info.permission_note} ` : "";
  noteEl.textContent = `${prefix}(${flagTxt})`;
}

function checkCharacterBusyWarning() {
  const warnEl = document.getElementById("agentCharacterBusyWarn");
  const charSel = document.getElementById("agentCharacterSelect");
  const launchBtn = document.getElementById("agentLaunchBtn");
  const anyAvailable = state.runners.some((r) => r.available);
  const cname = charSel ? charSel.value : "";
  const busy = cname
    ? state.runs.find(
        (r) => r.status === "running" && r.character_name && r.character_name.toLowerCase() === cname.toLowerCase()
      )
    : null;
  if (warnEl) {
    if (busy) {
      warnEl.textContent = `SINGLE-WRITER GUARD: ${cname} already has an active run (${busy.runner_id}). Wait or stop it before launching another.`;
      warnEl.classList.remove("hidden");
    } else {
      warnEl.classList.add("hidden");
    }
  }
  if (launchBtn) {
    launchBtn.disabled = !anyAvailable || Boolean(busy);
  }
  return Boolean(busy);
}

function syncAgentCharacterOptions(characters) {
  const sel = document.getElementById("agentCharacterSelect");
  if (!sel) return;
  const sig = characters
    .filter((ch) => ch.character_name)
    .map((ch) => `${ch.character_name}:${ch.connected ? 1 : 0}`)
    .join("|");
  if (sel.dataset.optionsSig !== sig) {
    const prev = sel.value;
    sel.replaceChildren(el("option", { value: "", text: "(None / Fleet-wide)" }));
    for (const ch of characters) {
      const name = ch.character_name;
      if (!name) continue;
      const label = ch.connected ? `${name} (ONLINE)` : `${name} (offline)`;
      sel.appendChild(el("option", { value: name, text: label }));
    }
    if (prev && Array.from(sel.options).some((o) => o.value === prev)) {
      sel.value = prev;
    }
    sel.dataset.optionsSig = sig;
  }
  checkCharacterBusyWarning();
}

function renderRunners() {
  const strip = document.getElementById("runnersStrip");
  const sel = document.getElementById("agentRunnerSelect");
  if (!strip || !sel) return;

  const prevSelected = sel.value;
  strip.replaceChildren();
  sel.replaceChildren();

  let firstAvailable = "";

  for (const r of state.runners) {
    if (r.available && !firstAvailable) {
      firstAvailable = r.id;
    }
    strip.appendChild(
      el("div", { class: `runner-card ${r.available ? "ready" : ""}`.trim(), title: r.path || "Not found on PATH" }, [
        el("div", { class: "runner-card-top" }, [
          el("span", { class: "runner-name", text: r.label }),
          el("span", {
            class: `badge ${r.available ? "badge-ok" : "badge-muted"}`,
            text: r.available ? "READY" : "NOT FOUND",
          }),
        ]),
        el("div", {
          class: "runner-meta tech",
          text: r.available ? r.version || r.path || r.binary : `${r.binary} not on PATH`,
        }),
      ])
    );

    const opt = el("option", {
      value: r.id,
      text: r.available ? r.label : `${r.label} (not installed)`,
    });
    if (!r.available) opt.disabled = true;
    sel.appendChild(opt);
  }

  if (prevSelected && state.runners.some((r) => r.id === prevSelected && r.available)) {
    sel.value = prevSelected;
  } else if (firstAvailable) {
    sel.value = firstAvailable;
  }
  updateRunnerOptions();
  checkCharacterBusyWarning();
}

function renderPrompts() {
  const sel = document.getElementById("agentPresetSelect");
  const delBtn = document.getElementById("agentDeletePresetBtn");
  if (!sel) return;
  const sig = state.prompts.map((p) => `${p.id}:${p.name}`).join("|");
  if (sel.dataset.promptsSig !== sig) {
    const prev = sel.value;
    sel.replaceChildren(el("option", { value: "", text: "(Custom prompt)" }));
    for (const p of state.prompts) {
      sel.appendChild(el("option", { value: String(p.id), text: p.name }));
    }
    if (prev && state.prompts.some((p) => String(p.id) === prev)) {
      sel.value = prev;
    }
    sel.dataset.promptsSig = sig;
  }
  if (delBtn) delBtn.disabled = !sel.value;
}

function renderRuns() {
  const list = document.getElementById("agentRunsList");
  const empty = document.getElementById("agentRunsEmpty");
  const navBadge = document.getElementById("navCountAgents");
  const countLabel = document.getElementById("agentRunsCountLabel");
  if (!list || !empty) return;

  const runningCount = state.runs.filter((r) => r.status === "running").length;
  if (navBadge) navBadge.textContent = String(runningCount);
  if (countLabel) countLabel.textContent = `${runningCount} running / ${state.runs.length} total`;

  const sig = JSON.stringify({
    sel: state.selectedRunId,
    runs: state.runs.map((r) => [
      r.id,
      r.status,
      r.runner_id,
      r.model || "",
      r.thinking_level || "",
      r.character_name || "",
      Array.isArray(r.mcp_servers) ? r.mcp_servers.length : 0,
      Boolean(r.skip_permissions),
      Boolean(r.ralph_loop),
      Boolean(r.ralph_loop_active),
      r.ralph_restarts || 0,
      r.ralph_last_reason || "",
      r.tokens_in || 0,
      r.tokens_out || 0,
      r.tokens_cached || 0,
      r.tool_calls || 0,
      r.tool_errors || 0,
      Math.round(r.wait_seconds || 0),
      r.pending_decision ? r.pending_decision.question || "1" : "",
    ]),
  });

  if (list.dataset.runsSig !== sig) {
    list.dataset.runsSig = sig;
    list.replaceChildren();
    if (!state.runs.length) {
      empty.classList.remove("hidden");
    } else {
      empty.classList.add("hidden");
      for (const r of state.runs) {
        const tone =
          r.status === "running"
            ? "badge-ok"
            : r.status === "completed"
              ? "badge-info"
              : r.status === "stopped"
                ? "badge-warn"
                : "badge-danger";

        const actionKids = [];
        if (r.status === "running") {
          actionKids.push(
            el("button", {
              class: "btn btn-danger btn-xs",
              type: "button",
              text: "STOP",
              onclick: (ev) => {
                ev.stopPropagation();
                stopAgentRun(r.id);
              },
            })
          );
        }

        const hasTok = (r.tokens_in || 0) > 0 || (r.tokens_out || 0) > 0 || (r.tokens_cached || 0) > 0;
        const loopHealth = fmtRunLoopHealth(r);
        const ralphReasons = Array.isArray(r.ralph_restart_reasons) && r.ralph_restart_reasons.length
          ? r.ralph_restart_reasons.join(" | ")
          : r.ralph_last_reason || "";
        const ralphTitle = [
          r.ralph_stop_reason || "Auto-restarts with same prompt on stop (halts after 3 stops in 5m)",
          ralphReasons ? `Restart reasons: ${ralphReasons}` : "",
        ]
          .filter(Boolean)
          .join(" — ");
        const item = el(
          "div",
          {
            class: `run-item ${r.status === "running" ? "running" : ""} ${state.selectedRunId === r.id ? "selected" : ""}`.trim(),
            onclick: () => selectRun(r.id),
          },
          [
            el("div", { class: "run-item-main" }, [
              el("div", { class: "run-item-top" }, [
                el("span", { class: "badge badge-accent", text: r.runner_id.toUpperCase() }),
                el("span", { class: `badge ${tone}`, text: r.status.toUpperCase() }),
                r.model ? el("span", { class: "badge badge-muted", text: r.model }) : null,
                r.thinking_level ? el("span", { class: "badge badge-muted", text: `THINK:${String(r.thinking_level).toUpperCase()}` }) : null,
                r.pending_decision ? el("span", { class: "badge badge-warn", text: "DECISION" }) : null,
                r.character_name ? el("span", { class: "badge badge-muted", text: r.character_name }) : null,
                Array.isArray(r.mcp_servers) && r.mcp_servers.length
                  ? el("span", {
                      class: "badge badge-info",
                      title: `MCPs: ${r.mcp_servers.join(", ")}`,
                      text: `MCP:${r.mcp_servers.length}`,
                    })
                  : null,
                r.skip_permissions ? el("span", { class: "badge badge-warn", text: "AUTO-APPROVE" }) : null,
                r.ralph_loop
                  ? el("span", {
                      class: `badge ${r.ralph_loop_active ? "badge-info" : "badge-muted"}`,
                      title: ralphTitle,
                      text: r.ralph_loop_active
                        ? (r.ralph_restarts > 0 ? `RALPH #${r.ralph_restarts}` : "RALPH LOOP")
                        : (r.ralph_restarts > 0 ? `RALPH ENDED (${r.ralph_restarts})` : "RALPH ENDED"),
                    })
                  : null,
                hasTok
                  ? el("span", {
                      class: "muted small tech",
                      text: `${fmtTokens(r.tokens_in)} in / ${fmtTokens(r.tokens_out)} out / ${fmtTokens(r.tokens_cached)} cached${
                        (r.tokens_cached || 0) > 0 ? ` (${fmtCacheHitRate(r.tokens_in, r.tokens_cached)} hit)` : ""
                      }`,
                    })
                  : null,
                loopHealth ? el("span", { class: "muted small tech", text: loopHealth }) : null,
                el("span", { class: "muted small tech", text: fmtUtc(r.started_at) }),
              ]),
              el("div", { class: "run-item-prompt", text: r.prompt_name ? `[${r.prompt_name}] ${r.prompt}` : r.prompt }),
            ]),
            el("div", { class: "badge-row" }, actionKids),
          ]
        );
        list.appendChild(item);
      }
    }
  }

  updateStreamToolbar();
  checkCharacterBusyWarning();
}

function updateStreamToolbar() {
  const titleEl = document.getElementById("agentStreamTitle");
  const metaEl = document.getElementById("agentStreamMeta");
  const stopBtn = document.getElementById("agentStopRunBtn");
  const logLink = document.getElementById("agentOpenLogLink");
  const run = state.runs.find((r) => r.id === state.selectedRunId);
  if (!run) {
    if (titleEl) titleEl.textContent = "LIVE STREAM OUTPUT";
    if (metaEl) metaEl.textContent = "Select a run to inspect live NDJSON output";
    if (stopBtn) stopBtn.disabled = true;
    if (logLink) {
      logLink.classList.add("hidden");
      logLink.removeAttribute("href");
    }
    renderReplyPanel(null);
    return;
  }
  if (titleEl) titleEl.textContent = `${run.runner_label} · ${run.status.toUpperCase()}`;
  if (metaEl) {
    const exitPart = run.exit_code !== undefined && run.exit_code !== null ? ` · exit ${run.exit_code}` : "";
    const modelPart = run.model ? ` · model: ${run.model}` : "";
    const thinkPart = run.thinking_level ? ` · thinking: ${run.thinking_level}` : "";
    const ralphPart = run.ralph_loop
      ? run.ralph_loop_active
        ? ` · ralph: ACTIVE (${run.ralph_restarts || 0} restarts${run.ralph_last_reason ? `; last: ${run.ralph_last_reason}` : ""})`
        : ` · ralph: ENDED${run.ralph_stop_reason ? ` (${run.ralph_stop_reason})` : ""}`
      : "";
    const tokPart =
      (run.tokens_in || 0) > 0 || (run.tokens_out || 0) > 0 || (run.tokens_cached || 0) > 0
        ? ` · tokens: ${fmtTokens(run.tokens_in)} in / ${fmtTokens(run.tokens_out)} out / ${fmtTokens(run.tokens_cached)} cached${
            (run.tokens_cached || 0) > 0 ? ` (${fmtCacheHitRate(run.tokens_in, run.tokens_cached)} hit)` : ""
          }`
        : "";
    const loopHealth = fmtRunLoopHealth(run);
    const healthPart = loopHealth ? ` · ${loopHealth}` : "";
    const mcpPart =
      Array.isArray(run.mcp_servers) && run.mcp_servers.length
        ? ` · mcps: ${run.mcp_servers.join(", ")}`
        : "";
    const logPart = run.log_path ? ` · log: ${run.log_path}` : "";
    metaEl.textContent = `${run.command_preview}${modelPart}${thinkPart}${ralphPart}${mcpPart} · cwd: ${run.working_dir}${exitPart}${tokPart}${healthPart}${logPart}`;
  }
  if (logLink) {
    if (run.log_path) {
      logLink.href = `/api/runs/${encodeURIComponent(run.id)}/log`;
      logLink.classList.remove("hidden");
    } else {
      logLink.classList.add("hidden");
      logLink.removeAttribute("href");
    }
  }
  if (stopBtn) stopBtn.disabled = run.status !== "running";
  renderReplyPanel(run);
}

function renderReplyPanel(run) {
  const panel = document.getElementById("agentReplyPanel");
  const decBanner = document.getElementById("agentDecisionBanner");
  const decSource = document.getElementById("agentDecisionSource");
  const decQuestion = document.getElementById("agentDecisionQuestion");
  const decOpts = document.getElementById("agentDecisionOptions");
  const hintEl = document.getElementById("agentReplyHint");
  const inputEl = document.getElementById("agentReplyInput");
  const sendBtn = document.getElementById("agentReplySendBtn");
  const errEl = document.getElementById("agentReplyError");
  if (!panel) return;

  if (!run || run.status === "running") {
    panel.dataset.replySig = "";
    panel.classList.add("hidden");
    if (errEl) errEl.classList.add("hidden");
    return;
  }
  const replySig = JSON.stringify([
    run.id,
    run.status,
    run.turn_count || 1,
    run.session_id || "",
    Boolean(run.can_resume),
    run.pending_decision || null,
  ]);
  if (panel.dataset.replySig === replySig) {
    return;
  }
  panel.dataset.replySig = replySig;
  panel.classList.remove("hidden");
  if (sendBtn) sendBtn.disabled = false;
  if (inputEl) inputEl.disabled = false;

  if (hintEl) {
    if (run.session_id && run.can_resume) {
      const shortId = run.session_id.length > 10 ? run.session_id.slice(0, 10) : run.session_id;
      hintEl.textContent = `Resumes session ${shortId} (turn ${run.turn_count || 1})`;
    } else {
      hintEl.textContent = `Context follow-up (turn ${run.turn_count || 1})`;
    }
  }

  const dec = run.pending_decision;
  if (dec && decBanner && decQuestion && decOpts) {
    decBanner.classList.remove("hidden");
    if (decSource) {
      decSource.textContent = String(dec.source || "decision").replace(/_/g, " ").toUpperCase();
    }
    decQuestion.textContent = dec.question || "Agent requested a decision.";
    decOpts.replaceChildren();
    const opts = Array.isArray(dec.options) && dec.options.length ? dec.options : ["Yes", "No"];
    for (const opt of opts) {
      const low = String(opt).toLowerCase();
      const cls =
        low === "yes" || low === "approve" || low === "proceed"
          ? "btn btn-primary btn-xs"
          : low === "no" || low === "cancel" || low === "deny"
            ? "btn btn-danger btn-xs"
            : "btn btn-xs";
      decOpts.appendChild(
        el("button", {
          class: cls,
          type: "button",
          text: opt,
          onclick: () => sendAgentReply(run.id, opt),
        })
      );
    }
  } else if (decBanner) {
    decBanner.classList.add("hidden");
  }
}

function makeTrackedDetails(key, defaultOpen, className, summaryNodes, bodyNodes) {
  const isOpen = state.detailOverrides.has(key) ? state.detailOverrides.get(key) : defaultOpen;
  const details = el("details", { class: className }, [
    el("summary", {}, summaryNodes),
    ...bodyNodes,
  ]);
  if (isOpen) details.open = true;
  details.addEventListener("toggle", () => {
    state.detailOverrides.set(key, details.open);
  });
  return details;
}

function buildJsonTree(val, keyLabel = null, depth = 0) {
  const prefix = keyLabel !== null ? [el("span", { class: "json-key", text: `${keyLabel}: ` })] : [];
  if (val === null || val === undefined) {
    return el("div", { class: "json-leaf" }, [...prefix, el("span", { class: "json-null", text: "null" })]);
  }
  if (typeof val === "string") {
    return el("div", { class: "json-leaf" }, [...prefix, el("span", { class: "json-str", text: JSON.stringify(val) })]);
  }
  if (typeof val === "number") {
    return el("div", { class: "json-leaf" }, [...prefix, el("span", { class: "json-num", text: String(val) })]);
  }
  if (typeof val === "boolean") {
    return el("div", { class: "json-leaf" }, [...prefix, el("span", { class: "json-bool", text: String(val) })]);
  }
  if (depth >= 8) {
    return el("div", { class: "json-leaf" }, [...prefix, el("span", { class: "muted", text: JSON.stringify(val) })]);
  }

  const isArr = Array.isArray(val);
  const entries = isArr ? val.map((v, i) => [String(i), v]) : Object.entries(val);
  if (entries.length === 0) {
    return el("div", { class: "json-leaf" }, [...prefix, el("span", { class: "muted", text: isArr ? "[]" : "{}" })]);
  }

  const badgeText = isArr ? `[${entries.length}]` : `{${entries.length}}`;
  const details = el("details", { class: "json-node-details" }, [
    el("summary", {}, [...prefix, el("span", { class: "muted", text: badgeText })]),
    el(
      "div",
      { class: "json-node-children" },
      entries.map(([k, v]) => buildJsonTree(v, isArr ? `[${k}]` : k, depth + 1))
    ),
  ]);
  if (depth === 0) details.open = true;
  return details;
}

function fmtBytes(str) {
  const bytes = new Blob([str]).size;
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1)} KB`;
}

function renderRunStream() {
  const out = document.getElementById("agentStreamOutput");
  if (!out) return;
  out.replaceChildren();

  if (!state.selectedRunId) {
    out.appendChild(el("div", { class: "muted small", text: "No run selected." }));
    return;
  }

  if (state.rawJsonMode) {
    for (const ev of state.runEvents) {
      const payload = ev.raw !== undefined ? JSON.stringify(ev.raw) : JSON.stringify(ev);
      out.appendChild(el("pre", { class: "stream-raw-line", text: payload }));
    }
  } else {
    let textBuf = "";
    let thinkBuf = "";
    const flushText = () => {
      if (textBuf) {
        out.appendChild(el("pre", { class: "stream-text", text: textBuf }));
        textBuf = "";
      }
    };
    const flushThink = () => {
      if (thinkBuf) {
        out.appendChild(el("div", { class: "stream-thinking", text: `THINKING: ${thinkBuf}` }));
        thinkBuf = "";
      }
    };

    for (const ev of state.runEvents) {
      if (ev.kind === "text") {
        flushThink();
        if (ev.delta) {
          textBuf += ev.text || "";
        } else {
          if (textBuf) textBuf += "\n";
          textBuf += ev.text || "";
        }
        continue;
      }
      if (ev.kind === "thinking") {
        flushText();
        if (ev.delta) {
          thinkBuf += ev.text || "";
        } else {
          if (thinkBuf) thinkBuf += "\n";
          thinkBuf += ev.text || "";
        }
        continue;
      }

      flushText();
      flushThink();

      const stepBadge =
        ev.step_index !== undefined && ev.step_index !== null
          ? el("span", { class: "badge badge-muted", text: `#${ev.step_index}` })
          : null;
      const durBadge =
        ev.duration_seconds && ev.duration_seconds > 0
          ? el("span", { class: "badge badge-muted", text: `${fmtNum(ev.duration_seconds, 1)}s` })
          : null;

      if (ev.kind === "tool_start") {
        const argsStr = ev.tool_args ? JSON.stringify(ev.tool_args, null, 2) : "";
        const lineCount = argsStr ? argsStr.split("\n").length : 0;
        const isShortArgs = Boolean(argsStr) && lineCount <= 3 && argsStr.length <= 180;
        const headRight = [durBadge, ev.tool_id && !stepBadge ? el("span", { class: "muted", text: ev.tool_id }) : null].filter(Boolean);

        const kids = [
          el("div", { class: "stream-tool-head" }, [
            el("div", { class: "badge-row" }, [
              stepBadge,
              el("span", { class: "badge badge-info", text: "RUN" }),
              el("span", { text: ev.tool_name || "tool" }),
              ev.summary ? el("span", { class: "stream-tool-summary", text: ev.summary }) : null,
            ]),
            el("div", { class: "badge-row" }, headRight),
          ]),
        ];
        if (argsStr) {
          kids.push(
            makeTrackedDetails(
              `${state.selectedRunId}:${ev.seq}:args`,
              isShortArgs,
              "stream-details",
              [el("span", { text: `Parameters (${lineCount} lines · ${fmtBytes(argsStr)})` })],
              [el("pre", { class: "stream-tool-body", text: argsStr })]
            )
          );
        }
        out.appendChild(el("div", { class: "stream-tool" }, kids));
      } else if (ev.kind === "tool_end") {
        const outText = ev.text || "";
        const lineCount = outText ? outText.split("\n").length : 0;
        const isShortOut = !outText || (lineCount <= 2 && outText.length <= 180);

        const kids = [
          el("div", { class: "stream-tool-head" }, [
            el("div", { class: "badge-row" }, [
              stepBadge,
              el("span", {
                class: `badge ${ev.is_error ? "badge-danger" : "badge-ok"}`,
                text: ev.is_error ? "ERROR" : "DONE",
              }),
              el("span", { text: ev.tool_name || "tool" }),
              ev.summary ? el("span", { class: "stream-tool-summary", text: ev.summary }) : null,
            ]),
            el("div", { class: "badge-row" }, [durBadge].filter(Boolean)),
          ]),
        ];
        if (outText) {
          if (isShortOut) {
            kids.push(el("pre", { class: "stream-tool-body", text: outText }));
          } else {
            kids.push(
              makeTrackedDetails(
                `${state.selectedRunId}:${ev.seq}:out`,
                false,
                "stream-details",
                [el("span", { text: `Output (${lineCount} lines · ${fmtBytes(outText)})` })],
                [el("pre", { class: "stream-tool-body", text: outText })]
              )
            );
          }
        }
        out.appendChild(el("div", { class: `stream-tool ${ev.is_error ? "error" : ""}`.trim() }, kids));
      } else if (ev.kind === "user_reply") {
        out.appendChild(el("div", { class: "stream-user-reply", text: `OPERATOR REPLY: ${ev.text || ""}` }));
      } else if (ev.kind === "alert_steer") {
        out.appendChild(
          el("div", { class: "stream-alert-steer" }, [
            el("div", {
              class: "stream-alert-steer-head",
              text: `IMPERATIVE ALERT STEER${ev.summary ? ` · ${ev.summary}` : ""}`,
            }),
            el("div", { text: ev.text || "" }),
          ])
        );
      } else if (ev.kind === "stderr" || ev.kind === "error") {
        out.appendChild(el("div", { class: "stream-error", text: ev.text || "Error" }));
      } else if (ev.kind === "result") {
        out.appendChild(
          el("div", { class: `badge ${ev.is_error ? "badge-danger" : "badge-ok"}`, text: ev.text || "RESULT" })
        );
      } else if (ev.kind === "status") {
        out.appendChild(
          el("div", { class: ev.is_error ? "stream-status error" : "stream-status" }, [
            stepBadge,
            el("span", { text: ev.text || "" }),
            ev.summary ? el("span", { class: "muted", text: `(${ev.summary})` }) : null,
          ])
        );
      } else if (ev.raw !== undefined) {
        const keyCount =
          ev.raw && typeof ev.raw === "object" && !Array.isArray(ev.raw)
            ? `{${Object.keys(ev.raw).length} keys}`
            : Array.isArray(ev.raw)
              ? `[${ev.raw.length}]`
              : "";
        out.appendChild(
          makeTrackedDetails(
            `${state.selectedRunId}:${ev.seq}:raw`,
            false,
            "stream-details json-tree-card",
            [
              stepBadge,
              el("span", { class: "badge badge-muted", text: "JSON" }),
              el("span", { text: ev.text || "stanza" }),
              keyCount ? el("span", { class: "muted", text: keyCount }) : null,
              ev.at ? el("span", { class: "muted", text: fmtUtc(ev.at) }) : null,
            ],
            [el("div", { class: "json-tree-body" }, [buildJsonTree(ev.raw)])]
          )
        );
      }
    }
    flushText();
    flushThink();
  }

  if (state.autoScroll) {
    out.scrollTop = out.scrollHeight;
  }
}

function closeRunStream() {
  if (state.runStreamRetryTimer) {
    clearTimeout(state.runStreamRetryTimer);
    state.runStreamRetryTimer = null;
  }
  if (state.runEventSource) {
    state.runEventSource.close();
    state.runEventSource = null;
  }
}

function scheduleRenderRunStream() {
  if (state.runStreamRenderRaf) return;
  if (typeof requestAnimationFrame === "function") {
    state.runStreamRenderRaf = requestAnimationFrame(() => {
      state.runStreamRenderRaf = 0;
      renderRunStream();
    });
  } else {
    renderRunStream();
  }
}

function connectRunStream(runId, afterSeq = 0) {
  closeRunStream();
  if (!runId || state.selectedRunId !== runId) return;

  const qs = afterSeq > 0 ? `?after=${encodeURIComponent(String(afterSeq))}` : "";
  const es = new EventSource(`/api/runs/${encodeURIComponent(runId)}/stream${qs}`);
  state.runEventSource = es;

  es.addEventListener("init", () => {
    if (state.runEventSource !== es) return;
    state.runStreamRetries = 0;
    updateStreamToolbar();
  });

  es.addEventListener("chunk", (ev) => {
    if (state.runEventSource !== es || state.selectedRunId !== runId) return;
    try {
      const parsed = JSON.parse(ev.data);
      if (!state.runEventSeqSet.has(parsed.seq)) {
        state.runEventSeqSet.add(parsed.seq);
        state.runEvents.push(parsed);
      }
      scheduleRenderRunStream();
    } catch {
      // ignore malformed chunk
    }
  });

  es.addEventListener("done", (ev) => {
    if (state.runEventSource !== es) return;
    try {
      const finalRun = JSON.parse(ev.data);
      if (finalRun && finalRun.id) {
        const idx = state.runs.findIndex((r) => r.id === finalRun.id);
        if (idx >= 0) state.runs[idx] = finalRun;
      }
    } catch {
      // ignore malformed done payload
    }
    closeRunStream();
    renderRuns();
    scheduleSSERefresh("runs", loadRuns, 200);
  });

  es.onerror = () => {
    if (state.runEventSource !== es) return;
    closeRunStream();
    const cur = state.runs.find((r) => r.id === runId);
    if (!cur || cur.status !== "running" || state.selectedRunId !== runId) {
      return;
    }
    if (state.runStreamRetries >= 5) {
      return;
    }
    state.runStreamRetries += 1;
    const delay = Math.min(1000 * state.runStreamRetries, 5000);
    state.runStreamRetryTimer = setTimeout(async () => {
      state.runStreamRetryTimer = null;
      if (state.selectedRunId !== runId) return;
      await loadRuns();
      const latest = state.runs.find((r) => r.id === runId);
      if (!latest || latest.status !== "running" || state.selectedRunId !== runId) {
        return;
      }
      const lastSeq = state.runEvents.length ? state.runEvents[state.runEvents.length - 1].seq || 0 : 0;
      connectRunStream(runId, lastSeq);
    }, delay);
  };
}

function selectRun(runId) {
  state.selectedRunId = runId;
  state.runEvents = [];
  state.runEventSeqSet = new Set();
  state.runStreamRetries = 0;
  state.detailOverrides = new Map();
  closeRunStream();
  const run = state.runs.find((r) => r.id === runId);
  const skipCb = document.getElementById("agentReplySkipPerm");
  if (skipCb && run) {
    skipCb.checked = Boolean(run.skip_permissions);
  }
  renderRuns();
  renderRunStream();
  connectRunStream(runId, 0);
}

async function sendAgentReply(runId, message) {
  const errEl = document.getElementById("agentReplyError");
  const inputEl = document.getElementById("agentReplyInput");
  const sendBtn = document.getElementById("agentReplySendBtn");
  const skipCb = document.getElementById("agentReplySkipPerm");
  if (errEl) errEl.classList.add("hidden");

  const msg = String(message || "").trim();
  if (!msg) return;

  if (sendBtn) sendBtn.disabled = true;
  if (inputEl) inputEl.disabled = true;
  try {
    const payload = {
      message: msg,
      skip_permissions: skipCb ? skipCb.checked : undefined,
    };
    const updated = await fetchJSON(`/api/runs/${encodeURIComponent(runId)}/reply`, {
      method: "POST",
      body: JSON.stringify(payload),
    });
    const idx = state.runs.findIndex((r) => r.id === runId);
    if (idx >= 0) state.runs[idx] = updated;
    if (state.overview) {
      renderCharacters(state.overview.characters || [], state.overview.pairings || []);
    }
    if (inputEl) inputEl.value = "";
    const lastSeq = state.runEvents.length ? state.runEvents[state.runEvents.length - 1].seq || 0 : 0;
    renderRuns();
    connectRunStream(runId, lastSeq);
    showToast(`SENT REPLY TO ${updated.runner_id.toUpperCase()}`);
  } catch (err) {
    if (errEl) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    }
    if (sendBtn) sendBtn.disabled = false;
    if (inputEl) inputEl.disabled = false;
  }
}

async function loadRunners(refresh = false) {
  try {
    const data = await fetchJSON(`/api/runners${refresh ? "?refresh=1" : ""}`);
    state.runners = data.runners || [];
    state.defaultCwd = data.default_cwd || "";
    const cwdInput = document.getElementById("agentWorkDirInput");
    if (cwdInput && !cwdInput.value.trim() && state.defaultCwd) {
      cwdInput.value = state.defaultCwd;
    }
    renderRunners();
  } catch (err) {
    console.error("Failed to load runners:", err);
  }
}

async function loadPrompts() {
  try {
    const data = await fetchJSON("/api/prompts");
    state.prompts = data.prompts || [];
    renderPrompts();
  } catch (err) {
    console.error("Failed to load prompts:", err);
  }
}

const _loadRunsCoalesced = makeCoalescedLoader("runs", async () => {
  try {
    const data = await fetchJSON("/api/runs");
    state.runs = data.runs || [];
    if (state.overview) {
      renderCharacters(state.overview.characters || [], state.overview.pairings || []);
    }
    if (state.selectedRunId && !state.runs.some((r) => r.id === state.selectedRunId)) {
      closeRunStream();
      state.selectedRunId = null;
      state.runEvents = [];
      state.runEventSeqSet = new Set();
      if (!state.runs.length) {
        renderRunStream();
      }
    }
    if (!state.selectedRunId && state.runs.length) {
      selectRun(state.runs[0].id);
      return;
    }
    renderRuns();
  } catch (err) {
    console.error("Failed to load runs:", err);
  }
});

async function loadRuns() {
  return _loadRunsCoalesced();
}

async function stopAgentRun(runId) {
  try {
    await fetchJSON(`/api/runs/${encodeURIComponent(runId)}/stop`, { method: "POST" });
    showToast(`STOP SIGNAL SENT TO ${runId}`);
    await loadRuns();
  } catch (err) {
    showToast(`STOP FAILED: ${err.message}`);
  }
}

function setupAgentRunnerControls() {
  const rescanBtn = document.getElementById("rescanRunnersBtn");
  const runnerSel = document.getElementById("agentRunnerSelect");
  const charSel = document.getElementById("agentCharacterSelect");
  const presetSel = document.getElementById("agentPresetSelect");
  const presetNameInput = document.getElementById("agentPresetName");
  const promptInput = document.getElementById("agentPromptInput");
  const savePresetBtn = document.getElementById("agentSavePresetBtn");
  const resetPresetsBtn = document.getElementById("agentResetPresetsBtn");
  const delPresetBtn = document.getElementById("agentDeletePresetBtn");
  const form = document.getElementById("agentLaunchForm");
  const rawToggle = document.getElementById("agentRawToggle");
  const autoScrollToggle = document.getElementById("agentAutoScrollToggle");
  const stopBtn = document.getElementById("agentStopRunBtn");

  if (!form) return;

  rescanBtn.addEventListener("click", async () => {
    rescanBtn.disabled = true;
    rescanBtn.textContent = "SCANNING...";
    await loadRunners(true);
    rescanBtn.disabled = false;
    rescanBtn.textContent = "RE-SCAN CLIS";
    showToast("CLI RUNNER DETECTION COMPLETE");
  });

  runnerSel.addEventListener("change", updateRunnerOptions);
  const modelSel = document.getElementById("agentModelSelect");
  if (modelSel) modelSel.addEventListener("change", updateThinkingOptions);
  charSel.addEventListener("change", checkCharacterBusyWarning);

  presetSel.addEventListener("change", () => {
    const id = presetSel.value;
    delPresetBtn.disabled = !id;
    const p = state.prompts.find((x) => String(x.id) === id);
    if (p) {
      promptInput.value = p.prompt;
      presetNameInput.value = p.name;
      if (p.default_runner && state.runners.some((r) => r.id === p.default_runner && r.available)) {
        runnerSel.value = p.default_runner;
        updateRunnerOptions();
      }
    }
  });

  savePresetBtn.addEventListener("click", async () => {
    const errEl = document.getElementById("agentFormError");
    errEl.classList.add("hidden");
    const name = presetNameInput.value.trim();
    const prompt = promptInput.value.trim();
    if (!name || !prompt) {
      errEl.textContent = "Provide both a Preset Name and Prompt text to save.";
      errEl.classList.remove("hidden");
      return;
    }
    const existing = state.prompts.find((p) => p.name.toLowerCase() === name.toLowerCase());
    savePresetBtn.disabled = true;
    try {
      let saved;
      if (existing) {
        saved = await fetchJSON(`/api/prompts/${existing.id}`, {
          method: "PUT",
          body: JSON.stringify({ name, prompt, default_runner: runnerSel.value }),
        });
      } else {
        saved = await fetchJSON("/api/prompts", {
          method: "POST",
          body: JSON.stringify({ name, prompt, default_runner: runnerSel.value }),
        });
      }
      await loadPrompts();
      presetSel.value = String(saved.id);
      delPresetBtn.disabled = false;
      showToast(`SAVED PRESET "${saved.name}"`);
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      savePresetBtn.disabled = false;
    }
  });

  delPresetBtn.addEventListener("click", async () => {
    const id = presetSel.value;
    if (!id) return;
    delPresetBtn.disabled = true;
    try {
      await fetchJSON(`/api/prompts/${id}`, { method: "DELETE" });
      presetSel.value = "";
      presetNameInput.value = "";
      await loadPrompts();
      showToast("DELETED PROMPT PRESET");
    } catch (err) {
      showToast(`DELETE PRESET FAILED: ${err.message}`);
    } finally {
      delPresetBtn.disabled = !presetSel.value;
    }
  });

  if (resetPresetsBtn) {
    resetPresetsBtn.addEventListener("click", async () => {
      if (
        !window.confirm(
          "Reset built-in starter prompt presets to their latest defaults?\n\nAny custom presets you created will be kept."
        )
      ) {
        return;
      }
      resetPresetsBtn.disabled = true;
      try {
        await fetchJSON("/api/prompts/reset", { method: "POST", body: "{}" });
        await loadPrompts();
        const selected = state.prompts.find((p) => String(p.id) === presetSel.value);
        if (selected) {
          promptInput.value = selected.prompt;
          presetNameInput.value = selected.name;
        }
        showToast("RESET BUILT-IN PROMPT PRESETS TO DEFAULTS");
      } catch (err) {
        showToast(`RESET PRESETS FAILED: ${err.message}`);
      } finally {
        resetPresetsBtn.disabled = false;
      }
    });
  }

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const errEl = document.getElementById("agentFormError");
    const launchBtn = document.getElementById("agentLaunchBtn");
    errEl.classList.add("hidden");
    if (checkCharacterBusyWarning()) {
      return;
    }

    const selectedPreset = state.prompts.find((p) => String(p.id) === presetSel.value);
    const modelSelEl = document.getElementById("agentModelSelect");
    const thinkSel = document.getElementById("agentThinkingSelect");
    const ralphCb = document.getElementById("agentRalphLoopCheckbox");
    const payload = {
      runner_id: runnerSel.value,
      character_name: charSel.value,
      prompt: promptInput.value.trim(),
      prompt_name: selectedPreset ? selectedPreset.name : presetNameInput.value.trim(),
      working_dir: document.getElementById("agentWorkDirInput").value.trim(),
      skip_permissions: document.getElementById("agentSkipPermCheckbox").checked,
      ralph_loop: Boolean(ralphCb && ralphCb.checked),
      model: modelSelEl && !modelSelEl.disabled ? modelSelEl.value : "",
      thinking_level: thinkSel && !thinkSel.disabled ? thinkSel.value : "",
    };

    launchBtn.disabled = true;
    try {
      const created = await fetchJSON("/api/runs", {
        method: "POST",
        body: JSON.stringify(payload),
      });
      showToast(`LAUNCHED ${created.runner_id.toUpperCase()} RUN`);
      await loadRuns();
      selectRun(created.id);
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      checkCharacterBusyWarning();
    }
  });

  rawToggle.addEventListener("change", () => {
    state.rawJsonMode = rawToggle.checked;
    renderRunStream();
  });
  autoScrollToggle.addEventListener("change", () => {
    state.autoScroll = autoScrollToggle.checked;
  });
  stopBtn.addEventListener("click", () => {
    if (state.selectedRunId) stopAgentRun(state.selectedRunId);
  });

  const replyForm = document.getElementById("agentReplyForm");
  if (replyForm) {
    replyForm.addEventListener("submit", (e) => {
      e.preventDefault();
      if (!state.selectedRunId) return;
      const inputEl = document.getElementById("agentReplyInput");
      if (inputEl && inputEl.value.trim()) {
        sendAgentReply(state.selectedRunId, inputEl.value);
      }
    });
  }

  const manageMcpsBtn = document.getElementById("agentManageMcpsBtn");
  if (manageMcpsBtn) {
    manageMcpsBtn.addEventListener("click", () => switchTab("mcps"));
  }
}

/* --------------------------------------------------------------------------
 * MCP Servers Tab & Agent Runner MCP Summary
 * -------------------------------------------------------------------------- */

function maskUrlSecrets(rawUrl) {
  const s = String(rawUrl || "").trim();
  if (!s) return "";
  try {
    const u = new URL(s);
    if (!u.search) return u.toString();
    const params = [];
    for (const [k] of u.searchParams.entries()) {
      params.push(`${k}=***`);
    }
    return `${u.origin}${u.pathname}?${params.join("&")}${u.hash || ""}`;
  } catch {
    return s;
  }
}

function parseKeyValueLines(text, sep) {
  const out = {};
  const lines = String(text || "").split(/\r?\n/);
  for (const raw of lines) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const idx = line.indexOf(sep);
    if (idx <= 0) {
      throw new Error(`Invalid line ${JSON.stringify(line)}: expected KEY${sep}VALUE`);
    }
    const k = line.slice(0, idx).trim();
    const v = line.slice(idx + 1).trim();
    if (!k) {
      throw new Error(`Empty key in line ${JSON.stringify(line)}`);
    }
    out[k] = v;
  }
  return out;
}

function formatKeyValueLines(obj, sep) {
  if (!obj || typeof obj !== "object") return "";
  return Object.entries(obj)
    .map(([k, v]) => `${k}${sep}${v}`)
    .join("\n");
}

function toggleMcpTransportFields() {
  const tr = document.getElementById("mcpTransport");
  const stdioBox = document.getElementById("mcpStdioFields");
  const remoteBox = document.getElementById("mcpRemoteFields");
  if (!tr || !stdioBox || !remoteBox) return;
  const isRemote = tr.value === "http" || tr.value === "sse";
  stdioBox.classList.toggle("hidden", isRemote);
  remoteBox.classList.toggle("hidden", !isRemote);
}

function populateMcpForm(srv) {
  document.getElementById("mcpId").value = String(srv.id);
  document.getElementById("mcpName").value = srv.name || "";
  document.getElementById("mcpTransport").value = srv.transport || "stdio";
  document.getElementById("mcpCommand").value = srv.command || "";
  document.getElementById("mcpArgs").value = Array.isArray(srv.args) ? srv.args.join("\n") : "";
  document.getElementById("mcpCwd").value = srv.cwd || "";
  document.getElementById("mcpEnv").value = formatKeyValueLines(srv.env, "=");
  document.getElementById("mcpUrl").value = srv.url || "";
  document.getElementById("mcpHeaders").value = formatKeyValueLines(srv.headers, ": ");
  document.getElementById("mcpDescription").value = srv.description || "";
  document.getElementById("mcpEnabled").checked = Boolean(srv.enabled);
  document.getElementById("mcpFormTitle").textContent = `EDIT MCP SERVER #${srv.id}`;
  document.getElementById("mcpSubmitBtn").textContent = "UPDATE MCP SERVER";
  document.getElementById("mcpCancelEditBtn").classList.remove("hidden");
  document.getElementById("mcpFormError").classList.add("hidden");
  toggleMcpTransportFields();
  document.getElementById("mcpName").focus();
}

function resetMcpForm() {
  const form = document.getElementById("mcpForm");
  if (form) form.reset();
  document.getElementById("mcpId").value = "";
  document.getElementById("mcpTransport").value = "stdio";
  document.getElementById("mcpEnabled").checked = true;
  document.getElementById("mcpFormTitle").textContent = "ADD MCP SERVER";
  document.getElementById("mcpSubmitBtn").textContent = "SAVE MCP SERVER";
  document.getElementById("mcpCancelEditBtn").classList.add("hidden");
  document.getElementById("mcpFormError").classList.add("hidden");
  toggleMcpTransportFields();
}

function setArsenalMcpError(message) {
  const errEl = document.getElementById("arsenalMcpError");
  if (!errEl) return;
  errEl.textContent = message || "";
  errEl.classList.toggle("hidden", !message);
}

async function refreshArsenalMcpConnection() {
  const statusEl = document.getElementById("arsenalMcpStatus");
  const connectBtn = document.getElementById("arsenalMcpConnectBtn");
  const disconnectBtn = document.getElementById("arsenalMcpDisconnectBtn");
  if (!statusEl || !connectBtn || !disconnectBtn) return false;

  const info = await fetchJSON("/api/arsenal/mcp/connection").catch((error) => {
    if (error.status === 503) return null;
    throw error;
  });
  state.arsenalMcp = info;

  if (!info) {
    statusEl.textContent = "Reapers Arsenal MCP is unavailable (Arsenal origin not configured).";
    connectBtn.classList.add("hidden");
    disconnectBtn.classList.add("hidden");
    return false;
  }

  if (info.connected) {
    const scopeDesc = info.can_write ? "read and write" : "read only";
    const overrideNote = info.overridden
      ? " Overridden by a manual reapers-arsenal entry below."
      : " Auto-injected into every Agent Runner session.";
    statusEl.textContent = `Connected to ${info.endpoint} (${scopeDesc}).${overrideNote}`;
    connectBtn.textContent = "ENABLE WRITE ACCESS";
    connectBtn.classList.toggle("hidden", Boolean(info.can_write));
    disconnectBtn.classList.remove("hidden");
    return true;
  }

  statusEl.textContent = `Not connected to ${info.endpoint}. Connect once to inject Reapers Arsenal intel tools into every Agent Runner session (tokens refresh automatically in memory).`;
  connectBtn.textContent = "CONNECT REAPERS ARSENAL MCP";
  connectBtn.classList.remove("hidden");
  disconnectBtn.classList.add("hidden");
  return false;
}

async function connectArsenalMcp() {
  const connectBtn = document.getElementById("arsenalMcpConnectBtn");
  setArsenalMcpError("");
  if (connectBtn) connectBtn.disabled = true;
  try {
    const { authorization_url } = await fetchJSON("/api/arsenal/mcp/connection", {
      method: "POST",
      body: JSON.stringify({ write: true }),
    });
    window.location.assign(authorization_url);
  } catch (err) {
    setArsenalMcpError(err.message);
    if (connectBtn) connectBtn.disabled = false;
  }
}

async function disconnectArsenalMcp() {
  const disconnectBtn = document.getElementById("arsenalMcpDisconnectBtn");
  setArsenalMcpError("");
  if (disconnectBtn) disconnectBtn.disabled = true;
  try {
    await fetchJSON("/api/arsenal/mcp/connection", { method: "DELETE" });
    showToast("DISCONNECTED REAPERS ARSENAL MCP");
  } catch (err) {
    setArsenalMcpError(err.message);
  } finally {
    if (disconnectBtn) disconnectBtn.disabled = false;
    await refreshArsenalMcpConnection().catch(() => {});
    await loadMcps();
  }
}

async function loadMcps() {
  try {
    const [data] = await Promise.all([
      fetchJSON("/api/mcps"),
      refreshArsenalMcpConnection().catch(() => false),
    ]);
    state.mcps = data.mcps || [];
    state.managedMcps = data.managed || [];
    renderMcps();
    renderAgentMcpSummary();
  } catch (err) {
    console.error("Failed to load MCP servers:", err);
  }
}

async function toggleMcpEnabled(srv) {
  try {
    await fetchJSON(`/api/mcps/${srv.id}`, {
      method: "PUT",
      body: JSON.stringify({ enabled: !srv.enabled }),
    });
    showToast(`${srv.enabled ? "DISABLED" : "ENABLED"} MCP "${srv.name}"`);
    await loadMcps();
  } catch (err) {
    showToast(`MCP UPDATE FAILED: ${err.message}`);
  }
}

function renderAgentMcpSummary() {
  const chipsEl = document.getElementById("agentMcpSummaryChips");
  const noteEl = document.getElementById("agentMcpNote");
  if (!chipsEl || !noteEl) return;

  const managedEnabled = state.managedMcps.filter((m) => m.enabled);
  const enabled = state.mcps.filter((m) => m.enabled);
  const totalActive = managedEnabled.length + enabled.length;

  chipsEl.replaceChildren();
  if (!totalActive) {
    chipsEl.appendChild(el("span", { class: "muted small", text: "None configured/enabled in MCPS tab." }));
  } else {
    for (const m of managedEnabled) {
      const endpointDesc =
        (m.transport || "stdio") === "stdio"
          ? [m.command, ...(m.args || [])].filter(Boolean).join(" ")
          : maskUrlSecrets(m.url || "");
      const titleParts = [endpointDesc, m.description].filter(Boolean).join(" — ");
      chipsEl.appendChild(
        el("span", {
          class: "chip tech",
          title: titleParts || m.name,
          text: `${m.name} (AUTO · ${(m.transport || "stdio").toUpperCase()})`,
        })
      );
    }
    for (const m of enabled) {
      chipsEl.appendChild(
        el("span", {
          class: "chip tech",
          title: m.description || (m.transport === "stdio" ? m.command : maskUrlSecrets(m.url)),
          text: `${m.name} (${m.transport.toUpperCase()})`,
        })
      );
    }
  }

  const info = getSelectedRunnerInfo();
  if (totalActive && info && info.mcp_note) {
    noteEl.textContent = info.mcp_note;
  } else if (totalActive) {
    noteEl.textContent = `${totalActive} active server${totalActive === 1 ? "" : "s"} will be injected on launch & resume.`;
  } else {
    noteEl.textContent = "Add servers in the MCPS tab to make them available to launched agents.";
  }
}

function renderMcps() {
  const listEl = document.getElementById("mcpsList");
  const emptyEl = document.getElementById("mcpsEmpty");
  const navCount = document.getElementById("navCountMcps");
  const searchEl = document.getElementById("mcpSearch");
  const statusEl = document.getElementById("mcpFilterStatus");

  const enabledUserCount = state.mcps.filter((m) => m.enabled).length;
  const enabledManagedCount = state.managedMcps.filter((m) => m.enabled).length;
  const totalCount = state.mcps.length + state.managedMcps.length;
  if (navCount) {
    navCount.textContent = `${enabledUserCount + enabledManagedCount}/${totalCount}`;
  }
  if (!listEl || !emptyEl) return;

  const q = searchEl ? searchEl.value.trim().toLowerCase() : "";
  const statusFilter = statusEl ? statusEl.value : "all";

  const filteredManaged = state.managedMcps.filter((m) => {
    if (statusFilter === "enabled" && !m.enabled) return false;
    if (statusFilter === "disabled" && m.enabled) return false;
    if (!q) return true;
    const hay = [
      m.name,
      m.transport,
      m.command,
      (m.args || []).join(" "),
      m.url,
      m.origin,
      Array.isArray(m.scopes) ? m.scopes.join(" ") : "",
      m.program,
      m.description,
      "managed auto",
    ]
      .join(" ")
      .toLowerCase();
    return hay.includes(q);
  });

  const filtered = state.mcps.filter((m) => {
    if (statusFilter === "enabled" && !m.enabled) return false;
    if (statusFilter === "disabled" && m.enabled) return false;
    if (!q) return true;
    const hay = [
      m.name,
      m.transport,
      m.command,
      (m.args || []).join(" "),
      m.url,
      m.description,
    ]
      .join(" ")
      .toLowerCase();
    return hay.includes(q);
  });

  listEl.replaceChildren();
  if (!filteredManaged.length && !filtered.length) {
    emptyEl.textContent = totalCount
      ? "No MCP servers match the current filter."
      : "No MCP servers configured yet. Add a local stdio command or remote HTTP/SSE MCP server on the left.";
    emptyEl.classList.remove("hidden");
    return;
  }
  emptyEl.classList.add("hidden");

  for (const srv of filteredManaged) {
    const isStdio = (srv.transport || "stdio") === "stdio";
    const endpoint = isStdio
      ? [srv.command, ...(srv.args || [])].filter(Boolean).join(" ")
      : maskUrlSecrets(srv.url || "");
    const statusBadgeClass = srv.overridden ? "badge-muted" : "badge-ok";
    const statusBadgeText = srv.overridden ? "OVERRIDDEN" : "AUTO-INJECTED";
    const isArsenal = String(srv.name || "").toLowerCase() === "reapers-arsenal";
    const noteText = isArsenal
      ? srv.overridden
        ? "Overridden by a user-configured reapers-arsenal entry below. Delete that entry to restore Ghost Reaper's managed OAuth proxy."
        : "Automatically injected for every agent run through Ghost Reaper's authenticated loopback proxy (OAuth tokens stay in server memory and refresh automatically). Add a custom \"reapers-arsenal\" entry on the left to override."
      : srv.overridden
        ? "Overridden by a user-configured eve-frontier entry below. Delete that entry to restore Ghost Reaper automatic binding."
        : "Automatically injected for every agent run with the character's paired Ghost Protocol program. Add a custom \"eve-frontier\" entry on the left to override.";

    const badges = [
      el("span", { class: "badge badge-info", text: "MANAGED" }),
      el("span", { class: "badge badge-info", text: (srv.transport || "stdio").toUpperCase() }),
    ];
    if (Array.isArray(srv.scopes) && srv.scopes.length) {
      badges.push(
        el("span", {
          class: `badge ${srv.can_write ? "badge-info" : "badge-muted"}`,
          text: srv.can_write ? "READ & WRITE" : "READ ONLY",
        })
      );
    }
    badges.push(el("span", { class: `badge ${statusBadgeClass}`, text: statusBadgeText }));

    const card = el("article", { class: `mcp-card ${srv.enabled ? "" : "disabled"}`.trim() }, [
      el("div", { class: "memory-card-top" }, [
        el("h3", { class: "memory-title", text: srv.name }),
        el("div", { class: "badge-row" }, badges),
      ]),
      el("pre", { class: "mcp-endpoint tech", text: endpoint || "--" }),
      srv.description ? el("p", { class: "memory-content", text: srv.description }) : null,
      el("p", { class: "muted small", text: noteText }),
    ]);
    listEl.appendChild(card);
  }

  for (const srv of filtered) {
    const endpoint =
      srv.transport === "stdio"
        ? [srv.command, ...(srv.args || [])].filter(Boolean).join(" ")
        : maskUrlSecrets(srv.url);

    const keyChips = [];
    for (const k of Object.keys(srv.env || {})) {
      keyChips.push(el("span", { class: "chip tech", text: `ENV:${k}` }));
    }
    for (const k of Object.keys(srv.headers || {})) {
      keyChips.push(el("span", { class: "chip tech", text: `HDR:${k}` }));
    }
    if (srv.cwd) {
      keyChips.push(el("span", { class: "chip tech", text: `CWD:${srv.cwd}` }));
    }

    const card = el("article", { class: `mcp-card ${srv.enabled ? "" : "disabled"}`.trim() }, [
      el("div", { class: "memory-card-top" }, [
        el("h3", { class: "memory-title", text: srv.name }),
        el("div", { class: "badge-row" }, [
          el("span", { class: "badge badge-info", text: srv.transport.toUpperCase() }),
          el("span", {
            class: `badge ${srv.enabled ? "badge-ok" : "badge-muted"}`,
            text: srv.enabled ? "ENABLED" : "DISABLED",
          }),
        ]),
      ]),
      el("pre", { class: "mcp-endpoint tech", text: endpoint || "--" }),
      srv.description ? el("p", { class: "memory-content", text: srv.description }) : null,
      keyChips.length ? el("div", { class: "chip-list" }, keyChips) : null,
      el("div", { class: "memory-meta" }, [
        el("span", { class: "tech", text: `UPDATED: ${fmtUtc(srv.updated_at)}` }),
        el("div", { class: "badge-row" }, [
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: srv.enabled ? "DISABLE" : "ENABLE",
            onclick: () => toggleMcpEnabled(srv),
          }),
          el("button", {
            class: "btn btn-xs",
            type: "button",
            text: "EDIT",
            onclick: () => populateMcpForm(srv),
          }),
          el("button", {
            class: "btn btn-xs btn-danger",
            type: "button",
            text: "DELETE",
            onclick: (ev) => openDeleteDialog(srv, ev.currentTarget, "mcp"),
          }),
        ]),
      ]),
    ]);
    listEl.appendChild(card);
  }
}

async function importMcpJson() {
  const textarea = document.getElementById("mcpImportJson");
  const errEl = document.getElementById("mcpImportError");
  const btn = document.getElementById("mcpImportBtn");
  if (!textarea || !errEl || !btn) return;
  errEl.classList.add("hidden");

  const raw = textarea.value.trim();
  if (!raw) {
    errEl.textContent = "Paste JSON containing an mcpServers object.";
    errEl.classList.remove("hidden");
    return;
  }

  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    errEl.textContent = `Invalid JSON: ${err.message}`;
    errEl.classList.remove("hidden");
    return;
  }

  const serversObj =
    parsed && typeof parsed === "object" && parsed.mcpServers && typeof parsed.mcpServers === "object"
      ? parsed.mcpServers
      : parsed;
  if (!serversObj || typeof serversObj !== "object" || Array.isArray(serversObj)) {
    errEl.textContent = 'Expected an object like {"mcpServers": {"name": {...}}}.';
    errEl.classList.remove("hidden");
    return;
  }

  const entries = Object.entries(serversObj);
  if (!entries.length) {
    errEl.textContent = "No server entries found in JSON.";
    errEl.classList.remove("hidden");
    return;
  }

  btn.disabled = true;
  let createdCount = 0;
  let updatedCount = 0;
  try {
    for (const [name, cfg] of entries) {
      if (!cfg || typeof cfg !== "object") continue;
      const urlVal = cfg.url || cfg.serverUrl || cfg.httpUrl || "";
      const cmdVal = cfg.command || "";
      let transport = (cfg.type || cfg.transport || "").toLowerCase();
      if (!transport) {
        transport = urlVal && !cmdVal ? "http" : "stdio";
      }
      if (transport === "local") transport = "stdio";
      if (transport === "remote") transport = "http";

      const payload = {
        name,
        transport,
        command: Array.isArray(cmdVal) ? String(cmdVal[0] || "") : String(cmdVal || ""),
        args: Array.isArray(cfg.args)
          ? cfg.args.map(String)
          : Array.isArray(cmdVal)
            ? cmdVal.slice(1).map(String)
            : [],
        cwd: cfg.cwd ? String(cfg.cwd) : "",
        url: urlVal ? String(urlVal) : "",
        env: cfg.env && typeof cfg.env === "object" ? cfg.env : {},
        headers: cfg.headers && typeof cfg.headers === "object" ? cfg.headers : {},
        description: cfg.description ? String(cfg.description) : "",
        enabled: cfg.disabled === true ? false : cfg.enabled === false ? false : true,
      };

      const existing = state.mcps.find((m) => m.name.toLowerCase() === name.toLowerCase());
      if (existing) {
        await fetchJSON(`/api/mcps/${existing.id}`, {
          method: "PUT",
          body: JSON.stringify(payload),
        });
        updatedCount++;
      } else {
        await fetchJSON("/api/mcps", {
          method: "POST",
          body: JSON.stringify(payload),
        });
        createdCount++;
      }
    }
    textarea.value = "";
    await loadMcps();
    showToast(`IMPORTED MCPS: ${createdCount} added, ${updatedCount} updated`);
  } catch (err) {
    errEl.textContent = err.message;
    errEl.classList.remove("hidden");
  } finally {
    btn.disabled = false;
  }
}

function setupMcpControls() {
  const form = document.getElementById("mcpForm");
  const transportSel = document.getElementById("mcpTransport");
  const cancelBtn = document.getElementById("mcpCancelEditBtn");
  const searchEl = document.getElementById("mcpSearch");
  const statusEl = document.getElementById("mcpFilterStatus");
  const importBtn = document.getElementById("mcpImportBtn");
  if (!form) return;

  const arsenalConnectBtn = document.getElementById("arsenalMcpConnectBtn");
  const arsenalDisconnectBtn = document.getElementById("arsenalMcpDisconnectBtn");
  if (arsenalConnectBtn) arsenalConnectBtn.addEventListener("click", connectArsenalMcp);
  if (arsenalDisconnectBtn) arsenalDisconnectBtn.addEventListener("click", disconnectArsenalMcp);

  toggleMcpTransportFields();
  transportSel.addEventListener("change", toggleMcpTransportFields);
  cancelBtn.addEventListener("click", resetMcpForm);
  if (searchEl) searchEl.addEventListener("input", renderMcps);
  if (statusEl) statusEl.addEventListener("change", renderMcps);
  if (importBtn) importBtn.addEventListener("click", importMcpJson);

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const errEl = document.getElementById("mcpFormError");
    const submitBtn = document.getElementById("mcpSubmitBtn");
    errEl.classList.add("hidden");

    const mcpId = document.getElementById("mcpId").value.trim();
    const transport = document.getElementById("mcpTransport").value;
    let env = {};
    let headers = {};
    try {
      if (transport === "stdio") {
        env = parseKeyValueLines(document.getElementById("mcpEnv").value, "=");
      } else {
        headers = parseKeyValueLines(document.getElementById("mcpHeaders").value, ":");
      }
    } catch (parseErr) {
      errEl.textContent = parseErr.message;
      errEl.classList.remove("hidden");
      return;
    }

    const args = document
      .getElementById("mcpArgs")
      .value.split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);

    const payload = {
      name: document.getElementById("mcpName").value.trim(),
      transport,
      command: transport === "stdio" ? document.getElementById("mcpCommand").value.trim() : "",
      args: transport === "stdio" ? args : [],
      cwd: transport === "stdio" ? document.getElementById("mcpCwd").value.trim() : "",
      env,
      url: transport !== "stdio" ? document.getElementById("mcpUrl").value.trim() : "",
      headers,
      description: document.getElementById("mcpDescription").value.trim(),
      enabled: document.getElementById("mcpEnabled").checked,
    };

    submitBtn.disabled = true;
    try {
      if (mcpId) {
        const updated = await fetchJSON(`/api/mcps/${mcpId}`, {
          method: "PUT",
          body: JSON.stringify(payload),
        });
        showToast(`UPDATED MCP "${updated.name}"`);
      } else {
        const created = await fetchJSON("/api/mcps", {
          method: "POST",
          body: JSON.stringify(payload),
        });
        showToast(`SAVED MCP "${created.name}"`);
      }
      resetMcpForm();
      await loadMcps();
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      submitBtn.disabled = false;
    }
  });
}

/* --------------------------------------------------------------------------
 * Scoped Objectives Tab (Fleet & Individual Character)
 * -------------------------------------------------------------------------- */

function syncObjectiveCharacterDatalist(characters) {
  const dl = document.getElementById("objCharacterList");
  if (!dl) return;
  dl.replaceChildren();
  const seen = new Set();
  for (const ch of characters || []) {
    const name = ch.character_name;
    if (!name || seen.has(name)) continue;
    seen.add(name);
    dl.appendChild(el("option", { value: name }));
  }
}

function toggleObjectiveScopeField() {
  const scopeSel = document.getElementById("objScope");
  const charField = document.getElementById("objCharacterField");
  const charInput = document.getElementById("objCharacterInput");
  if (!scopeSel || !charField || !charInput) return;
  const isChar = scopeSel.value === "character";
  charField.classList.toggle("hidden", !isChar);
  charInput.required = isChar;
}

function populateObjectiveForm(obj) {
  document.getElementById("objectiveId").value = String(obj.id);
  document.getElementById("objTitle").value = obj.title || "";
  document.getElementById("objScope").value = obj.scope || "fleet";
  document.getElementById("objPriority").value = obj.priority || "normal";
  document.getElementById("objCharacterInput").value = obj.character_name || "";
  document.getElementById("objStatus").value = obj.status || "active";
  document.getElementById("objDescription").value = obj.description || "";
  document.getElementById("objNotes").value = obj.notes || "";
  document.getElementById("objectiveFormTitle").textContent = `EDIT OBJECTIVE #${obj.id}`;
  document.getElementById("objectiveSubmitBtn").textContent = "UPDATE OBJECTIVE";
  document.getElementById("objectiveCancelEditBtn").classList.remove("hidden");
  document.getElementById("objectiveFormError").classList.add("hidden");
  toggleObjectiveScopeField();
  document.getElementById("objTitle").focus();
}

function resetObjectiveForm() {
  const form = document.getElementById("objectiveForm");
  if (form) form.reset();
  document.getElementById("objectiveId").value = "";
  document.getElementById("objScope").value = "fleet";
  document.getElementById("objPriority").value = "normal";
  document.getElementById("objStatus").value = "active";
  document.getElementById("objectiveFormTitle").textContent = "ADD OBJECTIVE";
  document.getElementById("objectiveSubmitBtn").textContent = "SAVE OBJECTIVE";
  document.getElementById("objectiveCancelEditBtn").classList.add("hidden");
  document.getElementById("objectiveFormError").classList.add("hidden");
  toggleObjectiveScopeField();
}

async function loadObjectives() {
  try {
    const data = await fetchJSON("/api/objectives");
    state.objectives = data.objectives || [];
    renderObjectives();
    if (state.overview) {
      renderCharacters(state.overview.characters || [], state.overview.pairings || []);
    }
  } catch (err) {
    console.error("Failed to load objectives:", err);
  }
}

async function updateObjectiveStatus(obj, nextStatus) {
  try {
    await fetchJSON(`/api/objectives/${obj.id}`, {
      method: "PUT",
      body: JSON.stringify({ status: nextStatus }),
    });
    showToast(`OBJECTIVE #${obj.id} -> ${nextStatus.toUpperCase()}`);
    await loadObjectives();
  } catch (err) {
    showToast(`OBJECTIVE UPDATE FAILED: ${err.message}`);
  }
}

function renderObjectives() {
  const listEl = document.getElementById("objectivesList");
  const emptyEl = document.getElementById("objectivesEmpty");
  const navCount = document.getElementById("navCountObjectives");
  const searchEl = document.getElementById("objSearch");
  const scopeFilterEl = document.getElementById("objFilterScope");
  const statusFilterEl = document.getElementById("objFilterStatus");

  const openCount = state.objectives.filter(
    (o) => o.status === "active" || o.status === "in_progress"
  ).length;
  if (navCount) {
    navCount.textContent = `${openCount}/${state.objectives.length}`;
  }
  if (!listEl || !emptyEl) return;

  const q = searchEl ? searchEl.value.trim().toLowerCase() : "";
  const scopeFilter = scopeFilterEl ? scopeFilterEl.value : "all";
  const statusFilter = statusFilterEl ? statusFilterEl.value : "open";

  const filtered = state.objectives.filter((o) => {
    if (scopeFilter !== "all" && o.scope !== scopeFilter) return false;
    if (statusFilter === "open") {
      if (o.status !== "active" && o.status !== "in_progress") return false;
    } else if (statusFilter !== "all" && o.status !== statusFilter) {
      return false;
    }
    if (!q) return true;
    const hay = [o.title, o.description, o.character_name, o.notes, o.scope, o.priority, o.status]
      .join(" ")
      .toLowerCase();
    return hay.includes(q);
  });

  listEl.replaceChildren();
  if (!filtered.length) {
    emptyEl.textContent = state.objectives.length
      ? "No objectives match the current filter."
      : "No objectives defined yet. Add a fleet-wide or character-specific objective on the left.";
    emptyEl.classList.remove("hidden");
    return;
  }
  emptyEl.classList.add("hidden");

  for (const obj of filtered) {
    const prioTone =
      obj.priority === "critical"
        ? "badge-danger"
        : obj.priority === "high"
          ? "badge-warn"
          : obj.priority === "normal"
            ? "badge-info"
            : "badge-muted";
    const statusTone =
      obj.status === "in_progress"
        ? "badge-accent"
        : obj.status === "active"
          ? "badge-ok"
          : obj.status === "paused"
            ? "badge-warn"
            : "badge-muted";
    const scopeLabel = obj.scope === "character" ? `PILOT: ${obj.character_name}` : "FLEET";
    const scopeTone = obj.scope === "character" ? "badge-info" : "badge-accent";

    const actionBtns = [];
    if (obj.status === "active") {
      actionBtns.push(
        el("button", {
          class: "btn btn-xs",
          type: "button",
          text: "START",
          onclick: () => updateObjectiveStatus(obj, "in_progress"),
        })
      );
    }
    if (obj.status !== "completed") {
      actionBtns.push(
        el("button", {
          class: "btn btn-primary btn-xs",
          type: "button",
          text: "COMPLETE",
          onclick: () => updateObjectiveStatus(obj, "completed"),
        })
      );
    } else {
      actionBtns.push(
        el("button", {
          class: "btn btn-xs",
          type: "button",
          text: "REOPEN",
          onclick: () => updateObjectiveStatus(obj, "active"),
        })
      );
    }
    if (obj.status === "active" || obj.status === "in_progress") {
      actionBtns.push(
        el("button", {
          class: "btn btn-xs",
          type: "button",
          text: "PAUSE",
          onclick: () => updateObjectiveStatus(obj, "paused"),
        })
      );
    } else if (obj.status === "paused") {
      actionBtns.push(
        el("button", {
          class: "btn btn-xs",
          type: "button",
          text: "RESUME",
          onclick: () => updateObjectiveStatus(obj, "active"),
        })
      );
    }
    actionBtns.push(
      el("button", {
        class: "btn btn-xs",
        type: "button",
        text: "EDIT",
        onclick: () => populateObjectiveForm(obj),
      }),
      el("button", {
        class: "btn btn-xs btn-danger",
        type: "button",
        text: "DELETE",
        onclick: (ev) => openDeleteDialog(obj, ev.currentTarget, "objective"),
      })
    );

    const card = el("article", { class: `objective-card ${obj.status === "completed" ? "completed" : ""}`.trim() }, [
      el("div", { class: "memory-card-top" }, [
        el("h3", { class: "memory-title", text: obj.title }),
        el("div", { class: "badge-row" }, [
          el("span", { class: `badge ${scopeTone}`, text: scopeLabel }),
          el("span", { class: `badge ${prioTone}`, text: obj.priority.toUpperCase() }),
          el("span", { class: `badge ${statusTone}`, text: obj.status.toUpperCase() }),
        ]),
      ]),
      obj.description ? el("p", { class: "memory-content", text: obj.description }) : null,
      obj.notes ? el("pre", { class: "objective-notes tech", text: `NOTES: ${obj.notes}` }) : null,
      el("div", { class: "memory-meta" }, [
        el("span", { class: "tech", text: `#${obj.id} · UPDATED: ${fmtUtc(obj.updated_at)}` }),
        el("div", { class: "badge-row" }, actionBtns),
      ]),
    ]);
    listEl.appendChild(card);
  }
}

function setupObjectiveControls() {
  const form = document.getElementById("objectiveForm");
  const scopeSel = document.getElementById("objScope");
  const cancelBtn = document.getElementById("objectiveCancelEditBtn");
  const searchEl = document.getElementById("objSearch");
  const scopeFilterEl = document.getElementById("objFilterScope");
  const statusFilterEl = document.getElementById("objFilterStatus");
  if (!form) return;

  toggleObjectiveScopeField();
  scopeSel.addEventListener("change", toggleObjectiveScopeField);
  cancelBtn.addEventListener("click", resetObjectiveForm);
  if (searchEl) searchEl.addEventListener("input", renderObjectives);
  if (scopeFilterEl) scopeFilterEl.addEventListener("change", renderObjectives);
  if (statusFilterEl) statusFilterEl.addEventListener("change", renderObjectives);

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const errEl = document.getElementById("objectiveFormError");
    const submitBtn = document.getElementById("objectiveSubmitBtn");
    errEl.classList.add("hidden");

    const objId = document.getElementById("objectiveId").value.trim();
    const scope = document.getElementById("objScope").value;
    const payload = {
      title: document.getElementById("objTitle").value.trim(),
      scope,
      character_name: scope === "character" ? document.getElementById("objCharacterInput").value.trim() : "",
      priority: document.getElementById("objPriority").value,
      status: document.getElementById("objStatus").value,
      description: document.getElementById("objDescription").value.trim(),
      notes: document.getElementById("objNotes").value.trim(),
    };

    submitBtn.disabled = true;
    try {
      if (objId) {
        const updated = await fetchJSON(`/api/objectives/${objId}`, {
          method: "PUT",
          body: JSON.stringify(payload),
        });
        showToast(`UPDATED OBJECTIVE #${updated.id}`);
      } else {
        const created = await fetchJSON("/api/objectives", {
          method: "POST",
          body: JSON.stringify(payload),
        });
        showToast(`SAVED OBJECTIVE #${created.id}`);
      }
      resetObjectiveForm();
      await loadObjectives();
    } catch (err) {
      errEl.textContent = err.message;
      errEl.classList.remove("hidden");
    } finally {
      submitBtn.disabled = false;
    }
  });
}

function connectSSE() {
  const dot = document.getElementById("streamDot");
  const status = document.getElementById("streamStatus");
  const es = new EventSource("/api/stream");
  let hasConnectedOnce = false;

  es.addEventListener("connected", () => {
    dot.className = "brand-mark live";
    status.className = "badge badge-ok";
    status.textContent = "LIVE STREAM";
    state.pip.streamState = "live";
    syncPipStreamIndicator();
    if (hasConnectedOnce) {
      scheduleSSERefresh("overview", loadOverview, 150);
      scheduleSSERefresh("runs", loadRuns, 150);
    }
    hasConnectedOnce = true;
  });

  es.addEventListener("update", (ev) => {
    try {
      const msg = JSON.parse(ev.data);
      if (msg.type === "memory_update") {
        scheduleSSERefresh("memories", loadMemories, 200);
        scheduleSSERefresh("overview", loadOverview, 250);
        return;
      }
      if (msg.type === "statistics_update") {
        if (state.activeTab === "statistics") {
          scheduleSSERefresh("statistics", loadStatistics, 500);
        }
        return;
      }
      if (msg.type === "alerts_update") {
        if (state.overview) {
          if (!state.overview.alerts) state.overview.alerts = {};
          if (msg.character_id && msg.state) {
            state.overview.alerts[String(msg.character_id)] = msg.state;
          }
          if (msg.summary) {
            state.overview.alerts_summary = msg.summary;
          }
          renderFleetAlerts(state.overview.alerts || {}, state.overview.alerts_summary || {});
          renderCharacters(state.overview.characters || [], state.overview.pairings || []);
        }
        scheduleSSERefresh("overview", loadOverview, 400);
        return;
      }
      if (msg.type === "collector_update") {
        scheduleSSERefresh("overview", loadOverview, 150);
        return;
      }
      if (msg.type === "telemetry_update") {
        scheduleSSERefresh("overview", loadOverview, 250);
        if (state.activeTab === "statistics") {
          scheduleSSERefresh("statistics", loadStatistics, 500);
        }
        if (state.activeTab === "intel") {
          scheduleSSERefresh(
            "intel",
            () => {
              loadIntelSummary();
              loadIntelTab();
            },
            250
          );
        }
        return;
      }
      if (msg.type === "run_update") {
        scheduleSSERefresh("runs", loadRuns, 200);
        scheduleSSERefresh("overview", loadOverview, 500);
        return;
      }
      if (msg.type === "prompts_update") {
        scheduleSSERefresh("prompts", loadPrompts, 150);
        return;
      }
      if (msg.type === "mcps_update") {
        scheduleSSERefresh("mcps", loadMcps, 150);
        return;
      }
      if (msg.type === "objectives_update") {
        scheduleSSERefresh("objectives", loadObjectives, 150);
        return;
      }
      if (msg.type === "intel_update") {
        scheduleSSERefresh(
          "intel",
          () => {
            loadIntelSummary();
            loadIntelTab();
          },
          250
        );
        scheduleSSERefresh("overview", loadOverview, 400);
        return;
      }
      if (msg.type === "update_status" && msg.update) {
        if (state.overview) state.overview.update = msg.update;
        renderUpdateStatus(msg.update);
        return;
      }
      scheduleSSERefresh("overview", loadOverview, 250);
    } catch {
      scheduleSSERefresh("overview", loadOverview, 250);
    }
  });

  es.onerror = () => {
    dot.className = "brand-mark error";
    status.className = "badge badge-warn";
    status.textContent = "RECONNECTING";
    state.pip.streamState = "error";
    syncPipStreamIndicator();
  };
}

// Tick any active pairing cooldown countdowns once per second
setInterval(() => {
  const now = Date.now();
  let expiredAny = false;
  for (const badge of document.querySelectorAll("[data-cooldown-expires]")) {
    const exp = Number(badge.getAttribute("data-cooldown-expires"));
    const rem = Math.max(0, Math.ceil((exp - now) / 1000));
    if (rem <= 0) {
      expiredAny = true;
    } else {
      badge.textContent = `COOLDOWN ${fmtCountdown(rem)}`;
    }
  }
  for (const btn of document.querySelectorAll("[data-cooldown-btn-expires]")) {
    const exp = Number(btn.getAttribute("data-cooldown-btn-expires"));
    const rem = Math.max(0, Math.ceil((exp - now) / 1000));
    if (rem <= 0) {
      expiredAny = true;
    } else {
      btn.textContent = `COOLDOWN (${fmtCountdown(rem)})`;
    }
  }
  for (const msg of document.querySelectorAll("[data-cooldown-msg-expires]")) {
    const exp = Number(msg.getAttribute("data-cooldown-msg-expires"));
    const rem = Math.max(0, Math.ceil((exp - now) / 1000));
    if (rem <= 0) {
      expiredAny = true;
    } else {
      msg.textContent = `Pairing cooldown active (${fmtCountdown(rem)} remaining). Wait for the timer, or click "Copy setup prompt" / "INITIATE PROTOCOL" in EVE Frontier to clear it immediately.`;
    }
  }
  if (expiredAny && state.overview) {
    renderCharacters(state.overview.characters || [], state.overview.pairings || []);
  }
}, 1000);

function setupTopbarHeightSync() {
  const topbar = document.querySelector(".topbar");
  if (!topbar) return;
  const sync = () => {
    const height = topbar.getBoundingClientRect().height;
    if (height > 0) {
      document.documentElement.style.setProperty("--topbar-height", `${height}px`);
    }
  };
  sync();
  if (typeof ResizeObserver === "function") {
    const ro = new ResizeObserver(sync);
    ro.observe(topbar);
  }
  window.addEventListener("resize", sync);
}

setupTopbarHeightSync();
setupTabs();
setupSkills();
if (typeof setupRadar === "function") {
  setupRadar();
}
function handleOAuthCallbackHash() {
  const [fragment, query] = location.hash.split("?", 2);
  if (["#skills", "#skills-auth-error"].includes(fragment)) {
    switchTab("skills", {
      authFailed: fragment === "#skills-auth-error",
      localId: new URLSearchParams(query).get("local"),
    });
    history.replaceState(null, "", location.pathname + location.search);
    return;
  }
  if (["#mcps", "#mcps-auth-error"].includes(fragment)) {
    switchTab("mcps");
    if (fragment === "#mcps-auth-error") {
      setArsenalMcpError("Reapers Arsenal MCP authorization did not complete. Try connecting again.");
    } else {
      setArsenalMcpError("");
    }
    history.replaceState(null, "", location.pathname + location.search);
  }
}
window.addEventListener("hashchange", handleOAuthCallbackHash);
handleOAuthCallbackHash();
setupDeleteDialog();
setupRiderActivityDialog();
setupFormsAndControls();
const alertMuteBtn = document.getElementById("alertMuteBtn");
if (alertMuteBtn) {
  updateAlertMuteButton();
  alertMuteBtn.addEventListener("click", () => {
    state.alertAudioMuted = !state.alertAudioMuted;
    localStorage.setItem("ghostReaperAlertMuted", state.alertAudioMuted ? "1" : "0");
    updateAlertMuteButton();
    if (!state.alertAudioMuted && typeof Notification === "function" && Notification.permission === "default") {
      Notification.requestPermission().catch(() => {});
    }
  });
}
loadOverview();
loadMemories();
loadStatistics();
loadRunners(false);
loadPrompts();
loadMcps();
loadObjectives();
loadRuns();
loadIntelSummary();
loadIntelTab();
connectSSE();
