(function () {
  "use strict";

  const state = {
    rules: [],
    activeTab: "health"
  };

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) {
      node.className = className;
    }
    if (text !== undefined && text !== null) {
      node.textContent = String(text);
    }
    return node;
  }

  function clear(node) {
    while (node.firstChild) {
      node.removeChild(node.firstChild);
    }
  }

  function statusClass(val) {
    const s = String(val || "").toLowerCase();
    if (s === "pass" || s === "ok" || s === "approve" || s === "status:ready" || s === "ready" || s === "status:approved") {
      return "is-ok";
    }
    if (s.includes("warn") || s.includes("paused") || s.includes("stale") || s.includes("needs-review")) {
      return "is-warn";
    }
    if (s.includes("err") || s.includes("fail") || s.includes("block") || s.includes("request") || s.includes("circuit")) {
      return "is-err";
    }
    if (s.includes("progress")) {
      return "is-accent";
    }
    return "";
  }

  function metricCard(label, value, sub) {
    const card = el("div", "metric-card");
    card.appendChild(el("div", "metric-label", label));
    card.appendChild(el("div", "metric-value", value));
    if (sub) {
      card.appendChild(el("div", "metric-sub", sub));
    }
    return card;
  }

  function renderExamples(rationale, bad, good) {
    const details = el("details", "guide-details");
    details.appendChild(el("summary", "", "Rationale & Bad-vs-Good Guide"));
    if (rationale) {
      details.appendChild(el("p", "guide-rationale", rationale));
    }
    if (bad || good) {
      const grid = el("div", "examples-grid");
      if (bad) {
        const bBox = el("div", "example-box");
        bBox.appendChild(el("div", "example-label is-bad", "Bad"));
        const pre = el("pre");
        pre.textContent = bad;
        bBox.appendChild(pre);
        grid.appendChild(bBox);
      }
      if (good) {
        const gBox = el("div", "example-box");
        gBox.appendChild(el("div", "example-label is-good", "Good"));
        const pre = el("pre");
        pre.textContent = good;
        gBox.appendChild(pre);
        grid.appendChild(gBox);
      }
      details.appendChild(grid);
    }
    return details;
  }

  function renderFindingsList(container, items, emptyText) {
    clear(container);
    if (!items || items.length === 0) {
      container.appendChild(el("div", "empty-state", emptyText));
      return;
    }
    for (let i = 0; i < items.length; i++) {
      const f = items[i];
      const card = el("div", "card");
      const head = el("div", "card-head");
      const left = el("div", "card-title-row");
      left.appendChild(el("span", "rule-id", f.rule_id));
      const sevClass = statusClass(f.severity || "error");
      left.appendChild(el("span", "status-pill " + sevClass, (f.severity || "error").toUpperCase()));
      if (f.title) {
        left.appendChild(el("span", "muted", f.title));
      }
      head.appendChild(left);

      if (f.path) {
        const loc = f.line > 0 ? f.path + ":" + f.line : f.path;
        head.appendChild(el("span", "loc-text", loc));
      }
      card.appendChild(head);
      card.appendChild(el("p", "card-msg", f.message));

      if (f.rationale || f.bad_example || f.good_example) {
        card.appendChild(renderExamples(f.rationale, f.bad_example, f.good_example));
      }
      container.appendChild(card);
    }
  }

  function renderHealth(data) {
    const repoLabel = document.getElementById("repo-label");
    repoLabel.textContent = (data.repo_dir || ".") + " (127.0.0.1 read-only)";

    const score = Math.max(0, Math.min(100, Number(data.score || 0)));
    const circ = 402.12;
    const offset = circ - (score / 100) * circ;
    const arc = document.getElementById("score-arc");
    arc.setAttribute("stroke-dashoffset", offset.toFixed(2));
    arc.setAttribute("stroke", score >= 85 ? "#6FB387" : score >= 60 ? "#D4956A" : "#D96B5C");
    document.getElementById("score-value").textContent = String(score);

    const pill = document.getElementById("health-status-pill");
    pill.textContent = data.ok ? "PASS" : "NEEDS ATTENTION";
    pill.className = "status-pill " + (data.ok ? "is-ok" : "is-err");

    const baseNote = document.getElementById("baseline-note");
    if (data.baseline_file) {
      baseNote.textContent = "Baseline: " + data.baseline_file + " (" + (data.audit ? data.audit.baselined_count : 0) + " frozen)";
    } else {
      baseNote.textContent = "No baseline file active";
    }

    const metrics = document.getElementById("health-metrics");
    clear(metrics);
    const audit = data.audit || {};
    const dirty = data.dirty || {};
    metrics.appendChild(metricCard("Files Scanned", audit.files_scanned || 0, (audit.lines_scanned || 0) + " lines"));
    metrics.appendChild(metricCard("Audit Findings", audit.finding_count || 0, (audit.error_count || 0) + " errors, " + (audit.warning_count || 0) + " warnings"));
    metrics.appendChild(metricCard("Baselined", audit.baselined_count || 0, "raw score " + (data.raw_score ?? score) + "/100"));
    metrics.appendChild(metricCard("Working Tree", dirty.finding_count || 0, (dirty.files_changed || 0) + " dirty files"));
    const stacks = (audit.stacks && audit.stacks.length > 0) ? audit.stacks.join(", ") : "none";
    metrics.appendChild(metricCard("Detected Stacks", (audit.stacks || []).length, stacks));
    if (audit.test_health && audit.test_health.test_files > 0) {
      const th = audit.test_health;
      const regCount = (th.regression_test_files || []).length;
      const ratioStr = Number(th.test_to_source_ratio || 0).toFixed(2) + "x src lines";
      const testSub = regCount > 0 ? ratioStr + ", " + regCount + " regression" : ratioStr;
      metrics.appendChild(metricCard("Test Suite", th.test_files + " files", testSub));
    }

    const advisoriesBox = document.getElementById("health-advisories");
    if (advisoriesBox) {
      const advisories = (audit.test_health && audit.test_health.advisories) || [];
      if (advisories.length > 0) {
        advisoriesBox.textContent = "Test Hygiene Advisory: " + advisories.join(" | ");
        advisoriesBox.hidden = false;
      } else {
        advisoriesBox.hidden = true;
      }
    }

    const dirtySummary = document.getElementById("dirty-summary");
    if (dirty.error) {
      dirtySummary.textContent = dirty.error;
    } else {
      dirtySummary.textContent = (dirty.files_changed || 0) + " file(s) changed, " + (dirty.finding_count || 0) + " finding(s)";
    }
    renderFindingsList(
      document.getElementById("dirty-findings"),
      dirty.findings || [],
      "Working tree check is clean."
    );

    document.getElementById("audit-summary").textContent =
      (audit.finding_count || 0) + " active finding(s) across " + (audit.files_scanned || 0) + " tracked file(s)";
    renderFindingsList(
      document.getElementById("audit-findings"),
      data.audit_findings || [],
      "Full-repo audit passed with zero unbaselined findings."
    );
  }

  function renderBoard(data) {
    document.getElementById("board-meta").textContent =
      "mode=" + (data.mode || "offline") + (data.repo ? " | repo=" + data.repo : "");

    const notice = document.getElementById("board-notice");
    if (data.notice) {
      notice.textContent = data.notice;
      notice.hidden = false;
    } else {
      notice.hidden = true;
    }

    const stats = document.getElementById("board-stats");
    clear(stats);
    const counts = data.counts || {};
    stats.appendChild(metricCard("Ready", counts.ready || 0, "unclaimed"));
    stats.appendChild(metricCard("In Progress", counts.in_progress || 0, "active leases"));
    stats.appendChild(metricCard("Paused Quota", counts.paused_quota || 0, "6h hold"));
    stats.appendChild(metricCard("Blocked", counts.blocked || 0, "waiting deps"));
    stats.appendChild(metricCard("Needs Review", counts.needs_review || 0, "awaiting gate"));

    const tbody = document.getElementById("board-tbody");
    clear(tbody);
    const items = data.items || [];
    if (items.length === 0) {
      const tr = el("tr");
      const td = el("td", "muted", "No open task-board items found.");
      td.colSpan = 7;
      tr.appendChild(td);
      tbody.appendChild(tr);
    } else {
      for (let i = 0; i < items.length; i++) {
        const it = items[i];
        const tr = el("tr");
        tr.appendChild(el("td", "rule-id", "#" + it.number));
        const stTd = el("td");
        stTd.appendChild(el("span", "status-pill " + statusClass(it.status), it.status));
        tr.appendChild(stTd);
        tr.appendChild(el("td", "", it.wave ? "W" + it.wave : "-"));
        tr.appendChild(el("td", "", (it.assignees && it.assignees.length > 0) ? it.assignees.join(", ") : "-"));
        const ttlText = it.ttl_remaining || "-";
        const ttlTd = el("td");
        ttlTd.appendChild(el("span", it.expired ? "status-pill is-err" : "muted", ttlText));
        tr.appendChild(ttlTd);
        tr.appendChild(el("td", "loc-text", it.branch || "-"));
        tr.appendChild(el("td", "", it.title || ""));
        tbody.appendChild(tr);
      }
    }

    const wts = data.worktrees || [];
    document.getElementById("worktrees-count").textContent = wts.length + " worktree(s)";
    const wtList = document.getElementById("worktrees-list");
    clear(wtList);
    if (wts.length === 0) {
      wtList.appendChild(el("div", "empty-state", "No worktrees discovered."));
      return;
    }
    for (let i = 0; i < wts.length; i++) {
      const wt = wts[i];
      const card = el("div", "card");
      const head = el("div", "card-head");
      const left = el("div", "card-title-row");
      left.appendChild(el("span", "rule-id", wt.branch || (wt.detached ? "detached" : "worktree")));
      if (wt.in_slophound_dir) {
        left.appendChild(el("span", "status-pill is-accent", ".slophound/worktrees"));
      }
      if (wt.prunable) {
        left.appendChild(el("span", "status-pill is-warn", "prunable"));
      }
      head.appendChild(left);
      if (wt.head) {
        head.appendChild(el("span", "loc-text", wt.head.slice(0, 7)));
      }
      card.appendChild(head);
      card.appendChild(el("p", "loc-text", wt.path));
      wtList.appendChild(card);
    }
  }

  function renderReviews(data) {
    document.getElementById("reviews-meta").textContent =
      (data.online ? "online" : "offline") + (data.repo ? " | " + data.repo : "");
    const notice = document.getElementById("reviews-notice");
    if (data.notice) {
      notice.textContent = data.notice;
      notice.hidden = false;
    } else {
      notice.hidden = true;
    }

    const list = document.getElementById("reviews-list");
    clear(list);
    const prs = data.pull_requests || [];
    if (prs.length === 0) {
      list.appendChild(el("div", "empty-state", "No open pull requests in review queue."));
      return;
    }
    for (let i = 0; i < prs.length; i++) {
      const pr = prs[i];
      const card = el("div", "card");
      const head = el("div", "card-head");
      const left = el("div", "card-title-row");
      left.appendChild(el("span", "rule-id", "PR #" + pr.number));
      const gateStatus = pr.gate_status || pr.status || "OPEN";
      left.appendChild(el("span", "status-pill " + statusClass(gateStatus), gateStatus));
      if (pr.rounds !== undefined) {
        left.appendChild(el("span", "status-pill", "rounds " + pr.rounds + "/" + (pr.max_rounds || 3)));
      }
      if (pr.defects > 0) {
        left.appendChild(el("span", "status-pill is-err", pr.defects + " defects"));
      }
      if (pr.nits > 0) {
        left.appendChild(el("span", "status-pill is-warn", pr.nits + " nits"));
      }
      head.appendChild(left);
      head.appendChild(el("span", "loc-text", "@" + (pr.author || "unknown") + " | " + (pr.head_ref_name || "")));
      card.appendChild(head);
      card.appendChild(el("p", "card-msg", pr.title));
      if (pr.errors && pr.errors.length > 0) {
        card.appendChild(el("p", "muted", pr.errors.join(" | ")));
      }
      list.appendChild(card);
    }
  }

  function renderRules(data) {
    const cfg = data.config || {};
    document.getElementById("config-meta").textContent = "board_mode=" + (cfg.board_mode || "auto");
    const grid = document.getElementById("config-grid");
    clear(grid);
    grid.appendChild(metricCard("Max Files", cfg.max_files || 40, "diff limit"));
    grid.appendChild(metricCard("Max Changed Lines", cfg.max_changed_lines || 1200, "diff limit"));
    grid.appendChild(metricCard("Max Function Lines", cfg.max_function_lines === 0 ? "Disabled" : (cfg.max_function_lines || 150), "SLOP-MEGA-FUNC"));
    grid.appendChild(metricCard("No Node", cfg.no_node ? "Enabled" : "Disabled", "supply-chain guard"));
    grid.appendChild(metricCard("Allowed Paths", (cfg.allowed_paths || []).length, (cfg.allowed_paths || []).join(", ") || "**"));
    grid.appendChild(metricCard("Protected Paths", (cfg.protected_paths || []).length, (cfg.protected_paths || []).slice(0, 3).join(", ")));

    state.rules = data.rules || [];
    populateFilterSelect("rules-pack", state.rules.map(function (r) { return r.pack; }), "All packs");
    populateFilterSelect("rules-category", state.rules.map(function (r) { return r.category; }), "All categories");
    applyRuleFilters();
  }

  function populateFilterSelect(id, values, defaultLabel) {
    const sel = document.getElementById(id);
    const prev = sel.value;
    clear(sel);
    sel.appendChild(el("option", "", defaultLabel));
    sel.firstChild.value = "";
    const uniq = Array.from(new Set(values.filter(Boolean))).sort();
    for (let i = 0; i < uniq.length; i++) {
      const opt = el("option", "", uniq[i]);
      opt.value = uniq[i];
      sel.appendChild(opt);
    }
    if (uniq.indexOf(prev) >= 0) {
      sel.value = prev;
    }
  }

  function applyRuleFilters() {
    const q = (document.getElementById("rules-search").value || "").trim().toLowerCase();
    const pack = document.getElementById("rules-pack").value;
    const cat = document.getElementById("rules-category").value;

    const filtered = state.rules.filter(function (r) {
      if (pack && r.pack !== pack) {
        return false;
      }
      if (cat && r.category !== cat) {
        return false;
      }
      if (!q) {
        return true;
      }
      return (
        (r.id || "").toLowerCase().includes(q) ||
        (r.title || "").toLowerCase().includes(q) ||
        (r.rationale || "").toLowerCase().includes(q) ||
        (r.pack || "").toLowerCase().includes(q)
      );
    });

    document.getElementById("rules-count").textContent = filtered.length + " of " + state.rules.length + " rules";
    const list = document.getElementById("rules-list");
    clear(list);
    if (filtered.length === 0) {
      list.appendChild(el("div", "empty-state", "No rules match the current filter."));
      return;
    }
    for (let i = 0; i < filtered.length; i++) {
      const r = filtered[i];
      const card = el("div", "card");
      const head = el("div", "card-head");
      const left = el("div", "card-title-row");
      left.appendChild(el("span", "rule-id", r.id));
      left.appendChild(el("span", "status-pill " + statusClass(r.severity), (r.severity || "error").toUpperCase()));
      left.appendChild(el("span", "status-pill", r.pack));
      left.appendChild(el("span", "status-pill", r.category));
      head.appendChild(left);
      if (r.security_severity) {
        head.appendChild(el("span", "loc-text", "CVSS " + r.security_severity));
      }
      card.appendChild(head);
      card.appendChild(el("p", "card-msg", r.title));
      card.appendChild(renderExamples(r.rationale, r.bad_example, r.good_example));
      list.appendChild(card);
    }
  }

  async function fetchJSON(path) {
    const res = await fetch(path, { method: "GET", headers: { "Accept": "application/json" } });
    if (!res.ok) {
      throw new Error(path + " returned HTTP " + res.status);
    }
    return res.json();
  }

  async function refreshAll() {
    const banner = document.getElementById("error-banner");
    banner.hidden = true;
    try {
      const results = await Promise.all([
        fetchJSON("/api/health"),
        fetchJSON("/api/board"),
        fetchJSON("/api/reviews"),
        fetchJSON("/api/rules")
      ]);
      renderHealth(results[0]);
      renderBoard(results[1]);
      renderReviews(results[2]);
      renderRules(results[3]);
    } catch (err) {
      banner.textContent = "Failed to load dashboard data: " + (err && err.message ? err.message : String(err));
      banner.hidden = false;
    }
  }

  function switchTab(tab) {
    state.activeTab = tab;
    const btns = document.querySelectorAll(".tab-btn");
    for (let i = 0; i < btns.length; i++) {
      btns[i].classList.toggle("is-active", btns[i].getAttribute("data-tab") === tab);
    }
    const panels = document.querySelectorAll(".panel");
    for (let i = 0; i < panels.length; i++) {
      panels[i].hidden = panels[i].getAttribute("data-panel") !== tab;
    }
  }

  document.addEventListener("DOMContentLoaded", function () {
    const btns = document.querySelectorAll(".tab-btn");
    for (let i = 0; i < btns.length; i++) {
      btns[i].addEventListener("click", function () {
        switchTab(this.getAttribute("data-tab"));
      });
    }
    document.getElementById("refresh-btn").addEventListener("click", refreshAll);
    document.getElementById("rules-search").addEventListener("input", applyRuleFilters);
    document.getElementById("rules-pack").addEventListener("change", applyRuleFilters);
    document.getElementById("rules-category").addEventListener("change", applyRuleFilters);
    refreshAll();
  });
})();
