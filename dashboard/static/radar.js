/* Ghost Reaper Tactical Radar & In-Game 3D Highlight (Box + Pointer Line)
 * All untrusted game strings (name, type_name, group_name, category_name, owner_name)
 * are rendered strictly via textContent / el(...) — never innerHTML.
 * All 64-bit ball_id values are handled strictly as exact decimal strings.
 */

const RADAR_SLOTS = ["0", "1", "2", "3"];
const RADAR_SLOT_COLORS = {
  "0": "#ff4700",
  "1": "#7dd3fc",
  "2": "#facc15",
  "3": "#4ade80",
};

const RADAR_CAT_COLORS = {
  hostile: "#f87171",
  ship: "#ff6226",
  rift: "#7dd3fc",
  structure: "#facc15",
  container: "#4ade80",
  asteroid: "#7b8780",
  celestial: "#fafae5",
  other: "#a6afa8",
};

const radarState = {
  initialized: false,
  tabActive: false,
  character: "",
  autoScan: true,
  intervalMs: 5000,
  rangeMeters: 250000,
  skipAsteroids: false,
  categoryFilter: "all",
  search: "",
  timerId: null,
  scanning: false,
  lastScan: null,
  error: "",
  highlights: new Map(), // ball_id (string) -> { slot, color, name, lastDrawnAt }
  hoveredBallId: null,
  selectedBallId: null,
  scopePoints: [], // [{ ball_id, x, y, r, contact }]
};

function fmtRadarDist(meters) {
  const m = Number(meters);
  if (!Number.isFinite(m) || m < 0) return "--";
  if (m >= 1_000_000) return `${(m / 1000).toFixed(0)} km`;
  if (m >= 10_000) return `${(m / 1000).toFixed(1)} km`;
  if (m >= 1_000) return `${(m / 1000).toFixed(2)} km`;
  return `${Math.round(m)} m`;
}

function fmtRadarBearing(contact) {
  if (!contact || !contact.has_direction) return "--";
  const ang = Number(contact.angle_off_nose);
  const up = Number(contact.up || 0);
  const elev = up > 0.25 ? " ↑" : up < -0.25 ? " ↓" : "";
  if (Number.isFinite(ang)) {
    return `${Math.round(ang)}°${elev}`;
  }
  const ahead = Number(contact.ahead || 0);
  const right = Number(contact.right || 0);
  const deg = Math.round((Math.atan2(right, ahead) * 180) / Math.PI);
  return `${deg >= 0 ? "+" : ""}${deg}°${elev}`;
}

function radarHighlightSeconds() {
  return Math.min(30, Math.max((radarState.intervalMs / 1000) * 2.5, 15));
}

function setRadarError(msg) {
  radarState.error = msg || "";
  const banner = document.getElementById("radarErrorBanner");
  if (!banner) return;
  if (!radarState.error) {
    banner.textContent = "";
    banner.classList.add("hidden");
    return;
  }
  banner.textContent = radarState.error;
  banner.classList.remove("hidden");
}

function updateRadarBadges() {
  const navCount = document.getElementById("navCountRadar");
  const pinnedBadge = document.getElementById("radarPinnedBadge");
  const statusBadge = document.getElementById("radarStatusBadge");

  const total = radarState.lastScan?.contacts?.length || 0;
  const pinned = radarState.highlights.size;

  if (navCount) {
    navCount.textContent = pinned > 0 ? `${total}·${pinned}★` : String(total);
  }
  if (pinnedBadge) {
    pinnedBadge.textContent = `${pinned}/4 PINNED`;
    pinnedBadge.className = pinned > 0 ? "badge badge-accent tech" : "badge badge-muted tech";
  }
  if (statusBadge) {
    if (radarState.scanning) {
      statusBadge.textContent = "SCANNING...";
      statusBadge.className = "badge badge-info tech";
    } else if (radarState.error) {
      statusBadge.textContent = "ERROR";
      statusBadge.className = "badge badge-danger tech";
    } else if (radarState.lastScan) {
      const ts = String(radarState.lastScan.scanned_at || "").slice(11, 19);
      statusBadge.textContent = ts ? `LIVE · ${ts}Z` : "LIVE";
      statusBadge.className = "badge badge-ok tech";
    } else {
      statusBadge.textContent = "STANDBY";
      statusBadge.className = "badge badge-muted tech";
    }
  }
}

function syncRadarCharacters(characters) {
  const sel = document.getElementById("radarCharacter");
  if (!sel) return;
  const list = Array.isArray(characters) ? characters : [];
  const names = [];
  const seen = new Set();
  for (const ch of list) {
    const name = String(ch.character_name || "").trim();
    if (!name || seen.has(name)) continue;
    seen.add(name);
    const connected = Boolean(ch.connected);
    names.push({ name, connected });
  }
  names.sort((a, b) => {
    if (a.connected !== b.connected) return a.connected ? -1 : 1;
    return a.name.localeCompare(b.name);
  });

  const prev = radarState.character || sel.value;
  sel.replaceChildren();
  if (!names.length) {
    sel.appendChild(el("option", { value: "", text: "No connected pilots" }));
    radarState.character = "";
    return;
  }
  for (const entry of names) {
    const label = entry.connected ? entry.name : `${entry.name} (offline)`;
    sel.appendChild(el("option", { value: entry.name, text: label }));
  }
  if (prev && names.some((n) => n.name === prev)) {
    sel.value = prev;
    radarState.character = prev;
  } else {
    const firstConnected = names.find((n) => n.connected) || names[0];
    sel.value = firstConnected.name;
    radarState.character = firstConnected.name;
  }
}

function shouldRunRadarTimer() {
  if (!radarState.character || !radarState.autoScan) return false;
  return radarState.tabActive || radarState.highlights.size > 0;
}

function restartRadarTimer() {
  if (radarState.timerId) {
    clearInterval(radarState.timerId);
    radarState.timerId = null;
  }
  if (!shouldRunRadarTimer()) return;
  radarState.timerId = setInterval(() => {
    if (shouldRunRadarTimer()) {
      runRadarScan();
    } else {
      restartRadarTimer();
    }
  }, radarState.intervalMs);
}

function onRadarTabActive(active) {
  radarState.tabActive = Boolean(active);
  if (radarState.tabActive) {
    renderRadarAll();
    if (radarState.character) {
      runRadarScan();
    }
  }
  restartRadarTimer();
}

function getFilteredRadarContacts() {
  const raw = radarState.lastScan?.contacts || [];
  const cat = radarState.categoryFilter;
  const q = radarState.search.trim().toLowerCase();
  return raw.filter((ct) => {
    if (cat !== "all" && ct.category !== cat) return false;
    if (!q) return true;
    const hay = [
      ct.name,
      ct.type_name,
      ct.group_name,
      ct.category_name,
      ct.owner_name,
      ct.ball_id,
      ct.category,
    ]
      .filter(Boolean)
      .join(" ")
      .toLowerCase();
    return hay.includes(q);
  });
}

async function runRadarScan() {
  if (radarState.scanning) return;
  const charName = radarState.character;
  if (!charName) {
    setRadarError("Select a connected pilot to scan.");
    updateRadarBadges();
    return;
  }

  radarState.scanning = true;
  updateRadarBadges();
  try {
    const params = new URLSearchParams({
      character: charName,
      distance: String(radarState.rangeMeters),
      directions: "1",
      max_directions: "40",
    });
    if (radarState.skipAsteroids) {
      params.set("skip_asteroids", "1");
    }
    const data = await fetchJSON(`/api/radar/scan?${params.toString()}`);
    radarState.lastScan = data;
    setRadarError("");

    // Keep pinned in-game 3D highlights alive and tracking moving targets.
    if (radarState.highlights.size > 0) {
      await refreshPinnedHighlights(charName);
    }
  } catch (err) {
    setRadarError(err.message || "Radar scan failed");
  } finally {
    radarState.scanning = false;
    updateRadarBadges();
    renderRadarAll();
  }
}

async function refreshPinnedHighlights(charName) {
  const seconds = radarHighlightSeconds();
  const dropped = [];
  for (const [ballId, entry] of Array.from(radarState.highlights.entries())) {
    try {
      await fetchJSON("/api/radar/highlight", {
        method: "POST",
        body: JSON.stringify({
          character: charName,
          ball_id: ballId,
          slot: entry.slot,
          color: entry.color,
          seconds,
        }),
      });
      entry.lastDrawnAt = Date.now();
    } catch (err) {
      if (err.code === "unknown_object" || err.status === 404) {
        radarState.highlights.delete(ballId);
        dropped.push(entry.name || ballId);
      } else if (err.code === "debug_lines_off" || String(err.message || "").includes("debug_lines_off")) {
        setRadarError(
          err.message ||
            'Debug lines are disabled in EVE Frontier. Enable "Let programs draw debug lines" in Settings → External Programs (Ghost Protocol).'
        );
        break;
      }
    }
  }
  if (dropped.length > 0 && typeof showToast === "function") {
    showToast(`DROPPED GONE TARGET(S): ${dropped.join(", ")}`);
  }
}

function nextFreeRadarSlot() {
  const used = new Set();
  for (const entry of radarState.highlights.values()) {
    used.add(entry.slot);
  }
  return RADAR_SLOTS.find((s) => !used.has(s)) || null;
}

async function toggleRadarHighlight(contact) {
  if (!contact || !contact.ball_id) return;
  const charName = radarState.character;
  if (!charName) {
    setRadarError("Select a connected pilot before highlighting.");
    return;
  }
  const ballId = String(contact.ball_id);
  radarState.selectedBallId = ballId;

  if (radarState.highlights.has(ballId)) {
    // Unhighlight: clear all lines, then redraw remaining pinned slots cleanly.
    radarState.highlights.delete(ballId);
    updateRadarBadges();
    renderRadarAll();
    try {
      await fetchJSON("/api/radar/clear", {
        method: "POST",
        body: JSON.stringify({ character: charName }),
      });
      if (radarState.highlights.size > 0) {
        await refreshPinnedHighlights(charName);
      }
      if (typeof showToast === "function") {
        showToast(`UNHIGHLIGHTED ${contact.name || ballId}`);
      }
    } catch (err) {
      setRadarError(err.message || "Failed to clear highlight");
    }
    restartRadarTimer();
    return;
  }

  const slot = nextFreeRadarSlot();
  if (!slot) {
    const msg = "Max 4 simultaneous highlights (52/64 debug lines). Unhighlight one or Clear Lines first.";
    setRadarError(msg);
    if (typeof showToast === "function") showToast(msg);
    return;
  }
  const color = RADAR_SLOT_COLORS[slot] || "#ff4700";
  const seconds = radarHighlightSeconds();

  try {
    await fetchJSON("/api/radar/highlight", {
      method: "POST",
      body: JSON.stringify({
        character: charName,
        ball_id: ballId,
        slot,
        color,
        seconds,
      }),
    });
    radarState.highlights.set(ballId, {
      slot,
      color,
      name: contact.name || ballId,
      lastDrawnAt: Date.now(),
    });
    setRadarError("");
    if (typeof showToast === "function") {
      showToast(`HIGHLIGHTED ${contact.name || ballId} (box + pointer)`);
    }
  } catch (err) {
    const msg = err.message || "Failed to highlight target";
    setRadarError(msg);
    if (typeof showToast === "function") showToast(`HIGHLIGHT FAILED: ${msg}`);
  }
  updateRadarBadges();
  renderRadarAll();
  restartRadarTimer();
}

async function clearAllRadarLines() {
  const charName = radarState.character;
  if (!charName) return;
  try {
    await fetchJSON("/api/radar/clear", {
      method: "POST",
      body: JSON.stringify({ character: charName }),
    });
    radarState.highlights.clear();
    setRadarError("");
    if (typeof showToast === "function") {
      showToast("CLEARED IN-GAME DEBUG LINES");
    }
  } catch (err) {
    setRadarError(err.message || "Failed to clear debug lines");
  }
  updateRadarBadges();
  renderRadarAll();
  restartRadarTimer();
}

function renderRadarAll() {
  const filtered = getFilteredRadarContacts();
  renderRadarTable(filtered);
  renderRadarScope(filtered);
  renderRadarSelectedMeta();
  updateRadarBadges();
}

function renderRadarSelectedMeta() {
  const meta = document.getElementById("radarSelectedMeta");
  if (!meta) return;
  const ballId = radarState.hoveredBallId || radarState.selectedBallId;
  if (!ballId) {
    meta.textContent = "Click any blip on the scope or row in the table to highlight it in-game (3D box + pointer line).";
    return;
  }
  const ct = (radarState.lastScan?.contacts || []).find((c) => c.ball_id === ballId);
  if (!ct) {
    meta.textContent = `Selected ball_id ${ballId} (outside current scan).`;
    return;
  }
  const pin = radarState.highlights.get(ballId);
  const parts = [
    `${ct.name || ct.ball_id}`,
    `[${ct.category.toUpperCase()}]`,
    fmtRadarDist(ct.distance),
    fmtRadarBearing(ct),
    `ID ${ct.ball_id}`,
  ];
  if (pin) parts.push(`PINNED SLOT ${pin.slot}`);
  meta.textContent = parts.join(" · ");
}

function renderRadarTable(contacts) {
  const body = document.getElementById("radarTableBody");
  const empty = document.getElementById("radarEmpty");
  const meta = document.getElementById("radarContactsMeta");
  const truncWarn = document.getElementById("radarTruncatedWarn");
  if (!body || !empty) return;

  const total = radarState.lastScan?.contacts?.length || 0;
  if (meta) {
    meta.textContent = total === contacts.length ? `${total} contacts` : `${contacts.length} / ${total} shown`;
  }
  if (truncWarn) {
    truncWarn.classList.toggle("hidden", !radarState.lastScan?.truncated);
  }

  body.replaceChildren();
  if (!contacts.length) {
    empty.classList.remove("hidden");
    empty.textContent = total > 0
      ? "No contacts match the current category or search filter."
      : "No contacts scanned yet. Select a live pilot and click SCAN NOW (or keep Auto-scan enabled).";
    return;
  }
  empty.classList.add("hidden");

  for (const ct of contacts) {
    const pin = radarState.highlights.get(ct.ball_id);
    const tr = el("tr", {
      class: pin ? "radar-row-pinned" : ct.ball_id === radarState.selectedBallId ? "radar-row-selected" : "",
      "data-ball-id": ct.ball_id,
    });

    const catTd = el("td", {}, [
      el("span", {
        class: `radar-cat-badge cat-${ct.category}`,
        text: ct.attacking_me ? "ATK!" : ct.category.toUpperCase(),
      }),
    ]);

    const nameCellChildren = [
      el("div", { class: "radar-contact-name", text: ct.name || ct.ball_id }),
    ];
    const subParts = [];
    if (ct.type_name && ct.type_name !== ct.name) subParts.push(ct.type_name);
    else if (ct.group_name) subParts.push(ct.group_name);
    if (ct.emptied) subParts.push("emptied");
    if (ct.static) subParts.push("static cast");
    if (subParts.length) {
      nameCellChildren.push(el("div", { class: "muted small", text: subParts.join(" · ") }));
    }
    const nameTd = el("td", { class: "radar-name-col" }, nameCellChildren);
    nameTd.addEventListener("click", () => {
      radarState.selectedBallId = ct.ball_id;
      renderRadarAll();
    });

    const distTd = el("td", { class: "tech", text: fmtRadarDist(ct.distance) });
    const bearTd = el("td", { class: "tech small", text: fmtRadarBearing(ct) });
    const ownerTd = el("td", { class: "small muted", text: ct.owner_name || "--" });

    const btnChildren = [];
    if (pin) {
      btnChildren.push(
        el("span", { class: "radar-swatch", style: `background:${pin.color};` })
      );
    }
    btnChildren.push(document.createTextNode(pin ? "HIGHLIGHTED" : "HIGHLIGHT"));
    const hlBtn = el(
      "button",
      {
        type: "button",
        class: pin ? "btn btn-xs btn-highlight-active" : "btn btn-xs",
        title: pin
          ? "Click to remove this target's 3D box & pointer line"
          : "Draw 3D wireframe box + pointer line around this target in-game",
      },
      btnChildren
    );
    if (pin) {
      hlBtn.style.borderColor = pin.color;
    }
    hlBtn.addEventListener("click", (ev) => {
      ev.stopPropagation();
      toggleRadarHighlight(ct);
    });
    const actTd = el("td", {}, [hlBtn]);

    tr.append(catTd, nameTd, distTd, bearTd, ownerTd, actTd);
    body.appendChild(tr);
  }
}

function renderRadarScope(contacts) {
  const canvas = document.getElementById("radarCanvas");
  if (!canvas || !canvas.getContext) return;
  const ctx = canvas.getContext("2d");
  const w = canvas.width;
  const h = canvas.height;
  const cx = w / 2;
  const cy = h / 2;
  const maxR = Math.min(cx, cy) - 22;
  const rangeM = Math.max(1000, radarState.rangeMeters || 250000);

  ctx.clearRect(0, 0, w, h);

  // Dark tactical background
  ctx.fillStyle = "#111518";
  ctx.fillRect(0, 0, w, h);

  // Concentric range rings (sqrt radial scale so close & far targets are both readable)
  const ringFracs = [0.25, 0.5, 0.75, 1.0];
  ctx.strokeStyle = "#2c353d";
  ctx.lineWidth = 1;
  for (const frac of ringFracs) {
    const r = maxR * frac;
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.stroke();

    const distAtRing = rangeM * frac * frac;
    ctx.fillStyle = "#6f7a73";
    ctx.font = '10px "Confinium Mono", monospace';
    ctx.textAlign = "left";
    ctx.fillText(fmtRadarDist(distAtRing), cx + 4, cy - r + 11);
  }

  // Crosshair axes
  ctx.strokeStyle = "#222a30";
  ctx.beginPath();
  ctx.moveTo(cx, cy - maxR);
  ctx.lineTo(cx, cy + maxR);
  ctx.moveTo(cx - maxR, cy);
  ctx.lineTo(cx + maxR, cy);
  ctx.stroke();

  // Forward heading cone
  ctx.fillStyle = "rgba(255, 71, 0, 0.06)";
  ctx.beginPath();
  ctx.moveTo(cx, cy);
  ctx.arc(cx, cy, maxR, -Math.PI / 2 - 0.28, -Math.PI / 2 + 0.28);
  ctx.closePath();
  ctx.fill();

  // Nose label
  ctx.fillStyle = "#a6afa8";
  ctx.font = '10px "Confinium Mono", monospace';
  ctx.textAlign = "center";
  ctx.fillText("FWD", cx, 13);

  // Own ship marker at center
  ctx.fillStyle = "#fafae5";
  ctx.beginPath();
  ctx.moveTo(cx, cy - 6);
  ctx.lineTo(cx + 4.5, cy + 5);
  ctx.lineTo(cx, cy + 2.5);
  ctx.lineTo(cx - 4.5, cy + 5);
  ctx.closePath();
  ctx.fill();

  // Plot contacts
  radarState.scopePoints = [];
  for (const ct of contacts) {
    const dist = Math.max(0, Number(ct.distance) || 0);
    const radialFrac = Math.min(1, Math.sqrt(dist / rangeM));
    const r = radialFrac * maxR;

    let angleRad;
    if (ct.has_direction) {
      angleRad = Math.atan2(Number(ct.right) || 0, Number(ct.ahead) || 0);
    } else {
      // Deterministic ring fallback for contacts beyond max_directions.
      const hash = Array.from(String(ct.ball_id)).reduce((acc, ch) => (acc * 31 + ch.charCodeAt(0)) | 0, 0);
      angleRad = ((Math.abs(hash) % 360) * Math.PI) / 180;
    }

    const px = cx + Math.sin(angleRad) * r;
    const py = cy - Math.cos(angleRad) * r;
    const baseColor = RADAR_CAT_COLORS[ct.category] || RADAR_CAT_COLORS.other;
    const pin = radarState.highlights.get(ct.ball_id);
    const isSel = ct.ball_id === radarState.selectedBallId || ct.ball_id === radarState.hoveredBallId;

    // Highlight halo ring in exact in-game slot color
    if (pin || isSel) {
      ctx.strokeStyle = pin ? pin.color : "#fafae5";
      ctx.lineWidth = pin ? 2 : 1.5;
      ctx.beginPath();
      ctx.arc(px, py, pin ? 10 : 8, 0, Math.PI * 2);
      ctx.stroke();
    }

    // Subtle elevation tick from ship-frame up (-1..1)
    if (ct.has_direction) {
      const up = Number(ct.up) || 0;
      if (Math.abs(up) > 0.15) {
        ctx.strokeStyle = baseColor;
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(px, py);
        ctx.lineTo(px, py - up * 10);
        ctx.stroke();
      }
    }

    ctx.fillStyle = baseColor;
    ctx.strokeStyle = baseColor;
    ctx.globalAlpha = ct.has_direction ? 1.0 : 0.45;
    switch (ct.category) {
      case "hostile":
        ctx.beginPath();
        ctx.moveTo(px, py - 6);
        ctx.lineTo(px + 6, py);
        ctx.lineTo(px, py + 6);
        ctx.lineTo(px - 6, py);
        ctx.closePath();
        ctx.fill();
        break;
      case "ship":
        ctx.beginPath();
        ctx.moveTo(px, py - 5);
        ctx.lineTo(px + 4.5, py + 4);
        ctx.lineTo(px - 4.5, py + 4);
        ctx.closePath();
        ctx.fill();
        break;
      case "rift":
        ctx.lineWidth = 2;
        ctx.beginPath();
        ctx.arc(px, py, 5, 0, Math.PI * 2);
        ctx.stroke();
        break;
      case "structure":
        ctx.fillRect(px - 4, py - 4, 8, 8);
        break;
      case "asteroid":
        ctx.fillRect(px - 2, py - 2, 4, 4);
        break;
      default:
        ctx.beginPath();
        ctx.arc(px, py, 3.5, 0, Math.PI * 2);
        ctx.fill();
        break;
    }
    ctx.globalAlpha = 1.0;

    radarState.scopePoints.push({ ball_id: ct.ball_id, x: px, y: py, r: 10, contact: ct });
  }
}

function findScopeHit(canvas, clientX, clientY) {
  const rect = canvas.getBoundingClientRect();
  const scaleX = canvas.width / rect.width;
  const scaleY = canvas.height / rect.height;
  const mx = (clientX - rect.left) * scaleX;
  const my = (clientY - rect.top) * scaleY;
  let best = null;
  let bestDist = 14;
  for (const pt of radarState.scopePoints) {
    const d = Math.hypot(pt.x - mx, pt.y - my);
    if (d < bestDist) {
      bestDist = d;
      best = pt;
    }
  }
  return best;
}

function setupRadar() {
  if (radarState.initialized) return;
  radarState.initialized = true;

  const charSel = document.getElementById("radarCharacter");
  const intervalSel = document.getElementById("radarInterval");
  const rangeSel = document.getElementById("radarRange");
  const catSel = document.getElementById("radarCategoryFilter");
  const searchIn = document.getElementById("radarSearch");
  const autoChk = document.getElementById("radarAutoScan");
  const skipAstChk = document.getElementById("radarSkipAsteroids");
  const scanBtn = document.getElementById("radarScanNowBtn");
  const clearBtn = document.getElementById("radarClearLinesBtn");
  const canvas = document.getElementById("radarCanvas");
  const tooltip = document.getElementById("radarTooltip");

  if (charSel) {
    charSel.addEventListener("change", () => {
      radarState.character = charSel.value;
      radarState.highlights.clear();
      radarState.lastScan = null;
      setRadarError("");
      updateRadarBadges();
      renderRadarAll();
      if (radarState.tabActive && radarState.character) {
        runRadarScan();
      }
      restartRadarTimer();
    });
  }
  if (intervalSel) {
    intervalSel.addEventListener("change", () => {
      radarState.intervalMs = Number(intervalSel.value) || 5000;
      restartRadarTimer();
    });
  }
  if (rangeSel) {
    rangeSel.addEventListener("change", () => {
      radarState.rangeMeters = Number(rangeSel.value) || 250000;
      if (radarState.character) runRadarScan();
    });
  }
  if (catSel) {
    catSel.addEventListener("change", () => {
      radarState.categoryFilter = catSel.value || "all";
      renderRadarAll();
    });
  }
  if (searchIn) {
    searchIn.addEventListener("input", () => {
      radarState.search = searchIn.value || "";
      renderRadarAll();
    });
  }
  if (autoChk) {
    autoChk.addEventListener("change", () => {
      radarState.autoScan = autoChk.checked;
      restartRadarTimer();
    });
  }
  if (skipAstChk) {
    skipAstChk.addEventListener("change", () => {
      radarState.skipAsteroids = skipAstChk.checked;
      if (radarState.character) runRadarScan();
    });
  }
  if (scanBtn) {
    scanBtn.addEventListener("click", () => runRadarScan());
  }
  if (clearBtn) {
    clearBtn.addEventListener("click", () => clearAllRadarLines());
  }

  if (canvas) {
    canvas.addEventListener("mousemove", (ev) => {
      const hit = findScopeHit(canvas, ev.clientX, ev.clientY);
      const nextId = hit ? hit.ball_id : null;
      if (nextId !== radarState.hoveredBallId) {
        radarState.hoveredBallId = nextId;
        renderRadarScope(getFilteredRadarContacts());
        renderRadarSelectedMeta();
      }
      if (tooltip) {
        if (hit) {
          const ct = hit.contact;
          tooltip.textContent = `${ct.name || ct.ball_id} · ${fmtRadarDist(ct.distance)} · ${ct.category.toUpperCase()}`;
          const rect = canvas.getBoundingClientRect();
          tooltip.style.left = `${Math.min(rect.width - 140, Math.max(6, ev.clientX - rect.left + 12))}px`;
          tooltip.style.top = `${Math.max(6, ev.clientY - rect.top - 28)}px`;
          tooltip.classList.remove("hidden");
          canvas.style.cursor = "pointer";
        } else {
          tooltip.classList.add("hidden");
          canvas.style.cursor = "crosshair";
        }
      }
    });
    canvas.addEventListener("mouseleave", () => {
      radarState.hoveredBallId = null;
      if (tooltip) tooltip.classList.add("hidden");
      renderRadarScope(getFilteredRadarContacts());
      renderRadarSelectedMeta();
    });
    canvas.addEventListener("click", (ev) => {
      const hit = findScopeHit(canvas, ev.clientX, ev.clientY);
      if (hit) {
        toggleRadarHighlight(hit.contact);
      }
    });
  }

  if (state?.overview?.characters) {
    syncRadarCharacters(state.overview.characters);
  }
  renderRadarAll();
}
