(() => {
  "use strict";

  const drawer = document.getElementById("data-drawer");
  const monoEl = document.getElementById("drawer-mono");
  const titleEl = document.getElementById("drawer-title");
  const subEl = document.getElementById("drawer-sub");
  const toolbarEl = document.getElementById("drawer-toolbar");
  const bodyEl = document.getElementById("drawer-body");
  const footEl = document.getElementById("drawer-foot");
  const metaEl = document.getElementById("drawer-meta");
  const filterColEl = document.getElementById("filter-col");
  const filterValEl = document.getElementById("filter-val");
  const btnPII = document.getElementById("btn-pii");
  const btnPrev = document.getElementById("btn-prev-page");
  const btnNext = document.getElementById("btn-next-page");
  const btnClose = document.getElementById("btn-drawer-close");
  const btnFocus = document.getElementById("btn-focus-hops");
  const tabsWrap = document.getElementById("drawer-tabs");
  const tabIndicator = document.getElementById("drawer-tab-indicator");
  const tabBtns = Array.from(document.querySelectorAll("[data-dtab]"));

  let activeTable = null;
  let allRelations = [];
  let allHealth = [];
  let isLiveDB = false;
  let activeTab = "rows";
  let maskPII = true;
  let cursorStack = [null];
  let nextCursor = null;
  let hasMore = false;
  let lastLineage = null;
  let onFollowCallback = null;
  let onFocusHopsCallback = null;

  function pkColumn(table) {
    if (!table || !table.columns) return "";
    const pk = table.columns.find((c) => c.isPk);
    return pk ? pk.name : "";
  }

  function fkTarget(tableId, colName) {
    return allRelations.find((r) => r.fromTable === tableId && r.fromCol === colName) || null;
  }

  function moveTabIndicator(tab) {
    const activeBtn = tabBtns.find((b) => b.dataset.dtab === tab);
    if (!activeBtn || !tabIndicator || !tabsWrap) return;
    tabIndicator.style.transform = `translateX(${activeBtn.offsetLeft}px)`;
    tabIndicator.style.width = `${activeBtn.offsetWidth}px`;
  }

  function setTab(tab) {
    activeTab = tab;
    for (const b of tabBtns) {
      b.classList.toggle("is-active", b.dataset.dtab === tab);
    }
    requestAnimationFrame(() => moveTabIndicator(tab));
    toolbarEl.hidden = tab !== "rows" || !isLiveDB;
    footEl.hidden = tab !== "rows" || !isLiveDB;
    if (tab === "rows") loadRows();
    else if (tab === "lineage") renderLineage();
    else if (tab === "health") renderHealth();
  }

  async function loadRows() {
    if (!activeTable) return;
    if (!isLiveDB) {
      bodyEl.innerHTML = `<div class="empty-note">Offline DDL schema — connect a live database (or load Demo DB) to preview rows and Record Lineage.</div>`;
      return;
    }
    bodyEl.innerHTML = `<div class="empty-note">Loading read-only rows…</div>`;
    try {
      const res = await fetch("/api/rows", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          tableId: activeTable.id,
          pkCol: pkColumn(activeTable),
          cursor: cursorStack[cursorStack.length - 1],
          filterCol: filterColEl.value,
          filterVal: filterValEl.value.trim(),
          limit: 50,
          maskPii: maskPII,
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "failed to load rows");
      nextCursor = data.nextCursor ?? null;
      hasMore = Boolean(data.hasMore);
      renderRowsTable(data);
    } catch (err) {
      bodyEl.innerHTML = `<div style="padding:12px;color:var(--coral)">${escapeHTML(err.message)}</div>`;
    }
  }

  function renderRowsTable(page) {
    const cols = page.columns || [];
    const rows = page.rows || [];
    const maskedSet = new Set(page.maskedCols || []);
    const pkCol = pkColumn(activeTable);

    metaEl.textContent = `${rows.length} row(s) · page ${cursorStack.length}` + (maskedSet.size > 0 ? ` · ${maskedSet.size} PII masked` : "");
    btnPrev.disabled = cursorStack.length <= 1;
    btnNext.disabled = !hasMore;

    if (rows.length === 0) {
      bodyEl.innerHTML = `<div style="padding:12px;color:var(--muted)">No rows match.</div>`;
      return;
    }

    const tbl = document.createElement("table");
    tbl.className = "data-table";
    const thead = document.createElement("thead");
    const hr = document.createElement("tr");
    for (const c of cols) {
      const th = document.createElement("th");
      th.textContent = c;
      hr.appendChild(th);
    }
    thead.appendChild(hr);
    tbl.appendChild(thead);

    const tbody = document.createElement("tbody");
    rows.forEach((r, rowIdx) => {
      const tr = document.createElement("tr");
      tr.style.animationDelay = `${Math.min(rowIdx, 12) * 18}ms`;
      for (const c of cols) {
        const td = document.createElement("td");
        const val = r[c];
        const fk = fkTarget(activeTable.id, c);

        if (maskedSet.has(c) && val === "••••") {
          td.className = "pii-cell";
          td.innerHTML = `<span class="pii-chip">••••</span>`;
        } else if (fk && val !== null && val !== undefined) {
          const span = document.createElement("span");
          span.className = "fk-link";
          span.textContent = `${val} →`;
          span.title = `Follow FK -> ${fk.toTable}.${fk.toCol}`;
          span.addEventListener("click", () => {
            if (onFollowCallback) onFollowCallback(fk.toTable, fk.toCol, val);
          });
          td.appendChild(span);
        } else if (c === pkCol && val !== null && val !== undefined) {
          const span = document.createElement("span");
          span.className = "pk-badge";
          span.textContent = String(val);
          span.title = "Click to trace Record Lineage";
          span.addEventListener("click", () => openLineageForRow(activeTable.id, pkCol, val));
          td.appendChild(span);
        } else {
          td.textContent = val === null || val === undefined ? "NULL" : String(val);
          if (val === null || val === undefined) td.style.color = "#5A5A5A";
        }
        tr.appendChild(td);
      }
      tbody.appendChild(tr);
    });
    tbl.appendChild(tbody);
    bodyEl.innerHTML = "";
    bodyEl.appendChild(tbl);
  }

  async function openLineageForRow(tableId, pkCol, pkVal) {
    activeTab = "lineage";
    for (const b of tabBtns) b.classList.toggle("is-active", b.dataset.dtab === "lineage");
    requestAnimationFrame(() => moveTabIndicator("lineage"));
    toolbarEl.hidden = true;
    footEl.hidden = true;
    bodyEl.innerHTML = `<div style="padding:12px;color:var(--muted)">Tracing record lineage for ${escapeHTML(tableId)}#${escapeHTML(String(pkVal))}…</div>`;
    try {
      const res = await fetch("/api/lineage", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ tableId, pkCol, pkVal, maskPii: maskPII }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "lineage failed");
      lastLineage = data;
      renderLineage();
    } catch (err) {
      bodyEl.innerHTML = `<div style="padding:12px;color:var(--coral)">${escapeHTML(err.message)}</div>`;
    }
  }

  function renderLineage() {
    if (!lastLineage || !lastLineage.nodes || lastLineage.nodes.length === 0) {
      bodyEl.innerHTML = `<div class="empty-note">Click any amber <span class="pk-badge" style="cursor:default">PK</span> value in the <b>Rows</b> tab to trace its 1-record lineage graph across parents and children.</div>`;
      return;
    }
    bodyEl.innerHTML = "";
    const canvas = document.createElement("canvas");
    canvas.className = "lineage-canvas";
    bodyEl.appendChild(canvas);

    requestAnimationFrame(() => {
      const rect = canvas.getBoundingClientRect();
      const dpr = window.devicePixelRatio || 1;
      const w = Math.max(380, rect.width);
      const h = Math.max(380, rect.height);
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
      const ctx = canvas.getContext("2d");
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

      // Studio ambient backdrop
      ctx.fillStyle = "#0B0B0B";
      ctx.fillRect(0, 0, w, h);
      const gA = ctx.createRadialGradient(w * 0.5, h * 0.45, 10, w * 0.5, h * 0.45, Math.max(w, h) * 0.6);
      gA.addColorStop(0, "rgba(212, 154, 106, 0.06)");
      gA.addColorStop(1, "rgba(10, 10, 10, 0)");
      ctx.fillStyle = gA;
      ctx.fillRect(0, 0, w, h);

      const parents = lastLineage.nodes.filter((n) => n.depth < 0);
      const roots = lastLineage.nodes.filter((n) => n.depth === 0);
      const children = lastLineage.nodes.filter((n) => n.depth > 0);
      const lanes = [
        { label: "PARENTS", nodes: parents },
        { label: "SELECTED", nodes: roots },
        { label: "CHILDREN", nodes: children },
      ].filter((g) => g.nodes.length > 0);

      const pos = new Map();
      const boxW = Math.min(138, (w - 36) / Math.max(1, lanes.length) - 18);
      const boxH = 58;
      lanes.forEach((lane, ci) => {
        const x = 18 + ci * ((w - 36 - boxW) / Math.max(1, lanes.length - 1));
        ctx.font = "500 9px 'JetBrains Mono', monospace";
        ctx.fillStyle = lane.label === "SELECTED" ? "#D49A6A" : "#666666";
        ctx.fillText(lane.label, x + 2, 22);

        const totalH = lane.nodes.length * boxH + (lane.nodes.length - 1) * 14;
        let y = Math.max(36, (h - totalH) / 2 + 8);
        for (const n of lane.nodes) {
          pos.set(n.id, { x, y, w: boxW, h: boxH, node: n });
          y += boxH + 14;
        }
      });

      for (const e of lastLineage.edges || []) {
        const a = pos.get(e.fromId);
        const b = pos.get(e.toId);
        if (!a || !b) continue;
        const x1 = a.x < b.x ? a.x + a.w : a.x;
        const x2 = a.x < b.x ? b.x : b.x + b.w;
        const y1 = a.y + a.h / 2;
        const y2 = b.y + b.h / 2;
        const mx = (x1 + x2) / 2;
        ctx.strokeStyle = "#6B9AC4";
        ctx.lineWidth = 1.4;
        ctx.beginPath();
        ctx.moveTo(x1, y1);
        ctx.bezierCurveTo(mx, y1, mx, y2, x2, y2);
        ctx.stroke();

        // Crisp directional chevron
        const dir = x2 > x1 ? 1 : -1;
        ctx.beginPath();
        ctx.moveTo(x2 - dir * 6, y2 - 3.5);
        ctx.lineTo(x2, y2);
        ctx.lineTo(x2 - dir * 6, y2 + 3.5);
        ctx.stroke();
      }

      for (const [, p] of pos) {
        const isRoot = p.node.id === lastLineage.rootId;
        ctx.save();
        ctx.shadowColor = isRoot ? "rgba(212, 154, 106, 0.22)" : "rgba(0, 0, 0, 0.45)";
        ctx.shadowBlur = isRoot ? 18 : 10;
        ctx.shadowOffsetY = 4;
        ctx.fillStyle = isRoot ? "#1A1612" : "#141414";
        ctx.strokeStyle = isRoot ? "#D49A6A" : "rgba(255,255,255,0.12)";
        ctx.lineWidth = isRoot ? 1.5 : 1;
        ctx.beginPath();
        ctx.roundRect(p.x, p.y, p.w, p.h, 9);
        ctx.fill();
        ctx.stroke();
        ctx.restore();

        // Subtle inner top sheen
        ctx.strokeStyle = "rgba(255,255,255,0.06)";
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(p.x + 8, p.y + 1);
        ctx.lineTo(p.x + p.w - 8, p.y + 1);
        ctx.stroke();

        const tblShort = p.node.tableId.split(".").pop();
        ctx.font = "500 11px 'JetBrains Mono', monospace";
        ctx.fillStyle = isRoot ? "#D49A6A" : "#E2E2E2";
        ctx.fillText(`${tblShort} #${p.node.pkVal}`, p.x + 9, p.y + 19, p.w - 18);

        const previewEntries = Object.entries(p.node.preview || {}).filter(([k]) => k !== p.node.pkCol).slice(0, 2);
        ctx.font = "400 10px 'JetBrains Mono', monospace";
        ctx.fillStyle = "#8A8A8A";
        previewEntries.forEach(([k, v], idx) => {
          ctx.fillText(`${k}: ${v}`, p.x + 9, p.y + 35 + idx * 13, p.w - 18);
        });
      }
    });
  }

  function renderHealth() {
    const items = activeTable
      ? allHealth.filter((h) => h.tableId === activeTable.id)
      : allHealth;
    if (items.length === 0) {
      bodyEl.innerHTML = `<div class="empty-note" style="color:var(--slate);border-color:rgba(107,154,196,0.28)">No catalog health issues found for this scope.</div>`;
      return;
    }
    bodyEl.innerHTML = "";
    items.forEach((h, i) => {
      const card = document.createElement("div");
      card.className = "health-card";
      card.style.animation = `rowEnter 240ms var(--spring) ${i * 26}ms both`;
      const isWarn = h.severity === "warning";
      card.innerHTML = `
        <span class="health-sev ${isWarn ? "is-warn" : "is-info"}">${isWarn ? "WARN" : "INFO"}</span>
        <div style="min-width:0;flex:1">
          <div class="health-msg">${escapeHTML(h.message)}</div>
          <div class="health-kind">${escapeHTML(h.kind)}${h.tableId ? " · " + escapeHTML(h.tableId) : ""}</div>
        </div>
      `;
      bodyEl.appendChild(card);
    });
  }

  function escapeHTML(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  function showDrawer() {
    drawer.classList.add("is-open");
    drawer.setAttribute("aria-hidden", "false");
  }

  function hideDrawer() {
    drawer.classList.remove("is-open");
    drawer.setAttribute("aria-hidden", "true");
  }

  btnClose.addEventListener("click", hideDrawer);
  btnPII.addEventListener("click", () => {
    maskPII = !maskPII;
    btnPII.classList.toggle("is-active", maskPII);
    loadRows();
  });
  btnNext.addEventListener("click", () => {
    if (hasMore && nextCursor !== null) {
      cursorStack.push(nextCursor);
      loadRows();
    }
  });
  btnPrev.addEventListener("click", () => {
    if (cursorStack.length > 1) {
      cursorStack.pop();
      loadRows();
    }
  });
  filterValEl.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      cursorStack = [null];
      loadRows();
    }
  });
  btnFocus.addEventListener("click", () => {
    if (activeTable && onFocusHopsCallback) {
      onFocusHopsCallback(activeTable.id, 1);
    }
  });
  for (const b of tabBtns) {
    b.addEventListener("click", () => setTab(b.dataset.dtab));
  }

  window.RelateDrawer = {
    configure({ onFollow, onFocusHops }) {
      onFollowCallback = onFollow;
      onFocusHopsCallback = onFocusHops;
    },

    openTable(table, relations, health, live, initialFilter) {
      activeTable = table;
      allRelations = relations || [];
      allHealth = health || [];
      isLiveDB = Boolean(live);
      cursorStack = [null];
      lastLineage = null;

      if (monoEl) {
        monoEl.textContent = "TBL";
        monoEl.classList.remove("is-health");
      }
      titleEl.textContent = table.id;
      const parts = [];
      if (table.rowEstimate > 0) parts.push(`~${table.rowEstimate} rows`);
      parts.push(`${(table.columns || []).length} columns`);
      parts.push(isLiveDB ? "READ ONLY" : "DDL");
      subEl.textContent = parts.join(" · ");

      filterColEl.innerHTML = "";
      for (const c of table.columns || []) {
        const opt = document.createElement("option");
        opt.value = c.name;
        opt.textContent = c.name;
        filterColEl.appendChild(opt);
      }
      if (initialFilter) {
        filterColEl.value = initialFilter.col;
        filterValEl.value = String(initialFilter.val);
      } else {
        filterValEl.value = "";
      }

      showDrawer();
      setTab("rows");
    },

    openHealth(health) {
      activeTable = null;
      allHealth = health || [];
      if (monoEl) {
        monoEl.textContent = "XRY";
        monoEl.classList.add("is-health");
      }
      titleEl.textContent = "Catalog Health X-Ray";
      subEl.textContent = `${allHealth.length} finding(s) from metadata`;
      showDrawer();
      setTab("health");
    },

    close: hideDrawer,
  };
})();
