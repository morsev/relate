(() => {
  "use strict";

  const MONO = "'JetBrains Mono', monospace";
  const GRID_SPACING = 28;
  const POP_IN_MS = 220;

  const canvas = document.getElementById("canvas");
  const ctx = canvas.getContext("2d", { alpha: false });
  const brandMark = document.getElementById("brand-mark");
  const activeDbEl = document.getElementById("active-db-name");
  const btnConnect = document.getElementById("btn-connect");
  const btnVirtual = document.getElementById("btn-virtual");
  const btnHealth = document.getElementById("btn-health");
  const btnFit = document.getElementById("btn-fit");
  const btnSidebar = document.getElementById("btn-sidebar");
  const btnTopDisconnect = document.getElementById("btn-top-disconnect");
  const btnVoice = document.getElementById("btn-voice");
  const zoomPill = document.getElementById("zoom-pill");
  const explorerSidebar = document.getElementById("explorer-sidebar");
  const expConnName = document.getElementById("exp-conn-name");
  const expConnActions = document.getElementById("exp-conn-actions");
  const expConnEngine = document.getElementById("exp-conn-engine");
  const btnExpDisconnect = document.getElementById("btn-exp-disconnect");
  const expSearch = document.getElementById("exp-search");
  const expSearchBeam = document.getElementById("exp-search-beam");
  const expList = document.getElementById("exp-list");
  const emptyHero = document.getElementById("empty-hero");
  const btnHeroDemo = document.getElementById("btn-hero-demo");
  const btnHeroConnect = document.getElementById("btn-hero-connect");
  const stCounts = document.getElementById("st-counts");
  const stLod = document.getElementById("st-lod");
  const stFocus = document.getElementById("st-focus");
  const joinBanner = document.getElementById("join-banner");
  const joinBannerText = document.getElementById("join-banner-text");
  const btnCopyJoin = document.getElementById("btn-copy-join");
  const btnClearJoin = document.getElementById("btn-clear-join");

  const paletteBackdrop = document.getElementById("palette-backdrop");
  const paletteInput = document.getElementById("palette-input");
  const paletteList = document.getElementById("palette-list");

  const connectBackdrop = document.getElementById("connect-backdrop");
  const btnConnectClose = document.getElementById("btn-connect-close");
  const btnModalDemo = document.getElementById("btn-modal-demo");
  const btnModalGo = document.getElementById("btn-modal-go");
  const connError = document.getElementById("conn-error");

  let dpr = window.devicePixelRatio || 1;
  let forceRender = true;
  let lastState = null;
  let isLiveDB = false;
  let activeDBKey = "";
  let spaceDown = false;
  let pointerDown = false;
  let pointerDownPos = { x: 0, y: 0 };
  let lastFrameTime = performance.now();
  let saveLayoutTimer = null;

  // Motion engine (ZenDraw spring displayCam + pop-in)
  const displayCam = { x: 60, y: 60, zoom: 0.9, initialized: false };
  const appearMap = new Map();
  const knownIds = new Set();

  // Command palette state
  let paletteOpen = false;
  let paletteItems = [];
  let paletteIdx = 0;
  let joinSourceId = "";

  function resizeCanvas() {
    dpr = window.devicePixelRatio || 1;
    canvas.width = Math.round(window.innerWidth * dpr);
    canvas.height = Math.round(window.innerHeight * dpr);
    if (window.RelateEngine) {
      window.RelateEngine.setViewport(window.innerWidth, window.innerHeight);
    }
    forceRender = true;
  }

  function easeOutBack(t) {
    const c1 = 1.70158;
    const c3 = c1 + 1;
    return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2);
  }

  function stepMotion(state, now, dt) {
    let cameraSettling = false;
    if (!displayCam.initialized) {
      displayCam.x = state.camera.x;
      displayCam.y = state.camera.y;
      displayCam.zoom = state.camera.zoom;
      displayCam.initialized = true;
    } else if (state.isDragging) {
      // 1:1 zero-lag lock while dragging/panning
      displayCam.x = state.camera.x;
      displayCam.y = state.camera.y;
      displayCam.zoom = state.camera.zoom;
    } else {
      const a = 1 - Math.exp(-18 * dt);
      displayCam.x += (state.camera.x - displayCam.x) * a;
      displayCam.y += (state.camera.y - displayCam.y) * a;
      displayCam.zoom += (state.camera.zoom - displayCam.zoom) * a;
      if (
        Math.abs(state.camera.x - displayCam.x) > 0.08 ||
        Math.abs(state.camera.y - displayCam.y) > 0.08 ||
        Math.abs(state.camera.zoom - displayCam.zoom) > 0.0003
      ) {
        cameraSettling = true;
      } else {
        displayCam.x = state.camera.x;
        displayCam.y = state.camera.y;
        displayCam.zoom = state.camera.zoom;
      }
    }

    let hasPopIns = false;
    for (const tc of state.tables || []) {
      const id = tc.table.id;
      if (!knownIds.has(id)) {
        knownIds.add(id);
        appearMap.set(id, now);
      }
    }
    for (const [id, t0] of appearMap.entries()) {
      if (now - t0 < POP_IN_MS) hasPopIns = true;
      else appearMap.delete(id);
    }
    return { cameraSettling, hasPopIns };
  }

  function drawDotGrid(cam) {
    const step = GRID_SPACING * cam.zoom;
    if (step < 8) return;
    const offX = ((cam.x % step) + step) % step;
    const offY = ((cam.y % step) + step) % step;
    ctx.fillStyle = "rgba(255, 255, 255, 0.065)";
    for (let y = offY; y < window.innerHeight; y += step) {
      for (let x = offX; x < window.innerWidth; x += step) {
        ctx.fillRect(Math.round(x * dpr), Math.round(y * dpr), Math.max(1, dpr), Math.max(1, dpr));
      }
    }
  }

  function render(state, now) {
    const cam = displayCam;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.fillStyle = "#0A0A0A";
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    drawDotGrid(cam);
    ctx.setTransform(dpr * cam.zoom, 0, 0, dpr * cam.zoom, dpr * cam.x, dpr * cam.y);

    // 1. Schema Clusters
    for (const cl of state.clusters || []) {
      ctx.save();
      ctx.fillStyle = "rgba(255, 255, 255, 0.015)";
      ctx.strokeStyle = "rgba(255, 255, 255, 0.06)";
      ctx.lineWidth = 1 / cam.zoom;
      ctx.beginPath();
      ctx.roundRect(cl.x, cl.y, cl.w, cl.h, 14);
      ctx.fill();
      ctx.stroke();

      ctx.font = `500 ${Math.max(12, 13 / Math.max(0.3, cam.zoom))}px ${MONO}`;
      ctx.fillStyle = "#6E6E6E";
      ctx.fillText(`${cl.name} (${cl.count})`, cl.x + 16, cl.y + 24);
      ctx.restore();
    }

    // Build hover neighbor set for smooth dimming
    const focusHover = state.hoverId || state.selectedId || "";
    const neighborSet = new Set();
    if (focusHover) {
      neighborSet.add(focusHover);
      for (const rc of state.relations || []) {
        if (rc.relation.fromTable === focusHover) neighborSet.add(rc.relation.toTable);
        if (rc.relation.toTable === focusHover) neighborSet.add(rc.relation.fromTable);
      }
    }

    // 2. Column-anchored Cubic Bezier FK curves
    for (const rc of state.relations || []) {
      const rel = rc.relation;
      const isConnected = !focusHover || rel.fromTable === focusHover || rel.toTable === focusHover;
      ctx.save();
      ctx.globalAlpha = rc.inJoinPath ? 1 : isConnected ? 0.85 : 0.14;
      ctx.strokeStyle = rc.inJoinPath ? "#D49A6A" : rel.virtual ? "#8A8A8A" : "#6B9AC4";
      ctx.lineWidth = (rc.inJoinPath ? 2.4 : isConnected ? 1.5 : 1.0) / Math.max(0.5, cam.zoom);
      if (rel.virtual) {
        ctx.setLineDash([5, 4]);
      }
      ctx.beginPath();
      ctx.moveTo(rc.from.x, rc.from.y);
      ctx.bezierCurveTo(rc.control.x, rc.control.y, rc.control2.x, rc.control2.y, rc.to.x, rc.to.y);
      ctx.stroke();
      ctx.setLineDash([]);

      // Endpoint dot at target PK
      ctx.fillStyle = ctx.strokeStyle;
      ctx.beginPath();
      ctx.arc(rc.to.x, rc.to.y, 3, 0, Math.PI * 2);
      ctx.fill();
      ctx.restore();
    }

    // 3. Table Cards (with LOD + easeOutBack pop-in)
    const lod = state.lod || "full";
    for (const tc of state.tables || []) {
      const t = tc.table;
      const r = tc.rect;
      const isSel = t.id === state.selectedId;
      const isHov = t.id === state.hoverId;
      const dimmed = focusHover && !neighborSet.has(t.id) && !tc.inJoinPath;

      ctx.save();
      const t0 = appearMap.get(t.id);
      if (t0 !== undefined) {
        const p = Math.min(1, (now - t0) / POP_IN_MS);
        const sc = 0.92 + 0.08 * easeOutBack(p);
        const cx = r.x + r.w / 2;
        const cy = r.y + r.h / 2;
        ctx.translate(cx, cy);
        ctx.scale(sc, sc);
        ctx.translate(-cx, -cy);
        ctx.globalAlpha = p;
      }
      if (dimmed) ctx.globalAlpha *= 0.28;

      let borderCol = "rgba(255, 255, 255, 0.10)";
      if (tc.diffStatus === "added") borderCol = "#6B9AC4";
      else if (tc.diffStatus === "modified") borderCol = "#D49A6A";
      else if (tc.diffStatus === "removed") borderCol = "#E06C75";
      else if (isSel || tc.inJoinPath) borderCol = "#D49A6A";
      else if (isHov) borderCol = "rgba(212, 154, 106, 0.55)";

      ctx.fillStyle = "#121212";
      ctx.strokeStyle = borderCol;
      ctx.lineWidth = (isSel || tc.inJoinPath ? 2 : 1.2) / Math.max(0.5, cam.zoom);
      ctx.beginPath();
      ctx.roundRect(r.x, r.y, r.w, r.h, 10);
      ctx.fill();
      ctx.stroke();

      // Header band
      ctx.fillStyle = "rgba(255, 255, 255, 0.03)";
      ctx.beginPath();
      ctx.roundRect(r.x, r.y, r.w, 38, [10, 10, 0, 0]);
      ctx.fill();

      // Table name
      ctx.font = `500 13px ${MONO}`;
      ctx.fillStyle = isSel ? "#D49A6A" : "#E2E2E2";
      ctx.fillText(t.name, r.x + 12, r.y + 23, r.w - 64);

      // Row estimate + Health dot
      if (t.rowEstimate > 0) {
        ctx.font = `400 10px ${MONO}`;
        ctx.fillStyle = "#6E6E6E";
        ctx.textAlign = "right";
        ctx.fillText(fmtRows(t.rowEstimate), r.x + r.w - (tc.healthCount > 0 ? 22 : 10), r.y + 22);
        ctx.textAlign = "left";
      }
      if (tc.healthCount > 0) {
        ctx.fillStyle = tc.healthSev === "warning" ? "#D49A6A" : "#6B9AC4";
        ctx.beginPath();
        ctx.arc(r.x + r.w - 11, r.y + 19, 3.5, 0, Math.PI * 2);
        ctx.fill();
      }

      // Columns (respecting LOD)
      if (lod !== "cluster") {
        const cols = lod === "compact"
          ? (t.columns || []).filter((c) => c.isPk || c.isFk)
          : (t.columns || []).slice(0, 24);
        let cy = r.y + 38 + 16;
        for (const c of cols) {
          let badge = "";
          let nameCol = "#CFCFCF";
          if (c.isPk) { badge = "PK"; nameCol = "#D49A6A"; }
          else if (c.isFk) { badge = "FK"; nameCol = "#6B9AC4"; }

          if (badge) {
            ctx.font = `500 9px ${MONO}`;
            ctx.fillStyle = nameCol;
            ctx.fillText(badge, r.x + 12, cy);
          }
          ctx.font = `400 11px ${MONO}`;
          ctx.fillStyle = nameCol;
          ctx.fillText(c.name, r.x + 34, cy, r.w - 116);

          ctx.font = `400 10px ${MONO}`;
          ctx.fillStyle = "#707070";
          ctx.textAlign = "right";
          ctx.fillText(c.type + (c.nullable ? "?" : ""), r.x + r.w - 10, cy, 84);
          ctx.textAlign = "left";
          cy += 23;
        }
        if (lod === "full" && (t.columns || []).length > 24) {
          ctx.font = `400 10px ${MONO}`;
          ctx.fillStyle = "#6E6E6E";
          ctx.fillText(`+${t.columns.length - 24} more…`, r.x + 12, cy);
        }
      }
      ctx.restore();
    }
  }

  function fmtRows(n) {
    if (n >= 1e9) return `~${(n / 1e9).toFixed(1)}B`;
    if (n >= 1e6) return `~${(n / 1e6).toFixed(1)}M`;
    if (n >= 1e3) return `~${(n / 1e3).toFixed(1)}k`;
    return `~${n}`;
  }

  function syncChrome(state) {
    const hasDB = state.totalTables > 0;
    emptyHero.hidden = hasDB;
    btnTopDisconnect.hidden = !hasDB;
    expConnActions.hidden = !hasDB;
    expConnName.textContent = hasDB ? (state.databaseName || "schema") : "Disconnected";
    expConnEngine.textContent = hasDB ? (state.engineName || "ddl") : "";
    activeDbEl.textContent = state.databaseName ? `${state.engineName}:${state.databaseName}` : "no database";
    stCounts.textContent = `${state.totalTables} tables · ${state.totalRelations} relations`;
    stLod.textContent = `LOD: ${state.lod}`;
    zoomPill.textContent = `${Math.round((state.camera.zoom || 1) * 100)}%`;
    canvas.style.cursor = spaceDown ? "grab" : state.cursor || "default";
    btnVirtual.classList.toggle("is-active", Boolean(state.showVirtual));

    const hCount = (state.health || []).length;
    btnHealth.textContent = hCount > 0 ? `Health (${hCount})` : "Health";

    if (state.focusRootID) {
      stFocus.hidden = false;
      stFocus.textContent = `Focus: ${state.focusRootID.split(".").pop()} (${state.focusHops}-hop) ×`;
    } else {
      stFocus.hidden = true;
    }

    if (state.joinPath && state.joinPath.tables && state.joinPath.tables.length > 1) {
      joinBanner.hidden = false;
      joinBannerText.textContent = "Join Path: " + state.joinPath.tables.map((t) => t.split(".").pop()).join(" → ");
    } else {
      joinBanner.hidden = true;
    }

    renderExplorer(state);
  }

  let savedConnsCache = [];
  async function refreshSavedConnections() {
    try {
      const res = await fetch("/api/connections");
      if (res.ok) savedConnsCache = await res.json();
    } catch (_) {}
    if (lastState) renderExplorer(lastState);
  }

  function renderExplorer(state) {
    if (!expList) return;
    const filter = (expSearch.value || "").trim().toLowerCase();
    expSearchBeam.classList.toggle("is-active", filter.length > 0);
    expList.innerHTML = "";

    if (!state || state.totalTables === 0) {
      const hdr = document.createElement("div");
      hdr.className = "exp-schema-label";
      hdr.textContent = "Quick Start";
      expList.appendChild(hdr);

      const demoRow = document.createElement("div");
      demoRow.className = "exp-row";
      demoRow.innerHTML = `<span>Demo SaaS (SQLite)</span><span class="exp-row-meta" style="color:var(--amber)">7 tbls</span>`;
      demoRow.addEventListener("click", () => loadDemoDB());
      expList.appendChild(demoRow);

      const connRow = document.createElement("div");
      connRow.className = "exp-row";
      connRow.innerHTML = `<span>+ Connect Live DB…</span><span class="exp-row-meta">5 engines</span>`;
      connRow.addEventListener("click", () => { connectBackdrop.hidden = false; });
      expList.appendChild(connRow);

      if (savedConnsCache.length > 0) {
        const sh = document.createElement("div");
        sh.className = "exp-schema-label";
        sh.textContent = "Saved Connections (DPAPI)";
        expList.appendChild(sh);
        for (const p of savedConnsCache) {
          const r = document.createElement("div");
          r.className = "exp-row";
          r.innerHTML = `<span>${p.name}</span><span class="exp-row-meta">${p.engine}</span>`;
          r.addEventListener("click", () => connectSavedProfile(p.id));
          expList.appendChild(r);
        }
      }
      return;
    }

    const tables = window.RelateEngine ? JSON.parse(window.RelateEngine.searchTables() || "[]") : [];
    const healthByTbl = new Map();
    for (const h of state.health || []) {
      const prev = healthByTbl.get(h.tableId);
      if (!prev || h.severity === "warning") healthByTbl.set(h.tableId, h.severity);
    }

    const bySchema = new Map();
    for (const t of tables) {
      const hay = `${t.id} ${(t.columns || []).join(" ")}`.toLowerCase();
      if (filter && !hay.includes(filter)) continue;
      const sc = t.schema || "public";
      if (!bySchema.has(sc)) bySchema.set(sc, []);
      bySchema.get(sc).push(t);
    }

    for (const [sc, list] of bySchema.entries()) {
      const lbl = document.createElement("div");
      lbl.className = "exp-schema-label";
      lbl.textContent = `${sc} (${list.length})`;
      expList.appendChild(lbl);

      for (const t of list) {
        const row = document.createElement("div");
        row.className = "exp-row" + (t.id === state.selectedId ? " is-selected" : "");
        const sev = healthByTbl.get(t.id);
        const dot = sev ? `<span class="exp-dot" style="background:${sev === "warning" ? "#D49A6A" : "#6B9AC4"}"></span>` : "";
        row.innerHTML = `<span>${t.name}</span><span class="exp-row-meta">${dot}${(t.columns || []).length}c</span>`;
        row.addEventListener("click", () => {
          window.RelateEngine.focusOnTable(t.id);
          forceRender = true;
          const raw = window.RelateEngine.getRenderState(true);
          if (raw) {
            lastState = JSON.parse(raw);
            syncChrome(lastState);
            const tc = (lastState.tables || []).find((x) => x.table.id === t.id);
            if (tc) {
              const rels = (lastState.relations || []).map((r) => r.relation);
              window.RelateDrawer.openTable(tc.table, rels, lastState.health, isLiveDB);
            }
          }
        });
        expList.appendChild(row);
      }
    }
  }

  async function disconnectDB() {
    if (window.RelateMotionUI) {
      window.RelateMotionUI.triggerWave("horizontal", 0.1, 0.5);
      window.RelateMotionUI.setWorking(false, "Disconnected");
    }
    try {
      await fetch("/api/disconnect", { method: "POST" });
    } catch (_) {}
    isLiveDB = false;
    activeDBKey = "";
    knownIds.clear();
    displayCam.initialized = false;
    window.RelateDrawer.close();
    if (window.RelateEngine) {
      window.RelateEngine.clear();
    }
    forceRender = true;
    await refreshSavedConnections();
  }

  async function connectSavedProfile(profileId) {
    if (window.RelateMotionUI) window.RelateMotionUI.setWorking(true, "Connecting…");
    try {
      const res = await fetch("/api/connect", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ profileId }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "connection failed");
      isLiveDB = true;
      activeDBKey = data.dbKey || "";
      knownIds.clear();
      displayCam.initialized = false;
      window.RelateEngine.loadSchema(JSON.stringify(data.schema), JSON.stringify(data.layout || {}));
      if (window.RelateMotionUI) window.RelateMotionUI.triggerWave("vertical", 0.5, 0.85);
      forceRender = true;
    } catch (err) {
      console.error(err);
    } finally {
      if (window.RelateMotionUI) window.RelateMotionUI.setWorking(false, "Ready");
    }
  }

  function frameLoop(now) {
    const dt = Math.min(0.05, Math.max(0.001, (now - lastFrameTime) / 1000));
    lastFrameTime = now;

    if (window.RelateEngine) {
      const raw = window.RelateEngine.getRenderState(forceRender);
      forceRender = false;
      let dirty = false;
      if (raw) {
        lastState = JSON.parse(raw);
        dirty = true;
        syncChrome(lastState);
      }
      if (lastState) {
        const anim = stepMotion(lastState, now, dt);
        if (dirty || anim.cameraSettling || anim.hasPopIns) {
          render(lastState, now);
        }
      }
    }
    requestAnimationFrame(frameLoop);
  }

  function scheduleLayoutSave() {
    if (!activeDBKey || !window.RelateEngine) return;
    clearTimeout(saveLayoutTimer);
    saveLayoutTimer = setTimeout(() => {
      const positions = JSON.parse(window.RelateEngine.savedPositions() || "{}");
      fetch("/api/layout", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ dbKey: activeDBKey, positions }),
      }).catch(() => {});
    }, 500);
  }

  async function loadDemoDB() {
    connError.hidden = true;
    if (window.RelateMotionUI) window.RelateMotionUI.setWorking(true, "Loading demo…");
    try {
      const res = await fetch("/api/demo", { method: "POST" });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "demo failed");
      isLiveDB = true;
      activeDBKey = data.dbKey || "sqlite:demo-saas.db";
      knownIds.clear();
      displayCam.initialized = false;
      window.RelateEngine.loadSchema(JSON.stringify(data.schema), JSON.stringify(data.layout || {}));
      connectBackdrop.hidden = true;
      if (window.RelateMotionUI) window.RelateMotionUI.triggerWave("vertical", 0.5, 0.55);
      forceRender = true;
    } finally {
      if (window.RelateMotionUI) window.RelateMotionUI.setWorking(false, "Ready");
    }
  }

  async function connectLiveDB() {
    connError.hidden = true;
    if (window.RelateMotionUI) window.RelateMotionUI.setWorking(true, "Introspecting…");
    const engine = document.getElementById("conn-engine").value;
    const dsn = document.getElementById("conn-dsn").value.trim();
    const saveName = document.getElementById("conn-name").value.trim();
    const sshHost = document.getElementById("ssh-host").value.trim();
    let ssh = null;
    if (sshHost) {
      const rem = document.getElementById("ssh-remote").value.trim().split(":");
      ssh = {
        host: sshHost,
        user: document.getElementById("ssh-user").value.trim(),
        privateKeyPath: document.getElementById("ssh-key").value.trim(),
        remoteHost: rem[0] || "",
        remotePort: parseInt(rem[1] || "5432", 10),
      };
    }
    try {
      const res = await fetch("/api/connect", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ engine, dsn, saveName, ssh }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "connection failed");
      isLiveDB = true;
      activeDBKey = data.dbKey || "";
      knownIds.clear();
      displayCam.initialized = false;
      window.RelateEngine.loadSchema(JSON.stringify(data.schema), JSON.stringify(data.layout || {}));
      connectBackdrop.hidden = true;
      if (window.RelateMotionUI) window.RelateMotionUI.triggerWave("vertical", 0.5, 0.6);
      forceRender = true;
      refreshSavedConnections();
    } catch (err) {
      connError.textContent = err.message;
      connError.hidden = false;
    } finally {
      if (window.RelateMotionUI) window.RelateMotionUI.setWorking(false, "Ready");
    }
  }

  // Command Palette
  function openPalette(prefix = "") {
    paletteOpen = true;
    paletteBackdrop.hidden = false;
    paletteInput.value = prefix;
    paletteIdx = 0;
    renderPalette();
    requestAnimationFrame(() => paletteInput.focus());
  }

  function closePalette() {
    paletteOpen = false;
    paletteBackdrop.hidden = true;
  }

  function buildPaletteItems(q) {
    const isCmd = q.startsWith(">");
    const term = (isCmd ? q.slice(1) : q).trim().toLowerCase();
    const cmds = [
      { title: "Connect Live Database…", hint: "PG / MySQL / SQLite / MSSQL / Oracle", run: () => { closePalette(); connectBackdrop.hidden = false; } },
      { title: "Disconnect Database", hint: "close session", run: () => { closePalette(); disconnectDB(); } },
      { title: "Explore Demo SQLite Database", hint: "sample SaaS", run: () => { closePalette(); loadDemoDB(); } },
      { title: "Toggle Voice Ring & Position", hint: "audio", run: () => { closePalette(); if (window.RelateMotionUI) window.RelateMotionUI.toggleVoiceSheet(); } },
      { title: "Toggle Virtual *_id Relations", hint: "dashed", run: () => { closePalette(); window.RelateEngine.setShowVirtual(!(lastState && lastState.showVirtual)); forceRender = true; } },
      { title: "Catalog Health X-Ray", hint: "metadata", run: () => { closePalette(); window.RelateDrawer.openHealth(lastState ? lastState.health : []); } },
      { title: "Fit Schema to View", hint: "0", run: () => { closePalette(); window.RelateEngine.fitToView(); forceRender = true; } },
      { title: "Clear N-Hop Focus Mode", hint: "overview", run: () => { closePalette(); window.RelateEngine.setFocusNeighborhood("", 0); forceRender = true; } },
    ];
    if (lastState && lastState.selectedId) {
      const sel = lastState.selectedId;
      cmds.unshift(
        { title: `Focus 1-Hop around ${sel}`, hint: "neighborhood", run: () => { closePalette(); window.RelateEngine.setFocusNeighborhood(sel, 1); forceRender = true; } },
        { title: `Focus 2-Hops around ${sel}`, hint: "neighborhood", run: () => { closePalette(); window.RelateEngine.setFocusNeighborhood(sel, 2); forceRender = true; } },
        { title: `Shortest Join Path: Start from ${sel}`, hint: "then pick target", run: () => { joinSourceId = sel; paletteInput.value = ""; renderPalette(); } }
      );
    }

    if (isCmd) {
      return cmds.filter((c) => !term || c.title.toLowerCase().includes(term));
    }

    const tables = window.RelateEngine ? JSON.parse(window.RelateEngine.searchTables() || "[]") : [];
    const items = [];
    for (const t of tables) {
      const hay = `${t.id} ${(t.columns || []).join(" ")}`.toLowerCase();
      if (!term || hay.includes(term)) {
        items.push({
          title: joinSourceId ? `Join Path: ${joinSourceId.split(".").pop()} → ${t.name}` : t.id,
          hint: `${(t.columns || []).length} cols`,
          run: () => {
            closePalette();
            if (joinSourceId) {
              window.RelateEngine.computeJoinPath(joinSourceId, t.id);
              joinSourceId = "";
            } else {
              window.RelateEngine.focusOnTable(t.id);
            }
            forceRender = true;
          },
        });
      }
    }
    return [...items.slice(0, 30), ...cmds.filter((c) => !term || c.title.toLowerCase().includes(term))];
  }

  function renderPalette() {
    paletteItems = buildPaletteItems(paletteInput.value);
    if (paletteIdx >= paletteItems.length) paletteIdx = 0;
    paletteList.innerHTML = "";
    paletteItems.forEach((it, idx) => {
      const row = document.createElement("div");
      row.className = "palette-row" + (idx === paletteIdx ? " is-selected" : "");
      row.innerHTML = `<span>${it.title}</span><span class="palette-hint">${it.hint || ""}</span>`;
      row.addEventListener("click", () => it.run());
      paletteList.appendChild(row);
    });
  }

  // Events
  window.addEventListener("resize", resizeCanvas);

  canvas.addEventListener("pointerdown", (e) => {
    if (!window.RelateEngine) return;
    pointerDown = true;
    pointerDownPos = { x: e.clientX, y: e.clientY };
    canvas.setPointerCapture(e.pointerId);
    window.RelateEngine.onPointerDown(e.clientX, e.clientY, e.buttons, spaceDown);
  });

  canvas.addEventListener("pointermove", (e) => {
    if (!window.RelateEngine) return;
    window.RelateEngine.onPointerMove(e.clientX, e.clientY);
  });

  canvas.addEventListener("pointerup", (e) => {
    if (!window.RelateEngine) return;
    if (pointerDown) {
      const moved = Math.hypot(e.clientX - pointerDownPos.x, e.clientY - pointerDownPos.y);
      pointerDown = false;
      window.RelateEngine.onPointerUp();
      if (moved > 4) {
        scheduleLayoutSave();
      } else if (lastState && lastState.selectedId) {
        const tc = (lastState.tables || []).find((x) => x.table.id === lastState.selectedId);
        if (tc) {
          const rels = (lastState.relations || []).map((r) => r.relation);
          window.RelateDrawer.openTable(tc.table, rels, lastState.health, isLiveDB);
        }
      }
    }
  });

  canvas.addEventListener("wheel", (e) => {
    if (!window.RelateEngine) return;
    e.preventDefault();
    window.RelateEngine.onWheel(e.deltaX, e.deltaY, e.ctrlKey || e.metaKey, e.clientX, e.clientY);
  }, { passive: false });

  // Drag & Drop .sql DDL files right onto the canvas (100% WASM offline parser!)
  window.addEventListener("dragover", (e) => e.preventDefault());
  window.addEventListener("drop", async (e) => {
    e.preventDefault();
    const file = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
    if (!file || !window.RelateEngine) return;
    const text = await file.text();
    isLiveDB = false;
    activeDBKey = "";
    knownIds.clear();
    displayCam.initialized = false;
    window.RelateEngine.parseSQL(text, file.name);
    forceRender = true;
  });

  window.addEventListener("keydown", (e) => {
    const mod = e.ctrlKey || e.metaKey;
    const key = e.key.toLowerCase();
    if (mod && e.shiftKey && key === "p") { e.preventDefault(); openPalette(">"); return; }
    if (mod && !e.shiftKey && key === "p") { e.preventDefault(); openPalette(""); return; }
    if (paletteOpen) {
      if (e.key === "Escape") { e.preventDefault(); joinSourceId = ""; closePalette(); }
      else if (e.key === "ArrowDown") { e.preventDefault(); paletteIdx = (paletteIdx + 1) % Math.max(1, paletteItems.length); renderPalette(); }
      else if (e.key === "ArrowUp") { e.preventDefault(); paletteIdx = (paletteIdx - 1 + Math.max(1, paletteItems.length)) % Math.max(1, paletteItems.length); renderPalette(); }
      else if (e.key === "Enter" && paletteItems[paletteIdx]) { e.preventDefault(); paletteItems[paletteIdx].run(); }
      return;
    }
    if (e.target && (e.target.tagName === "INPUT" || e.target.tagName === "SELECT" || e.target.tagName === "TEXTAREA")) return;
    if (e.code === "Space") { spaceDown = true; canvas.style.cursor = "grab"; }
    else if (e.key === "[") { explorerSidebar.classList.toggle("is-collapsed"); btnSidebar.classList.toggle("is-active", !explorerSidebar.classList.contains("is-collapsed")); }
    else if (key === "0" && window.RelateEngine) { window.RelateEngine.fitToView(); forceRender = true; }
    else if (e.key === "Escape") { window.RelateDrawer.close(); connectBackdrop.hidden = true; }
  });

  window.addEventListener("keyup", (e) => {
    if (e.code === "Space") { spaceDown = false; }
  });

  paletteInput.addEventListener("input", () => { paletteIdx = 0; renderPalette(); });
  paletteBackdrop.addEventListener("click", (e) => { if (e.target === paletteBackdrop) closePalette(); });
  brandMark.addEventListener("click", () => openPalette(">"));
  btnConnect.addEventListener("click", () => { connectBackdrop.hidden = false; });
  btnHeroConnect.addEventListener("click", () => { connectBackdrop.hidden = false; });
  btnConnectClose.addEventListener("click", () => { connectBackdrop.hidden = true; });
  btnHeroDemo.addEventListener("click", () => loadDemoDB());
  btnModalDemo.addEventListener("click", () => loadDemoDB());
  btnModalGo.addEventListener("click", () => connectLiveDB());
  btnFit.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.fitToView(); forceRender = true; } });
  zoomPill.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.fitToView(); forceRender = true; } });
  btnVirtual.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.setShowVirtual(!(lastState && lastState.showVirtual)); forceRender = true; } });
  btnHealth.addEventListener("click", () => window.RelateDrawer.openHealth(lastState ? lastState.health : []));
  btnSidebar.addEventListener("click", () => {
    explorerSidebar.classList.toggle("is-collapsed");
    btnSidebar.classList.toggle("is-active", !explorerSidebar.classList.contains("is-collapsed"));
  });
  btnExpDisconnect.addEventListener("click", () => disconnectDB());
  btnTopDisconnect.addEventListener("click", () => disconnectDB());
  btnVoice.addEventListener("click", () => { if (window.RelateMotionUI) window.RelateMotionUI.toggleVoiceSheet(); });
  expSearch.addEventListener("input", () => { if (lastState) renderExplorer(lastState); });

  const gooFit = document.getElementById("goo-fit");
  const gooVirt = document.getElementById("goo-virt");
  const gooHealth = document.getElementById("goo-health");
  const gooVoice = document.getElementById("goo-voice");
  if (gooFit) gooFit.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.fitToView(); forceRender = true; } });
  if (gooVirt) gooVirt.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.setShowVirtual(!(lastState && lastState.showVirtual)); forceRender = true; } });
  if (gooHealth) gooHealth.addEventListener("click", () => window.RelateDrawer.openHealth(lastState ? lastState.health : []));
  if (gooVoice) gooVoice.addEventListener("click", () => { if (window.RelateMotionUI) window.RelateMotionUI.toggleVoiceSheet(); });
  stFocus.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.setFocusNeighborhood("", 0); forceRender = true; } });
  btnClearJoin.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.clearJoinPath(); forceRender = true; } });
  btnCopyJoin.addEventListener("click", () => {
    if (lastState && lastState.joinPath && lastState.joinPath.sql) {
      navigator.clipboard.writeText(lastState.joinPath.sql).catch(() => {});
      btnCopyJoin.textContent = "Copied!";
      setTimeout(() => { btnCopyJoin.textContent = "Copy SQL"; }, 1200);
    }
  });

  window.RelateDrawer.configure({
    onFollow(targetTableId, targetCol, val) {
      if (!window.RelateEngine) return;
      window.RelateEngine.focusOnTable(targetTableId);
      forceRender = true;
      const raw = window.RelateEngine.getRenderState(true);
      if (raw) {
        lastState = JSON.parse(raw);
        const tc = (lastState.tables || []).find((x) => x.table.id === targetTableId);
        if (tc) {
          const rels = (lastState.relations || []).map((r) => r.relation);
          window.RelateDrawer.openTable(tc.table, rels, lastState.health, isLiveDB, { col: targetCol, val });
        }
      }
    },
    onFocusHops(tableId, hops) {
      if (window.RelateEngine) {
        window.RelateEngine.setFocusNeighborhood(tableId, hops);
        forceRender = true;
      }
    },
  });

  async function init() {
    resizeCanvas();
    const go = new Go();
    const res = await WebAssembly.instantiateStreaming(fetch("main.wasm"), go.importObject);
    go.run(res.instance);
    while (!window.RelateEngine) {
      await new Promise((r) => requestAnimationFrame(r));
    }
    window.RelateEngine.setViewport(window.innerWidth, window.innerHeight);
    if (window.RelateMotionUI) window.RelateMotionUI.init();
    refreshSavedConnections();
    if (document.fonts && document.fonts.load) {
      await Promise.race([
        document.fonts.load('400 13px "JetBrains Mono"'),
        new Promise((r) => setTimeout(r, 400)),
      ]);
    }
    forceRender = true;
    requestAnimationFrame(frameLoop);
  }

  init().catch((err) => console.error("Relate init error:", err));
})();
