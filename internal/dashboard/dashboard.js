(() => {
  "use strict";

  const API = Object.freeze({
    status: "/v1/status",
    refresh: "/v1/refresh",
    query: "/v1/query",
    knowledge: "/v1/knowledge",
    analysis: "/v1/analysis",
    coverage: "/v1/coverage",
    security: "/v1/security",
    workspace: "/v1/workspace"
  });
  const state = { statusController: null, architectureItems: [], architectureDisplay: "graph", authToken: "" };
  const announcer = document.querySelector("#announcer");
  const connection = document.querySelector("#connection");
  const navItems = [...document.querySelectorAll(".nav-item")];
  const panels = [...document.querySelectorAll("[data-panel]")];

  function announce(message) {
    announcer.textContent = "";
    window.requestAnimationFrame(() => { announcer.textContent = message; });
  }

  function titleCase(value) {
    return String(value || "unknown").replaceAll("_", " ").replaceAll("-", " ").replace(/\b\w/g, char => char.toUpperCase());
  }

  function element(tag, options = {}, children = []) {
    const node = document.createElement(tag);
    if (options.className) node.className = options.className;
    if (options.text !== undefined) node.textContent = String(options.text);
    if (options.role) node.setAttribute("role", options.role);
    if (options.tabIndex !== undefined) node.tabIndex = options.tabIndex;
    for (const child of children) if (child) node.append(child);
    return node;
  }

  function tag(value, label) {
    if (!value) return null;
    return element("span", { className: `tag ${String(value).toLowerCase()}`, text: `${label}: ${titleCase(value)}` });
  }

  function setLoading(output, message) {
    output.replaceChildren(element("p", { className: "loading", text: message, role: "status" }));
    output.setAttribute("aria-busy", "true");
  }

  function renderError(output, error) {
    const box = element("div", { className: "error-box", role: "alert", tabIndex: -1 });
    box.append(element("strong", { text: "Request failed" }), element("p", { text: error.message || String(error) }));
    output.replaceChildren(box);
    output.removeAttribute("aria-busy");
    box.focus();
    announce(`Request failed: ${error.message || error}`);
  }

  async function requestJSON(url, options = {}) {
    const send = async () => {
      const headers = new Headers(options.headers || {});
      if (state.authToken) headers.set("Authorization", `Bearer ${state.authToken}`);
      return fetch(url, { ...options, headers });
    };
    let response = await send();
    if (response.status === 401 && !state.authToken) {
      const token = window.prompt("Enter the Pyra HTTP bearer token");
      if (token) {
        state.authToken = token;
        response = await send();
      }
    }
    const contentType = response.headers.get("content-type") || "";
    const body = contentType.includes("application/json") ? await response.json() : await response.text();
    if (!response.ok) {
      const message = typeof body === "string" ? body.trim() : body.message || body.error;
      throw new Error(message || `${response.status} ${response.statusText}`);
    }
    return body;
  }

  function renderEvidence(evidence) {
    if (!Array.isArray(evidence) || evidence.length === 0) return null;
    const details = element("details", { className: "evidence" });
    details.append(element("summary", { text: `Evidence (${evidence.length})` }));
    const list = element("ol", { className: "evidence-list" });
    for (const record of evidence) {
      const location = [record.path, record.symbol].filter(Boolean).join(" · ");
      const lineRange = record.start_line ? `:${record.start_line}${record.end_line && record.end_line !== record.start_line ? `–${record.end_line}` : ""}` : "";
      const item = element("li");
      item.append(element("span", { text: `${titleCase(record.kind)} evidence` }));
      const meta = element("div", { className: "meta" }, [tag(record.authority, "Trust"), tag(record.freshness, "Freshness")]);
      item.append(meta);
      if (location) item.append(element("div", { className: "path", text: `${location}${lineRange}` }));
      if (record.quote) item.append(element("q", { text: record.quote }));
      list.append(item);
    }
    details.append(list);
    return details;
  }

  function sourceButton(item) {
    if (!item.path && !item.symbol) return null;
    const button = element("button", { className: "secondary", text: "Open source" });
    button.type = "button";
    button.addEventListener("click", () => {
      activateView("search", true);
      const form = document.querySelector('[data-panel="search"] form');
      form.elements.mode.value = "source";
      form.elements.text.value = item.symbol || item.path;
      form.requestSubmit();
    });
    return button;
  }

  function knowledgeButton(item) {
    const button = element("button", { className: "secondary", text: "Open page" });
    button.type = "button";
    button.addEventListener("click", () => {
      const form = document.querySelector('[data-panel="knowledge"] form');
      form.elements.mode.value = "page";
      form.elements.text.value = item.path || item.id || item.title || "";
      form.requestSubmit();
      form.querySelector("[data-cancel]").focus();
    });
    return button;
  }

  function renderItem(item, index, graphNode = false, panelName = "") {
    const article = element(graphNode ? "article" : "li", { className: graphNode ? "graph-node" : "result-item" });
    const heading = element("h3", { text: item.title || item.symbol || item.path || item.id || `Result ${index + 1}` });
    article.append(heading);
    if (item.summary) article.append(element("p", { text: item.summary }));
    if (item.path) article.append(element("div", { className: "path", text: item.path }));
    const meta = element("div", { className: "meta" }, [
      tag(item.authority, "Trust"),
      tag(item.freshness, "Freshness"),
      Number.isFinite(item.score) && item.score !== 0 ? tag(item.score.toFixed(2), "Score") : null
    ]);
    article.append(meta);
    const actions = element("div", { className: "item-actions" });
    if (panelName === "knowledge") actions.append(knowledgeButton(item));
    const openSource = sourceButton(item);
    if (openSource) actions.append(openSource);
    if (actions.childElementCount) article.append(actions);
    const evidence = renderEvidence(item.evidence);
    if (evidence) article.append(evidence);
    return article;
  }

  function renderWarnings(output, warnings) {
    if (!Array.isArray(warnings)) return;
    for (const warning of warnings) output.append(element("p", { className: "warning", text: warning }));
  }

  function renderProvenance(output, provenance) {
    if (!provenance || typeof provenance !== "object") return;
    const meta = element("div", { className: "meta" }, [
      tag(provenance.authority, "Trust"),
      tag(provenance.freshness, "Freshness"),
      provenance.provider ? tag(provenance.provider, "Provider") : null,
      provenance.model ? tag(provenance.model, "Model") : null
    ]);
    if (meta.childElementCount) output.append(meta);
    const evidence = renderEvidence(provenance.evidence);
    if (evidence) output.append(evidence);
  }

  function renderArchitecture(output) {
    output.replaceChildren();
    if (!state.architectureItems.length) {
      output.append(element("div", { className: "empty", text: "No architecture nodes were returned. Try a broader scope." }));
      return;
    }
    if (state.architectureDisplay === "graph") {
      const graph = element("div", { className: "graph", role: "list" });
      state.architectureItems.forEach((item, index) => {
        const node = renderItem(item, index, true);
        node.setAttribute("role", "listitem");
        graph.append(node);
      });
      output.append(graph);
    } else {
      const list = element("ol");
      state.architectureItems.forEach((item, index) => list.append(renderItem(item, index)));
      output.append(list);
    }
  }

  function renderResults(output, data, panelName) {
    output.replaceChildren();
    output.removeAttribute("aria-busy");
    const items = data && Array.isArray(data.items) ? data.items : [];
    if (panelName === "architecture") {
      state.architectureItems = items;
      renderArchitecture(output);
      renderWarnings(output, data && data.warnings);
    } else {
      renderWarnings(output, data && data.warnings);
      if (items.length) {
        const list = element("ol");
        items.forEach((item, index) => list.append(renderItem(item, index, false, panelName)));
        output.append(list);
      } else {
        output.append(element("div", { className: "empty", text: "No matching results. Change the operation or broaden the query." }));
      }
    }
    renderProvenance(output, data && data.provenance);
    if (data && data.page) {
      const page = data.page;
      output.append(element("p", { className: "hint", text: `${page.returned || items.length} returned${page.total ? ` of ${page.total}` : ""}${page.has_more ? "; more results are available" : ""}.` }));
    }
    announce(`${items.length} result${items.length === 1 ? "" : "s"} loaded`);
  }

  function statusDetails(data) {
    const output = document.querySelector("#status-output");
    output.replaceChildren();
    const details = [
      ["Revision", data.revision || "Not reported"],
      ["Availability", data.available ? "Available" : "Unavailable"],
      ["Providers", Array.isArray(data.providers) && data.providers.length ? data.providers.join(", ") : "None reported"]
    ];
    const list = element("dl");
    for (const [name, value] of details) list.append(element("dt", { text: name }), element("dd", { text: value }));
    output.append(list, element("div", { className: "meta" }, [tag(data.provenance && data.provenance.authority, "Trust"), tag(data.freshness || (data.provenance && data.provenance.freshness), "Freshness")]));
    renderWarnings(output, data.warnings);
    renderProvenance(output, data.provenance);
  }

  function statusMetrics(data) {
    const metrics = document.querySelector("#overview-metrics");
    const counts = data.counts || {};
    metrics.replaceChildren();
    for (const [label, value] of [["Files", counts.files], ["Symbols", counts.symbols], ["Wiki pages", counts.pages], ["Findings", counts.findings]]) {
      const card = element("div", { className: "metric" }, [element("strong", { text: Number.isFinite(value) ? value.toLocaleString() : "—" }), element("span", { text: label })]);
      metrics.append(card);
    }
  }

  async function loadStatus() {
    if (state.statusController) state.statusController.abort();
    const controller = new AbortController();
    state.statusController = controller;
    connection.textContent = "Connecting";
    connection.className = "status-chip";
    try {
      const data = await requestJSON(API.status, { signal: controller.signal, headers: { Accept: "application/json" } });
      if (controller.signal.aborted) return;
      statusMetrics(data);
      statusDetails(data);
      connection.textContent = data.available ? "Index available" : "Index unavailable";
      connection.className = `status-chip ${data.available ? "ok" : "error"}`;
      announce("Repository status updated");
    } catch (error) {
      if (error.name === "AbortError") return;
      connection.textContent = "Status error";
      connection.className = "status-chip error";
      renderError(document.querySelector("#status-output"), error);
    } finally {
      if (state.statusController === controller) state.statusController = null;
    }
  }

  async function submitQuery(form) {
    if (form.controller) form.controller.abort();
    const controller = new AbortController();
    form.controller = controller;
    const output = form.closest(".view").querySelector("[data-output]");
    const progress = form.closest(".view").querySelector("[data-progress]");
    const cancel = form.querySelector("[data-cancel]");
    cancel.hidden = false;
    if (progress) progress.hidden = false;
    setLoading(output, "Loading intelligence…");
    const endpoint = form.dataset.endpoint;
    const payload = {
      mode: form.elements.mode.value || form.dataset.defaultMode,
      text: form.elements.text.value.trim(),
      page: { limit: 50 },
      limits: { max_results: 50, max_bytes: 1048576 }
    };
    try {
      const data = await requestJSON(API[endpoint], {
        method: "POST",
        signal: controller.signal,
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify(payload)
      });
      if (!controller.signal.aborted) renderResults(output, data, form.closest(".view").dataset.panel);
    } catch (error) {
      if (error.name === "AbortError") {
        if (form.controller === controller) {
          output.replaceChildren(element("p", { className: "hint", text: "Request cancelled." }));
          output.removeAttribute("aria-busy");
          announce("Request cancelled");
        }
      } else renderError(output, error);
    } finally {
      if (form.controller === controller) {
        form.controller = null;
        cancel.hidden = true;
        if (progress) progress.hidden = true;
      }
    }
  }

  async function refreshIndex(button) {
    const output = document.querySelector("#diagnostics-output");
    const controller = new AbortController();
    button.disabled = true;
    setLoading(output, "Refreshing repository index…");
    try {
      const data = await requestJSON(API.refresh, { method: "POST", signal: controller.signal, headers: { "Content-Type": "application/json", Accept: "application/json" }, body: JSON.stringify({ full: true, limits: { timeout_ms: 30000 } }) });
      output.replaceChildren(element("p", { text: `Refresh complete: ${data.updated || 0} updated, ${data.skipped || 0} skipped.` }));
      renderWarnings(output, data.warnings);
      renderProvenance(output, data.provenance);
      await loadStatus();
    } catch (error) {
      if (error.name !== "AbortError") renderError(output, error);
    } finally { button.disabled = false; }
  }

  async function runDiagnostics(button) {
    const output = document.querySelector("#diagnostics-output");
    if (button.controller) {
      button.controller.abort();
      return;
    }
    const controller = new AbortController();
    button.controller = controller;
    button.textContent = "Cancel diagnostics";
    setLoading(output, "Running repository diagnostics…");
    try {
      const data = await requestJSON(API.analysis, {
        method: "POST",
        signal: controller.signal,
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify({ mode: "health", text: "repository diagnostics", page: { limit: 50 }, limits: { max_results: 50 } })
      });
      if (!controller.signal.aborted) renderResults(output, data, "overview");
    } catch (error) {
      if (error.name === "AbortError") {
        output.replaceChildren(element("p", { className: "hint", text: "Diagnostics cancelled." }));
        output.removeAttribute("aria-busy");
        announce("Diagnostics cancelled");
      } else renderError(output, error);
    } finally {
      if (button.controller === controller) {
        button.controller = null;
        button.textContent = "Run diagnostics";
      }
    }
  }

  function activateView(name, focus) {
    const chosen = panels.some(panel => panel.dataset.panel === name) ? name : "overview";
    panels.forEach(panel => { panel.hidden = panel.dataset.panel !== chosen; });
    navItems.forEach(item => {
      if (item.dataset.view === chosen) item.setAttribute("aria-current", "page");
      else item.removeAttribute("aria-current");
    });
    if (window.location.hash !== `#${chosen}`) history.replaceState(null, "", `#${chosen}`);
    const panel = panels.find(candidate => candidate.dataset.panel === chosen);
    if (focus) {
      const heading = panel.querySelector("h2");
      heading.tabIndex = -1;
      heading.focus();
    }
  }

  navItems.forEach((item, index) => {
    item.addEventListener("click", () => activateView(item.dataset.view, true));
    item.addEventListener("keydown", event => {
      let target;
      if (event.key === "ArrowDown" || event.key === "ArrowRight") target = navItems[(index + 1) % navItems.length];
      if (event.key === "ArrowUp" || event.key === "ArrowLeft") target = navItems[(index - 1 + navItems.length) % navItems.length];
      if (event.key === "Home") target = navItems[0];
      if (event.key === "End") target = navItems[navItems.length - 1];
      if (target) { event.preventDefault(); target.focus(); }
    });
  });

  document.querySelectorAll(".query-form").forEach(form => {
    const cancel = element("button", { className: "secondary", text: "Cancel request" });
    cancel.type = "button";
    cancel.dataset.cancel = "";
    cancel.hidden = true;
    cancel.addEventListener("click", () => { if (form.controller) form.controller.abort(); });
    form.append(cancel);
    form.addEventListener("submit", event => { event.preventDefault(); submitQuery(form); });
    const output = form.closest(".view").querySelector("[data-output]");
    output.setAttribute("aria-live", "polite");
    output.setAttribute("aria-relevant", "additions text");
  });

  document.querySelectorAll("[data-architecture-display]").forEach(button => {
    button.addEventListener("click", () => {
      state.architectureDisplay = button.dataset.architectureDisplay;
      document.querySelectorAll("[data-architecture-display]").forEach(candidate => candidate.setAttribute("aria-pressed", String(candidate === button)));
      renderArchitecture(document.querySelector('[data-panel="architecture"] [data-output]'));
    });
  });

  document.querySelector("#refresh-status").addEventListener("click", loadStatus);
  document.querySelector("[data-action=refresh-index]").addEventListener("click", event => refreshIndex(event.currentTarget));
  document.querySelector("[data-run=diagnostics]").addEventListener("click", event => runDiagnostics(event.currentTarget));
  window.addEventListener("hashchange", () => activateView(window.location.hash.slice(1), false));

  activateView(window.location.hash.slice(1) || "overview", false);
  loadStatus();
})();
