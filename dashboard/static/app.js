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
  objectives: [],
  runs: [],
  selectedRunId: null,
  runEvents: [],
  runEventSource: null,
  rawJsonMode: false,
  autoScroll: true,
  detailOverrides: new Map(),
  expandedCharacters: new Set(),
  expandedStats: new Set(),
  activeTab: "characters",
  pendingDelete: null,
  deleteTriggerEl: null,
  toastTimer: null,
};

function el(tag, attrs = {}, children = []) {
  const node = document.createElement(tag);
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
      node.appendChild(document.createTextNode(String(child)));
    } else {
      node.appendChild(child);
    }
  }
  return node;
}

function fmtNum(val, decimals = 1) {
  if (val === null || val === undefined || Number.isNaN(Number(val))) return "--";
  return Number(val).toFixed(decimals);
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

function makeBar(label, rightText, percent, tone = "") {
  return el("div", { class: "metric-item" }, [
    el("div", { class: "metric-top" }, [
      el("span", { class: "muted", text: label }),
      el("span", { class: "tech", text: rightText }),
    ]),
    el("div", { class: "bar-track" }, [
      el("div", {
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
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return data;
}

async function loadOverview() {
  try {
    const data = await fetchJSON("/api/overview");
    state.overview = data;
    renderOverview();
  } catch (err) {
    console.error("Failed to load overview:", err);
  }
}

async function loadStatistics() {
  try {
    const data = await fetchJSON("/api/statistics");
    state.statistics = data;
    renderStatistics();
  } catch (err) {
    console.error("Failed to load statistics:", err);
  }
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

  const fleetCells = [
    makeStatCell("HOURS PLAYED", `${fmtNum(f.hours_played, 2)} h`),
    makeStatCell("SHIPS LOST", String(f.ships_lost || 0), `${fmtNum(f.total_death_damage, 0)} death dmg`),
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
  ];
  for (const c of fleetCells) fleetEl.appendChild(c);

  const fmtModel = (m) => (m && String(m).trim() ? String(m) : "(default)");
  const fmtThink = (t) => (t && String(t).trim() ? String(t).toUpperCase() : "(default)");
  if (tokensEl && (byRunner.length || byModel.length || byThinking.length || recentRuns.length)) {
    tokensEl.classList.remove("hidden");
    tokensEl.appendChild(
      el("div", { class: "block-header" }, [
        el("h3", { text: "AI TOKEN USAGE" }),
        el("span", {
          class: "muted small tech",
          text: `In ${fmtTokens(f.tokens_in)} · Out ${fmtTokens(f.tokens_out)} · Cached ${fmtTokens(f.tokens_cached)} · Thinking ${fmtTokens(f.tokens_thinking)}`,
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
            { text: "Think", className: "num" },
          ],
          byModel.map((r) => [
            fmtModel(r.model),
            fmtThink(r.thinking_level),
            numCell(r.runs || 0),
            tokCell(r.tokens_in),
            tokCell(r.tokens_out),
            tokCell(r.tokens_cached),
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
            { text: "Think", className: "num" },
          ],
          byThinking.map((r) => [
            fmtThink(r.thinking_level),
            numCell(r.runs || 0),
            tokCell(r.tokens_in),
            tokCell(r.tokens_out),
            tokCell(r.tokens_cached),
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
            { text: "Think", className: "num" },
          ],
          byRunner.map((r) => [
            String(r.runner_id || "--").toUpperCase(),
            numCell(r.runs || 0),
            tokCell(r.tokens_in),
            tokCell(r.tokens_out),
            tokCell(r.tokens_cached),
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

    const header = el("div", { class: "block-header" }, [
      el("div", {}, [
        el("h3", { text: ch.character_name }),
        el("span", {
          class: "muted small tech",
          text: `ID ${cid} · Objectives ${ch.objectives_completed || 0}/${ch.objectives_total || 0} · Updated ${fmtUtc(ch.updated_at)}`,
        }),
      ]),
      toggleBtn,
    ]);

    const grid = el("div", { class: "stats-char-grid" }, [
      makeStatCell("Hours Played", `${fmtNum(ch.hours_played, 2)} h`),
      makeStatCell("Ships Lost", String(ch.ships_lost_count || 0), `Death dmg: ${fmtNum(ch.total_death_damage, 0)}`),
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
        `in / out · ${fmtTokens(ch.tokens_cached)} cached`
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
          ["Updated (UTC)", "CLI", "Model", "Thinking", "Turns", "In", "Out", "Cached"],
          (ch.token_usage_logs || []).map((r) => [
            fmtUtc(r.updated_at),
            String(r.runner_id || "--").toUpperCase(),
            fmtModel(r.model),
            fmtThink(r.thinking_level),
            String(r.turns || 1),
            Number(r.tokens_in || 0).toLocaleString(),
            Number(r.tokens_out || 0).toLocaleString(),
            Number(r.tokens_cached || 0).toLocaleString(),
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
  document.getElementById("navCountIntel").textContent = String(systems + structures);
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
  if (collector.last_error) {
    banner.textContent = `COLLECTOR WARNING: ${collector.last_error}`;
    banner.classList.remove("hidden");
  } else {
    banner.classList.add("hidden");
  }

  renderCharacters(ov.characters || [], ov.pairings || []);
  renderSystems(ov.systems || []);
  renderStructures(ov.structures || []);
  renderEvents(ov.events || []);
  syncAgentCharacterOptions(ov.characters || []);
  syncObjectiveCharacterDatalist(ov.characters || []);
}

async function requestCharacterPairing(ch, includeWallet = true) {
  try {
    const scopes = includeWallet
      ? "observe,nav,cargo,player,ship,combat,fleet,industry,build,character,social,ui,wallet"
      : "observe,nav,cargo,player,ship,combat,fleet,industry,build,character,social,ui";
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

function renderCharacters(characters, pairings = []) {
  const grid = document.getElementById("charactersGrid");
  const empty = document.getElementById("charactersEmpty");
  grid.replaceChildren();

  if (!characters.length) {
    empty.classList.remove("hidden");
    return;
  }
  empty.classList.add("hidden");

  const pairingMap = new Map();
  for (const p of pairings) {
    pairingMap.set(String(p.character_id), p);
  }

  for (const ch of characters) {
    const live = ch.state || {};
    const viewObj = live.view || {};
    const respawnObj = live.respawn || {};
    const ship = live.ship || {};
    const shell = live.shell || {};
    const modulesObj = live.modules || {};
    const modules = modulesObj.modules || [];
    const cargoItems = (live.cargo && live.cargo.items) || [];
    const shipsNearby = (live.ships && live.ships.ships) || [];
    const objectives = (live.objectives && live.objectives.objectives) || [];
    const errors = live.errors || {};
    const pairing = pairingMap.get(String(ch.character_id)) || null;
    const isNotPaired = Object.values(errors).some((m) => String(m).includes("not_paired"));
    const isDisconnected = pairing && pairing.status === "disconnected";
    const isPairingPending = pairing && pairing.status === "pending";
    const isPaired = pairing && pairing.status === "paired" && !isNotPaired;
    const pairingErr = !isPaired && !isPairingPending && !isDisconnected ? parsePairingError(pairing) : null;
    const cooldownSec = pairingErr && pairingErr.isCooldown ? pairingErr.remainingSec : 0;
    const isCoolingDown = cooldownSec > 0;
    const hasWalletScope = Boolean(
      pairing && String(pairing.scopes || "").split(",").map((s) => s.trim().toLowerCase()).includes("wallet")
    );

    const viewName = viewObj.view ? String(viewObj.view) : null;
    const respawnState = respawnObj.state ? String(respawnObj.state) : null;
    const shipPowered =
      modulesObj.ship_powered === true || (ch.power_output !== null && ch.power_output > 0);
    const warpPhase = ship.warp_phase ? String(ship.warp_phase) : null;
    const flightMode = ship.mode_name ? String(ship.mode_name) : null;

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
      badges.push(
        el("span", {
          class: "badge badge-info",
          title: `Scopes: ${pairing.scopes || "default"}`,
          text: `PAIRED (${pairing.program_name}${hasWalletScope ? " +WALLET" : ""})`,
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
    else if (ch.in_space) badges.push(el("span", { class: "badge badge-muted", text: "IN SPACE" }));

    if (ch.in_space && !isNotPaired) {
      badges.push(
        el("span", {
          class: `badge ${shipPowered ? "badge-ok" : "badge-warn"}`,
          text: shipPowered ? "POWERED" : "POWER OFF",
        })
      );
    }

    if (warpPhase) {
      badges.push(el("span", { class: "badge badge-accent", text: `WARP: ${warpPhase.toUpperCase()}` }));
    } else if (ch.in_space && flightMode && shipPowered) {
      badges.push(el("span", { class: "badge badge-muted", text: `MODE: ${flightMode.toUpperCase()}` }));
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
    footerActions.push(toggleBtn);

    const cardChildren = [
      el("div", { class: "char-header" }, [
        el("div", {}, [
          el("h3", { class: "char-name", text: ch.character_name }),
          el("div", {
            class: "char-meta tech",
            text: `${ch.solar_system_name || "Unknown System"} (${ch.solar_system_id || "--"}) · ${ch.ship_name || ch.ship_type || "No Ship"}`,
          }),
        ]),
        el("span", { class: "tech muted small", text: `#${ch.character_id}` }),
      ]),
      el("div", { class: "badge-row" }, badges),
      el("div", { class: "metrics-grid" }, [
        makeBar("Hull", `${fmtNum(hullRem, 0)} / ${fmtNum(hullHp, 0)}`, hullPct, hullTone),
        makeBar(
          "Fuel",
          `${fmtNum(ch.fuel, 1)} / ${fmtNum(ch.fuel_capacity, 1)}`,
          fuelPct,
          fuelTone
        ),
        makeBar(
          "Capacitor",
          `${fmtNum(ch.capacitor, 1)} / ${fmtNum(ch.capacitor_capacity, 1)}`,
          capPct,
          capTone
        ),
        makeBar(
          "Power",
          `${fmtNum(ch.power_load, 2)} / ${fmtNum(ch.power_output, 2)} MW`,
          powerPct,
          powerPct > 95 ? "warn" : ""
        ),
        makeBar(
          "Cargo",
          `${fmtNum(ch.cargo_used, 2)} / ${fmtNum(ch.cargo_capacity, 1)} m³`,
          cargoPct,
          cargoPct > 90 ? "warn" : ""
        ),
        makeBar(
          `Shell (${ch.shell_condition || "--"})`,
          shellVit !== null && shellVit !== undefined ? `${shellVit}%` : "--",
          shellVit || 0,
          shellTone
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
        el("div", { class: "badge-row" }, footerActions),
      ]),
    ];

    if (pairingErr && (!pairingErr.isCooldown || isCoolingDown)) {
      cardChildren.push(
        el("div", {
          class: isCoolingDown ? "banner small" : "form-error small",
          "data-cooldown-msg-expires": isCoolingDown ? String(pairingErr.expiresAtMs) : null,
          text: pairingErr.friendlyMessage,
        })
      );
    }

    if (isExpanded) {
      const detailSections = [];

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

      if (shipsNearby.length) {
        detailSections.push(
          el("div", { class: "details-section" }, [
            el("h4", { text: `SHIPS ON GRID (${shipsNearby.length})` }),
            el(
              "div",
              { class: "chip-list" },
              shipsNearby.map((s) =>
                el("span", {
                  class: "chip tech",
                  text: `${s.name || s.type_name || "Ship"} (${fmtNum(s.distance, 0)}m)`,
                })
              )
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

    grid.appendChild(
      el("article", { class: `char-card ${ch.connected ? "" : "offline"}`.trim() }, cardChildren)
    );
  }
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

function renderSystems(systems) {
  const tbody = document.getElementById("systemsBody");
  tbody.replaceChildren();
  if (!systems.length) {
    tbody.appendChild(
      el("tr", {}, [el("td", { colspan: "8", class: "muted", text: "No systems discovered yet." })])
    );
    return;
  }
  for (const s of systems) {
    const comp = (s.composition || [])
      .slice(0, 3)
      .map((c) => `${c.category} ${Math.round((c.fraction || 0) * 100)}%`)
      .join(", ");
    tbody.appendChild(
      el("tr", {}, [
        el("td", { text: s.solar_system_name || "--" }),
        el("td", { class: "tech", text: s.solar_system_id }),
        el("td", { text: s.resource_label || "--" }),
        el("td", { text: s.infestation_label || "--" }),
        el("td", { text: s.crude_label || "--" }),
        el("td", { class: "small muted", text: comp || "--" }),
        el("td", { text: s.discovered_by || "--" }),
        el("td", { class: "tech small", text: fmtUtc(s.last_seen_at) }),
      ])
    );
  }
}

function renderStructures(structures) {
  const tbody = document.getElementById("structuresBody");
  tbody.replaceChildren();
  if (!structures.length) {
    tbody.appendChild(
      el("tr", {}, [el("td", { colspan: "6", class: "muted", text: "No structures recorded yet." })])
    );
    return;
  }
  for (const st of structures) {
    tbody.appendChild(
      el("tr", {}, [
        el("td", { text: st.name || st.structure_id }),
        el("td", { text: st.type_name || "--" }),
        el("td", {
          class: "tech",
          text: `${st.solar_system_name || "--"} (${st.solar_system_id || "--"})`,
        }),
        el("td", { text: st.owner_character || "--" }),
        el("td", {}, [
          el("span", {
            class: `badge ${st.is_owned ? "badge-ok" : "badge-muted"}`,
            text: st.is_owned ? "OWNED" : "VISIBLE",
          }),
        ]),
        el("td", { class: "tech small", text: fmtUtc(st.last_seen_at) }),
      ])
    );
  }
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

function switchTab(target) {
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
  if (target === "objectives") loadObjectives();
  if (target === "agents") {
    loadRunners(false);
    loadPrompts();
    loadRuns();
    loadMcps();
  }
  if (target === "mcps") {
    loadMcps();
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
  const prev = sel.value;
  sel.replaceChildren(el("option", { value: "", text: "(Custom prompt)" }));
  for (const p of state.prompts) {
    sel.appendChild(el("option", { value: String(p.id), text: p.name }));
  }
  if (prev && state.prompts.some((p) => String(p.id) === prev)) {
    sel.value = prev;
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
                    title: r.ralph_stop_reason || "Auto-restarts with same prompt on stop (halts after 3 stops in 5m)",
                    text: r.ralph_loop_active
                      ? (r.ralph_restarts > 0 ? `RALPH #${r.ralph_restarts}` : "RALPH LOOP")
                      : (r.ralph_restarts > 0 ? `RALPH ENDED (${r.ralph_restarts})` : "RALPH ENDED"),
                  })
                : null,
              hasTok
                ? el("span", {
                    class: "muted small tech",
                    text: `${fmtTokens(r.tokens_in)} in / ${fmtTokens(r.tokens_out)} out / ${fmtTokens(r.tokens_cached)} cached`,
                  })
                : null,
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
        ? ` · ralph: ACTIVE (${run.ralph_restarts || 0} restarts)`
        : ` · ralph: ENDED${run.ralph_stop_reason ? ` (${run.ralph_stop_reason})` : ""}`
      : "";
    const tokPart =
      (run.tokens_in || 0) > 0 || (run.tokens_out || 0) > 0 || (run.tokens_cached || 0) > 0
        ? ` · tokens: ${fmtTokens(run.tokens_in)} in / ${fmtTokens(run.tokens_out)} out / ${fmtTokens(run.tokens_cached)} cached`
        : "";
    const mcpPart =
      Array.isArray(run.mcp_servers) && run.mcp_servers.length
        ? ` · mcps: ${run.mcp_servers.join(", ")}`
        : "";
    const logPart = run.log_path ? ` · log: ${run.log_path}` : "";
    metaEl.textContent = `${run.command_preview}${modelPart}${thinkPart}${ralphPart}${mcpPart} · cwd: ${run.working_dir}${exitPart}${tokPart}${logPart}`;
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
    panel.classList.add("hidden");
    if (errEl) errEl.classList.add("hidden");
    return;
  }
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

function connectRunStream(runId, afterSeq = 0) {
  if (state.runEventSource) {
    state.runEventSource.close();
    state.runEventSource = null;
  }
  if (!runId) return;

  const qs = afterSeq > 0 ? `?after=${encodeURIComponent(String(afterSeq))}` : "";
  const es = new EventSource(`/api/runs/${encodeURIComponent(runId)}/stream${qs}`);
  state.runEventSource = es;

  es.addEventListener("init", () => {
    updateStreamToolbar();
  });

  es.addEventListener("chunk", (ev) => {
    if (state.selectedRunId !== runId) return;
    try {
      const parsed = JSON.parse(ev.data);
      if (!state.runEvents.some((e) => e.seq === parsed.seq)) {
        state.runEvents.push(parsed);
      }
      renderRunStream();
    } catch {
      // ignore malformed chunk
    }
  });

  es.addEventListener("done", () => {
    es.close();
    if (state.runEventSource === es) state.runEventSource = null;
    loadRuns();
  });

  es.onerror = () => {
    const cur = state.runs.find((r) => r.id === runId);
    if (cur && cur.status !== "running") {
      es.close();
      if (state.runEventSource === es) state.runEventSource = null;
    }
  };
}

function selectRun(runId) {
  state.selectedRunId = runId;
  state.runEvents = [];
  state.detailOverrides = new Map();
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

async function loadRuns() {
  try {
    const data = await fetchJSON("/api/runs");
    state.runs = data.runs || [];
    if (!state.selectedRunId && state.runs.length) {
      selectRun(state.runs[0].id);
      return;
    }
    renderRuns();
  } catch (err) {
    console.error("Failed to load runs:", err);
  }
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

async function loadMcps() {
  try {
    const data = await fetchJSON("/api/mcps");
    state.mcps = data.mcps || [];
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

  const enabled = state.mcps.filter((m) => m.enabled);
  chipsEl.replaceChildren();
  if (!enabled.length) {
    chipsEl.appendChild(el("span", { class: "muted small", text: "None configured/enabled in MCPS tab." }));
  } else {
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
  if (enabled.length && info && info.mcp_note) {
    noteEl.textContent = info.mcp_note;
  } else if (enabled.length) {
    noteEl.textContent = `${enabled.length} enabled server${enabled.length === 1 ? "" : "s"} will be injected on launch & resume.`;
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

  const enabledCount = state.mcps.filter((m) => m.enabled).length;
  if (navCount) {
    navCount.textContent = `${enabledCount}/${state.mcps.length}`;
  }
  if (!listEl || !emptyEl) return;

  const q = searchEl ? searchEl.value.trim().toLowerCase() : "";
  const statusFilter = statusEl ? statusEl.value : "all";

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
  if (!filtered.length) {
    emptyEl.textContent = state.mcps.length
      ? "No MCP servers match the current filter."
      : "No MCP servers configured yet. Add a local stdio command or remote HTTP/SSE MCP server on the left.";
    emptyEl.classList.remove("hidden");
    return;
  }
  emptyEl.classList.add("hidden");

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

  es.addEventListener("connected", () => {
    dot.className = "brand-mark live";
    status.className = "badge badge-ok";
    status.textContent = "LIVE STREAM";
  });

  es.addEventListener("update", (ev) => {
    try {
      const msg = JSON.parse(ev.data);
      if (msg.type === "memory_update") {
        loadMemories();
      }
      if (msg.type === "statistics_update" || msg.type === "telemetry_update") {
        loadStatistics();
      }
      if (msg.type === "run_update") {
        loadRuns();
      }
      if (msg.type === "prompts_update") {
        loadPrompts();
      }
      if (msg.type === "mcps_update") {
        loadMcps();
      }
      if (msg.type === "objectives_update") {
        loadObjectives();
      }
      loadOverview();
    } catch {
      loadOverview();
    }
  });

  es.onerror = () => {
    dot.className = "brand-mark error";
    status.className = "badge badge-warn";
    status.textContent = "RECONNECTING";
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

setupTabs();
setupDeleteDialog();
setupFormsAndControls();
loadOverview();
loadMemories();
loadStatistics();
loadRunners(false);
loadPrompts();
loadMcps();
loadObjectives();
loadRuns();
connectSSE();
