(() => {
  "use strict";

  const MONO = "'JetBrains Mono', monospace";
  const GRID_SPACING = 28;
  const POP_IN_MS = 260;

  const canvas = document.getElementById("canvas");
  const ctx = canvas.getContext("2d", { alpha: false });
  const brandMark = document.getElementById("brand-mark");
  const brandEngineMono = document.getElementById("brand-engine-mono");
  const activeDbEl = document.getElementById("active-db-name");
  const btnConnect = document.getElementById("btn-connect");
  const btnDisconnect = document.getElementById("btn-disconnect");
  const btnLayout = document.getElementById("btn-layout");
  const layoutLabel = document.getElementById("layout-label");
  const layoutPopover = document.getElementById("layout-popover");
  const btnRearrange = document.getElementById("btn-rearrange");
  const btnVirtual = document.getElementById("btn-virtual");
  const btnHealth = document.getElementById("btn-health");
  const btnFit = document.getElementById("btn-fit");
  const zoomPill = document.getElementById("zoom-pill");
  const emptyHero = document.getElementById("empty-hero");
  const btnHeroDemo = document.getElementById("btn-hero-demo");
  const btnHeroDrop = document.getElementById("btn-hero-drop");
  const ddlFileInput = document.getElementById("ddl-file-input");
  const engineDock = document.getElementById("engine-dock");
  const savedWrap = document.getElementById("saved-connections-wrap");
  const savedList = document.getElementById("saved-connections-list");
  const connEngineEl = document.getElementById("conn-engine");
  const connDsnEl = document.getElementById("conn-dsn");
  const connProtoHint = document.getElementById("conn-proto-hint");
  const modalEngines = document.getElementById("modal-engines");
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

  // Motion engine (smooth spring camera, staggered pop-in, animated hover dimming & flow)
  const displayCam = { x: 60, y: 60, zoom: 0.9, initialized: false };
  const appearMap = new Map();
  const knownIds = new Set();
  const nodeAlpha = new Map(); // id -> current smooth opacity
  const nodeLift = new Map();  // id -> current smooth hover/select lift 0..1
  const edgeAlpha = new Map(); // id -> current smooth opacity
  const displayPos = new Map(); // id -> { x, y } smooth morphing position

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

  function evalCubic(p0, p1, p2, p3, t) {
    const u = 1 - t;
    const uu = u * u;
    const tt = t * t;
    return {
      x: uu * u * p0.x + 3 * uu * t * p1.x + 3 * u * tt * p2.x + tt * t * p3.x,
      y: uu * u * p0.y + 3 * uu * t * p1.y + 3 * u * tt * p2.y + tt * t * p3.y,
    };
  }

  function stepMotion(state, now, dt) {
    let settling = false;
    if (!displayCam.initialized) {
      displayCam.x = state.camera.x;
      displayCam.y = state.camera.y;
      displayCam.zoom = state.camera.zoom;
      displayCam.initialized = true;
    } else if (state.isDragging) {
      displayCam.x = state.camera.x;
      displayCam.y = state.camera.y;
      displayCam.zoom = state.camera.zoom;
    } else {
      const a = 1 - Math.exp(-16 * dt);
      displayCam.x += (state.camera.x - displayCam.x) * a;
      displayCam.y += (state.camera.y - displayCam.y) * a;
      displayCam.zoom += (state.camera.zoom - displayCam.zoom) * a;
      if (
        Math.abs(state.camera.x - displayCam.x) > 0.08 ||
        Math.abs(state.camera.y - displayCam.y) > 0.08 ||
        Math.abs(state.camera.zoom - displayCam.zoom) > 0.0003
      ) {
        settling = true;
      } else {
        displayCam.x = state.camera.x;
        displayCam.y = state.camera.y;
        displayCam.zoom = state.camera.zoom;
      }
    }

    // Staggered pop-in for newly appearing tables
    let stagger = 0;
    for (const tc of state.tables || []) {
      const id = tc.table.id;
      if (!knownIds.has(id)) {
        knownIds.add(id);
        appearMap.set(id, now + stagger);
        stagger = Math.min(220, stagger + 28);
      }
    }
    for (const [id, t0] of appearMap.entries()) {
      if (now - t0 < POP_IN_MS) settling = true;
      else appearMap.delete(id);
    }

    // Smooth hover/selection dimming & card lift interpolation
    const focusHover = state.hoverId || state.selectedId || "";
    const neighborSet = new Set();
    if (focusHover) {
      neighborSet.add(focusHover);
      for (const rc of state.relations || []) {
        if (rc.relation.fromTable === focusHover) neighborSet.add(rc.relation.toTable);
        if (rc.relation.toTable === focusHover) neighborSet.add(rc.relation.fromTable);
      }
    }

    const fadeA = 1 - Math.exp(-14 * dt);
    const posA = 1 - Math.exp(-13 * dt);
    for (const tc of state.tables || []) {
      const id = tc.table.id;
      if (!displayPos.has(id) || state.isDragging) {
        displayPos.set(id, { x: tc.rect.x, y: tc.rect.y });
      } else {
        const curP = displayPos.get(id);
        const dx = tc.rect.x - curP.x;
        const dy = tc.rect.y - curP.y;
        if (Math.abs(dx) > 0.35 || Math.abs(dy) > 0.35) {
          curP.x += dx * posA;
          curP.y += dy * posA;
          settling = true;
        } else {
          curP.x = tc.rect.x;
          curP.y = tc.rect.y;
        }
      }
      const targetAlpha = focusHover && !neighborSet.has(id) && !tc.inJoinPath ? 0.24 : 1.0;
      const targetLift = id === state.hoverId || id === state.selectedId ? 1.0 : 0.0;
      const curA = nodeAlpha.has(id) ? nodeAlpha.get(id) : 1.0;
      const curL = nodeLift.has(id) ? nodeLift.get(id) : 0.0;
      const nextA = curA + (targetAlpha - curA) * fadeA;
      const nextL = curL + (targetLift - curL) * fadeA;
      if (Math.abs(nextA - targetAlpha) > 0.005 || Math.abs(nextL - targetLift) > 0.005) {
        settling = true;
        nodeAlpha.set(id, nextA);
        nodeLift.set(id, nextL);
      } else {
        nodeAlpha.set(id, targetAlpha);
        nodeLift.set(id, targetLift);
      }
    }

    let hasActiveFlow = false;
    for (const rc of state.relations || []) {
      const rel = rc.relation;
      const isConnected = !focusHover || rel.fromTable === focusHover || rel.toTable === focusHover;
      if ((focusHover && isConnected) || rc.inJoinPath) hasActiveFlow = true;
      const targetA = rc.inJoinPath ? 1.0 : isConnected ? 0.88 : 0.12;
      const curA = edgeAlpha.has(rel.id) ? edgeAlpha.get(rel.id) : targetA;
      const nextA = curA + (targetA - curA) * fadeA;
      if (Math.abs(nextA - targetA) > 0.005) {
        settling = true;
        edgeAlpha.set(rel.id, nextA);
      } else {
        edgeAlpha.set(rel.id, targetA);
      }
    }

    return { settling, hasActiveFlow };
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

  function drawChevronArrow(tip, ctrl, color, zoom) {
    const dx = tip.x - ctrl.x;
    const dy = tip.y - ctrl.y;
    if (Math.hypot(dx, dy) < 1e-3) return;
    const ang = Math.atan2(dy, dx);
    const len = 8.2 / Math.max(0.65, zoom);
    const spread = Math.PI / 5.2;
    ctx.strokeStyle = color;
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    ctx.beginPath();
    ctx.moveTo(tip.x - len * Math.cos(ang - spread), tip.y - len * Math.sin(ang - spread));
    ctx.lineTo(tip.x, tip.y);
    ctx.lineTo(tip.x - len * Math.cos(ang + spread), tip.y - len * Math.sin(ang + spread));
    ctx.stroke();
  }

  function render(state, now) {
    const cam = displayCam;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.fillStyle = "#0A0A0A";
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    // Subtle Studio dual-corner ambient glow (matches Home Launchpad 1:1)
    const gAmber = ctx.createRadialGradient(
      canvas.width * 0.2, canvas.height * 0.24, 0,
      canvas.width * 0.2, canvas.height * 0.24, canvas.width * 0.45
    );
    gAmber.addColorStop(0, "rgba(212, 154, 106, 0.045)");
    gAmber.addColorStop(1, "rgba(10, 10, 10, 0)");
    ctx.fillStyle = gAmber;
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    const gSlate = ctx.createRadialGradient(
      canvas.width * 0.82, canvas.height * 0.78, 0,
      canvas.width * 0.82, canvas.height * 0.78, canvas.width * 0.42
    );
    gSlate.addColorStop(0, "rgba(107, 154, 196, 0.045)");
    gSlate.addColorStop(1, "rgba(10, 10, 10, 0)");
    ctx.fillStyle = gSlate;
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    drawDotGrid(cam);
    ctx.setTransform(dpr * cam.zoom, 0, 0, dpr * cam.zoom, dpr * cam.x, dpr * cam.y);

    // 1. Schema Clusters (refined studio frame + floating header pill)
    for (const cl of state.clusters || []) {
      ctx.save();
      ctx.fillStyle = "rgba(255, 255, 255, 0.012)";
      ctx.strokeStyle = "rgba(255, 255, 255, 0.055)";
      ctx.lineWidth = 1 / cam.zoom;
      ctx.beginPath();
      ctx.roundRect(cl.x, cl.y, cl.w, cl.h, 16);
      ctx.fill();
      ctx.stroke();

      const labelText = `${cl.name} · ${cl.count}`;
      ctx.font = `500 10.5px ${MONO}`;
      const lw = ctx.measureText(labelText).width + 16;
      ctx.fillStyle = "rgba(18, 18, 18, 0.9)";
      ctx.strokeStyle = "rgba(255, 255, 255, 0.08)";
      ctx.beginPath();
      ctx.roundRect(cl.x + 14, cl.y + 10, lw, 22, 6);
      ctx.fill();
      ctx.stroke();

      ctx.fillStyle = "#7E7E7E";
      ctx.fillText(labelText, cl.x + 22, cl.y + 24);
      ctx.restore();
    }

    const focusHover = state.hoverId || state.selectedId || "";

    // Precompute morph offsets so FK curves stay glued to cards while gliding between layouts
    const morphOffset = new Map();
    for (const tc of state.tables || []) {
      const dp = displayPos.get(tc.table.id);
      if (dp) {
        morphOffset.set(tc.table.id, { dx: dp.x - tc.rect.x, dy: dp.y - tc.rect.y });
      }
    }

    // 2. Column-anchored Cubic Bezier FK curves + crisp chevron arrows + animated flow bead
    for (const rc of state.relations || []) {
      const rel = rc.relation;
      const isConnected = !focusHover || rel.fromTable === focusHover || rel.toTable === focusHover;
      const isActive = (Boolean(focusHover) && isConnected) || rc.inJoinPath;
      const alpha = edgeAlpha.has(rel.id) ? edgeAlpha.get(rel.id) : 0.85;
      const col = rc.inJoinPath ? "#D49A6A" : rel.virtual ? "#8A8A8A" : "#6B9AC4";

      const fOff = morphOffset.get(rel.fromTable) || { dx: 0, dy: 0 };
      const tOff = morphOffset.get(rel.toTable) || { dx: 0, dy: 0 };
      const p0 = { x: rc.from.x + fOff.dx, y: rc.from.y + fOff.dy };
      const p1 = { x: rc.control.x + fOff.dx, y: rc.control.y + fOff.dy };
      const p2 = { x: rc.control2.x + tOff.dx, y: rc.control2.y + tOff.dy };
      const p3 = { x: rc.to.x + tOff.dx, y: rc.to.y + tOff.dy };

      ctx.save();
      ctx.globalAlpha = alpha;
      ctx.strokeStyle = col;
      ctx.lineWidth = (rc.inJoinPath ? 2.2 : isActive ? 1.65 : 1.15) / Math.max(0.55, cam.zoom);
      if (rel.virtual) ctx.setLineDash([5, 4]);
      ctx.beginPath();
      ctx.moveTo(p0.x, p0.y);
      ctx.bezierCurveTo(p1.x, p1.y, p2.x, p2.y, p3.x, p3.y);
      ctx.stroke();
      ctx.setLineDash([]);

      // Origin anchor dot on FK side + crisp directional chevron at PK target
      ctx.fillStyle = "#0A0A0A";
      ctx.beginPath();
      ctx.arc(p0.x, p0.y, 2.8, 0, Math.PI * 2);
      ctx.fill();
      ctx.stroke();

      drawChevronArrow(p3, p2, col, cam.zoom);

      // Smooth flowing directional bead along active connections (FK -> PK)
      if (isActive && alpha > 0.35) {
        const phase = (now / 1400) % 1;
        const pt = evalCubic(p0, p1, p2, p3, phase);
        ctx.fillStyle = rc.inJoinPath ? "#F2D2B4" : "#A6CCE8";
        ctx.beginPath();
        ctx.arc(pt.x, pt.y, 2.6 / Math.max(0.65, cam.zoom), 0, Math.PI * 2);
        ctx.fill();
      }
      ctx.restore();
    }

    // 3. Table Cards (LOD + staggered easeOutBack pop-in + smooth morph & lift)
    const lod = state.lod || "full";
    for (const tc of state.tables || []) {
      const t = tc.table;
      const dp = displayPos.get(t.id);
      const r = dp ? { x: dp.x, y: dp.y, w: tc.rect.w, h: tc.rect.h } : tc.rect;
      const isSel = t.id === state.selectedId;
      const isHov = t.id === state.hoverId;
      const alpha = nodeAlpha.has(t.id) ? nodeAlpha.get(t.id) : 1.0;
      const lift = nodeLift.has(t.id) ? nodeLift.get(t.id) : 0.0;

      ctx.save();
      let popScale = 1.0;
      let popAlpha = 1.0;
      const t0 = appearMap.get(t.id);
      if (t0 !== undefined) {
        const p = Math.max(0, Math.min(1, (now - t0) / POP_IN_MS));
        popScale = 0.93 + 0.07 * easeOutBack(p);
        popAlpha = p;
      }

      const finalScale = popScale * (1.0 + lift * 0.012);
      const cx = r.x + r.w / 2;
      const cy = r.y + r.h / 2;
      if (Math.abs(finalScale - 1.0) > 0.0005) {
        ctx.translate(cx, cy);
        ctx.scale(finalScale, finalScale);
        ctx.translate(-cx, -cy);
      }
      ctx.globalAlpha = alpha * popAlpha;

      let borderCol = "rgba(255, 255, 255, 0.095)";
      if (tc.diffStatus === "added") borderCol = "#6B9AC4";
      else if (tc.diffStatus === "modified") borderCol = "#D49A6A";
      else if (tc.diffStatus === "removed") borderCol = "#E06C75";
      else if (isSel || tc.inJoinPath) borderCol = "rgba(212, 154, 106, 0.82)";
      else if (isHov) borderCol = "rgba(212, 154, 106, 0.52)";

      // Elevated studio card shadow + subtle amber halo on selection
      ctx.save();
      ctx.shadowColor = isSel ? "rgba(212, 154, 106, 0.16)" : "rgba(0, 0, 0, 0.52)";
      ctx.shadowBlur = (isSel ? 24 : 14 + lift * 6) * Math.min(1.2, cam.zoom);
      ctx.shadowOffsetY = (isSel ? 8 : 5 + lift * 3) * Math.min(1.2, cam.zoom);
      ctx.fillStyle = isSel ? "#151311" : "#121212";
      ctx.strokeStyle = borderCol;
      ctx.lineWidth = (isSel || tc.inJoinPath ? 1.65 : 1.05 + lift * 0.4) / Math.max(0.55, cam.zoom);
      ctx.beginPath();
      ctx.roundRect(r.x, r.y, r.w, r.h, 12);
      ctx.fill();
      ctx.stroke();
      ctx.restore();

      // Header band with subtle amber wash when selected
      ctx.fillStyle = isSel ? "rgba(212, 154, 106, 0.085)" : "rgba(255, 255, 255, 0.028)";
      ctx.beginPath();
      ctx.roundRect(r.x, r.y, r.w, 38, [12, 12, 0, 0]);
      ctx.fill();

      // Inner top specular sheen + header separator hairline
      ctx.strokeStyle = "rgba(255, 255, 255, 0.065)";
      ctx.lineWidth = 1 / Math.max(0.6, cam.zoom);
      ctx.beginPath();
      ctx.moveTo(r.x + 12, r.y + 0.8);
      ctx.lineTo(r.x + r.w - 12, r.y + 0.8);
      ctx.stroke();

      ctx.strokeStyle = isSel ? "rgba(212, 154, 106, 0.18)" : "rgba(255, 255, 255, 0.05)";
      ctx.beginPath();
      ctx.moveTo(r.x + 1, r.y + 38);
      ctx.lineTo(r.x + r.w - 1, r.y + 38);
      ctx.stroke();

      // Table name
      ctx.font = `500 12.5px ${MONO}`;
      ctx.fillStyle = isSel ? "#E8B98E" : "#EAEAEA";
      ctx.fillText(t.name, r.x + 12, r.y + 23, r.w - 64);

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
        ctx.arc(r.x + r.w - 11, r.y + 19, 3.2, 0, Math.PI * 2);
        ctx.fill();
      }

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
            // Micro-pill badge matching Home engine monograms
            ctx.fillStyle = c.isPk ? "rgba(212, 154, 106, 0.14)" : "rgba(107, 154, 196, 0.14)";
            ctx.beginPath();
            ctx.roundRect(r.x + 10, cy - 9.5, 20, 13, 4);
            ctx.fill();
            ctx.font = `500 8.5px ${MONO}`;
            ctx.fillStyle = nameCol;
            ctx.fillText(badge, r.x + 14.5, cy);
          }
          ctx.font = `400 11px ${MONO}`;
          ctx.fillStyle = nameCol;
          ctx.fillText(c.name, r.x + 36, cy, r.w - 118);

          ctx.font = `400 10px ${MONO}`;
          ctx.fillStyle = "#686868";
          ctx.textAlign = "right";
          ctx.fillText(c.type + (c.nullable ? "?" : ""), r.x + r.w - 11, cy, 84);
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

  const ENGINE_MONOS = { postgres: "PG", mysql: "MY", sqlite: "SQ", mssql: "MS", oracle: "OR", nundb: "NU", ddl: "DDL" };
  const LAYOUT_LABELS = { domain: "Domain", flow: "Flow", radial: "Radial", grid: "Grid", schema: "Schema" };

  function syncChrome(state) {
    const hasDB = state.totalTables > 0;
    document.body.classList.toggle("is-home", !hasDB);
    emptyHero.classList.toggle("is-visible", !hasDB);
    btnDisconnect.hidden = !hasDB;
    const engKey = (state.engineName || "").toLowerCase();
    if (brandEngineMono) {
      brandEngineMono.textContent = ENGINE_MONOS[engKey] || (engKey ? engKey.slice(0, 2).toUpperCase() : "DB");
      brandEngineMono.classList.toggle("is-slate", engKey === "nundb" || engKey === "ddl");
    }
    activeDbEl.textContent = state.databaseName || "no database";
    const lm = state.layoutMode || "domain";
    if (layoutLabel) layoutLabel.textContent = LAYOUT_LABELS[lm] || "Domain";
    if (layoutPopover) {
      for (const opt of layoutPopover.querySelectorAll(".layout-opt")) {
        opt.classList.toggle("is-active", opt.dataset.layout === lm);
      }
    }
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

    const showJoin = Boolean(state.joinPath && state.joinPath.tables && state.joinPath.tables.length > 1);
    joinBanner.classList.toggle("is-open", showJoin);
    if (showJoin) {
      joinBannerText.textContent = "Join Path: " + state.joinPath.tables.map((t) => t.split(".").pop()).join(" → ");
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
        if (dirty || anim.settling || anim.hasActiveFlow) {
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

  const DSN_PLACEHOLDERS = {
    postgres: "postgres://reader:pass@localhost:5432/dbname?sslmode=disable",
    mysql: "reader:pass@tcp(localhost:3306)/dbname",
    sqlite: "C:/path/to/database.db",
    mssql: "sqlserver://reader:pass@localhost:1433?database=mydb",
    oracle: "oracle://reader:pass@localhost:1521/ORCL",
    nundb: "nundb://admin:pass@127.0.0.1:3014/mydb?token=dbtoken",
  };

  const PROTO_HINTS = {
    postgres: "PostgreSQL · TCP :5432 · Strict READ ONLY",
    mysql: "MySQL / MariaDB · TCP :3306 · Strict READ ONLY",
    sqlite: "SQLite · Local file (?mode=ro)",
    mssql: "SQL Server · TCP :1433 · ApplicationIntent=ReadOnly",
    oracle: "Oracle · TCP :1521 · Read-Only Session",
    nundb: "NunDB · TCP :3014 or HTTP :3013 · Real-Time KV (Read-Only)",
  };

  function syncDsnPlaceholder() {
    if (!connEngineEl || !connDsnEl) return;
    const eng = connEngineEl.value;
    connDsnEl.placeholder = DSN_PLACEHOLDERS[eng] || DSN_PLACEHOLDERS.postgres;
    if (connProtoHint) {
      connProtoHint.textContent = PROTO_HINTS[eng] || PROTO_HINTS.postgres;
    }
    if (modalEngines) {
      for (const btn of modalEngines.querySelectorAll(".modal-engine-pill")) {
        btn.classList.toggle("is-selected", btn.dataset.mengine === eng);
      }
    }
  }

  function openConnectModal(presetEngine) {
    if (typeof presetEngine === "string" && presetEngine && connEngineEl) {
      connEngineEl.value = presetEngine;
    }
    syncDsnPlaceholder();
    connError.hidden = true;
    connectBackdrop.classList.add("is-open");
    connectBackdrop.setAttribute("aria-hidden", "false");
    requestAnimationFrame(() => connDsnEl && connDsnEl.focus());
  }

  function closeConnectModal() {
    connectBackdrop.classList.remove("is-open");
    connectBackdrop.setAttribute("aria-hidden", "true");
  }

  async function refreshSavedConnections() {
    if (!savedWrap || !savedList) return;
    try {
      const res = await fetch("/api/connections");
      if (!res.ok) return;
      const items = await res.json();
      if (!Array.isArray(items) || items.length === 0) {
        savedWrap.hidden = true;
        return;
      }
      savedList.innerHTML = "";
      for (const item of items) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "saved-item";
        btn.innerHTML = `<span>${item.name || item.id}</span><span class="saved-engine">${item.engine || "db"}</span>`;
        btn.addEventListener("click", () => connectSavedProfile(item.id));
        savedList.appendChild(btn);
      }
      savedWrap.hidden = false;
    } catch (_) {
      savedWrap.hidden = true;
    }
  }

  async function connectSavedProfile(profileId) {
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
      closeConnectModal();
      forceRender = true;
    } catch (err) {
      openConnectModal();
      connError.textContent = err.message;
      connError.hidden = false;
    }
  }

  async function handleDDLFile(file) {
    if (!file || !window.RelateEngine) return;
    const text = await file.text();
    isLiveDB = false;
    activeDBKey = "";
    knownIds.clear();
    displayCam.initialized = false;
    window.RelateEngine.parseSQL(text, file.name);
    forceRender = true;
  }

  async function disconnectDB() {
    try {
      await fetch("/api/disconnect", { method: "POST" });
    } catch (_) {}
    isLiveDB = false;
    activeDBKey = "";
    knownIds.clear();
    nodeAlpha.clear();
    nodeLift.clear();
    edgeAlpha.clear();
    displayPos.clear();
    displayCam.initialized = false;
    window.RelateDrawer.close();
    if (window.RelateEngine) window.RelateEngine.clear();
    refreshSavedConnections();
    forceRender = true;
  }

  async function loadDemoDB() {
    connError.hidden = true;
    const res = await fetch("/api/demo", { method: "POST" });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || "demo failed");
    isLiveDB = true;
    activeDBKey = data.dbKey || "sqlite:demo-saas.db";
    knownIds.clear();
    displayCam.initialized = false;
    window.RelateEngine.loadSchema(JSON.stringify(data.schema), JSON.stringify(data.layout || {}));
    closeConnectModal();
    forceRender = true;
  }

  async function connectLiveDB() {
    connError.hidden = true;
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
      closeConnectModal();
      refreshSavedConnections();
      forceRender = true;
    } catch (err) {
      connError.textContent = err.message;
      connError.hidden = false;
    }
  }

  // Command Palette
  function openPalette(prefix = "") {
    paletteOpen = true;
    paletteBackdrop.classList.add("is-open");
    paletteBackdrop.setAttribute("aria-hidden", "false");
    paletteInput.value = prefix;
    paletteIdx = 0;
    renderPalette();
    requestAnimationFrame(() => paletteInput.focus());
  }

  function closePalette() {
    paletteOpen = false;
    paletteBackdrop.classList.remove("is-open");
    paletteBackdrop.setAttribute("aria-hidden", "true");
  }

  function buildPaletteItems(q) {
    const isCmd = q.startsWith(">");
    const term = (isCmd ? q.slice(1) : q).trim().toLowerCase();
    const cmds = [
      { title: "Connect Live Database…", hint: "PG / MySQL / SQLite / MSSQL / Oracle / NunDB", run: () => { closePalette(); openConnectModal(); } },
      { title: "Disconnect Database", hint: "close session", run: () => { closePalette(); disconnectDB(); } },
      { title: "Explore Demo SQLite Database", hint: "sample SaaS", run: () => { closePalette(); loadDemoDB(); } },
      { title: "Layout: Domain Clusters", hint: "islands", run: () => { closePalette(); applyLayout("domain"); } },
      { title: "Layout: Dependency Flow", hint: "L → R", run: () => { closePalette(); applyLayout("flow"); } },
      { title: "Layout: Hub Radial", hint: "core rings", run: () => { closePalette(); applyLayout("radial"); } },
      { title: "Layout: Compact Grid", hint: "60+ tables", run: () => { closePalette(); applyLayout("grid"); } },
      { title: "Layout: By SQL Schema", hint: "schemas", run: () => { closePalette(); applyLayout("schema"); } },
      { title: "Re-arrange Layout", hint: "R", run: () => { closePalette(); rearrangeLayout(); } },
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

    if (isCmd) return cmds.filter((c) => !term || c.title.toLowerCase().includes(term));

    const tables = window.RelateEngine ? JSON.parse(window.RelateEngine.searchTables() || "[]") : [];
    const items = [];
    for (const t of tables) {
      const hay = `${t.id} ${(t.columns || []).join(" ")}`.toLowerCase();
      if (!term || hay.includes(term)) {
        items.push({
          kind: joinSourceId ? "join" : "tbl",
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
      const kind = it.kind || "cmd";
      const badgeLabel = kind === "tbl" ? "TBL" : kind === "join" ? "JOIN" : "CMD";
      row.innerHTML = `<span class="palette-row-left"><span class="palette-badge is-${kind === "tbl" ? "tbl" : "cmd"}">${badgeLabel}</span><span>${it.title}</span></span><span class="palette-hint">${it.hint || ""}</span>`;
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

  window.addEventListener("dragover", (e) => {
    e.preventDefault();
    if (btnHeroDrop) btnHeroDrop.classList.add("is-dragover");
  });
  window.addEventListener("dragleave", (e) => {
    if (e.relatedTarget === null && btnHeroDrop) btnHeroDrop.classList.remove("is-dragover");
  });
  window.addEventListener("drop", async (e) => {
    e.preventDefault();
    if (btnHeroDrop) btnHeroDrop.classList.remove("is-dragover");
    const file = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
    await handleDDLFile(file);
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
    else if (key === "0" && window.RelateEngine) { window.RelateEngine.fitToView(); forceRender = true; }
    else if (key === "r" && window.RelateEngine) { rearrangeLayout(); }
    else if (e.key === "Escape") { window.RelateDrawer.close(); closeConnectModal(); closeLayoutPopover(); }
  });

  window.addEventListener("keyup", (e) => {
    if (e.code === "Space") spaceDown = false;
  });

  paletteInput.addEventListener("input", () => { paletteIdx = 0; renderPalette(); });
  paletteBackdrop.addEventListener("click", (e) => { if (e.target === paletteBackdrop) closePalette(); });
  connectBackdrop.addEventListener("click", (e) => { if (e.target === connectBackdrop) closeConnectModal(); });
  brandMark.addEventListener("click", () => openPalette(""));
  btnConnect.addEventListener("click", () => openConnectModal());
  if (engineDock) {
    engineDock.addEventListener("click", (e) => {
      const tile = e.target.closest(".engine-tile");
      if (tile) openConnectModal(tile.dataset.engine || "");
    });
  }
  if (connEngineEl) connEngineEl.addEventListener("change", syncDsnPlaceholder);
  if (modalEngines) {
    modalEngines.addEventListener("click", (e) => {
      const pill = e.target.closest(".modal-engine-pill");
      if (pill && connEngineEl) {
        connEngineEl.value = pill.dataset.mengine || "postgres";
        syncDsnPlaceholder();
        if (connDsnEl) connDsnEl.focus();
      }
    });
  }
  if (btnHeroDrop && ddlFileInput) {
    btnHeroDrop.addEventListener("click", () => ddlFileInput.click());
    ddlFileInput.addEventListener("change", async () => {
      const file = ddlFileInput.files && ddlFileInput.files[0];
      await handleDDLFile(file);
      ddlFileInput.value = "";
    });
  }
  btnConnectClose.addEventListener("click", closeConnectModal);
  function toggleLayoutPopover(force) {
    if (!layoutPopover || !btnLayout) return;
    const open = typeof force === "boolean" ? force : !layoutPopover.classList.contains("is-open");
    layoutPopover.classList.toggle("is-open", open);
    layoutPopover.setAttribute("aria-hidden", open ? "false" : "true");
    btnLayout.classList.toggle("is-open", open);
  }
  function closeLayoutPopover() { toggleLayoutPopover(false); }

  function applyLayout(mode) {
    if (!window.RelateEngine) return;
    closeLayoutPopover();
    window.RelateEngine.setLayoutMode(mode);
    forceRender = true;
    scheduleLayoutSave();
  }

  function rearrangeLayout() {
    if (!window.RelateEngine) return;
    closeLayoutPopover();
    window.RelateEngine.rearrange();
    forceRender = true;
    scheduleLayoutSave();
  }

  if (btnLayout) {
    btnLayout.addEventListener("click", (e) => {
      e.stopPropagation();
      toggleLayoutPopover();
    });
  }
  if (layoutPopover) {
    layoutPopover.addEventListener("click", (e) => {
      const opt = e.target.closest(".layout-opt");
      if (opt && opt.dataset.layout) applyLayout(opt.dataset.layout);
    });
  }
  if (btnRearrange) btnRearrange.addEventListener("click", rearrangeLayout);
  window.addEventListener("click", (e) => {
    if (layoutPopover && layoutPopover.classList.contains("is-open") && !e.target.closest(".layout-menu-wrap")) {
      closeLayoutPopover();
    }
  });

  btnDisconnect.addEventListener("click", disconnectDB);
  btnHeroDemo.addEventListener("click", loadDemoDB);
  btnModalDemo.addEventListener("click", loadDemoDB);
  btnModalGo.addEventListener("click", connectLiveDB);
  btnFit.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.fitToView(); forceRender = true; } });
  zoomPill.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.fitToView(); forceRender = true; } });
  btnVirtual.addEventListener("click", () => { if (window.RelateEngine) { window.RelateEngine.setShowVirtual(!(lastState && lastState.showVirtual)); forceRender = true; } });
  btnHealth.addEventListener("click", () => window.RelateDrawer.openHealth(lastState ? lastState.health : []));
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
    if (document.fonts && document.fonts.load) {
      await Promise.race([
        document.fonts.load('400 13px "JetBrains Mono"'),
        new Promise((r) => setTimeout(r, 400)),
      ]);
    }
    syncDsnPlaceholder();
    refreshSavedConnections();
    forceRender = true;
    requestAnimationFrame(frameLoop);
  }

  init().catch((err) => console.error("Relate init error:", err));
})();
