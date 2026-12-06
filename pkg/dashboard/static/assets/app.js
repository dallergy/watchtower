// Watchtower dashboard. No dependencies and no build step: the page is served by Watchtower itself.
// All data is rendered with textContent (never innerHTML), as container names, images and log
// messages are not trusted.
"use strict";

(() => {
  const TOKEN_KEY = "watchtower.token";
  const THEME_KEY = "watchtower.theme";

  const REGISTRY_PRESETS = {
    "docker.io": {
      label: "Docker Hub",
      password: "Personal access token",
      hint: "Create a read-only personal access token in Docker Hub under Account settings → Personal access tokens. Your account password works too, unless two-factor authentication is on.",
    },
    "ghcr.io": {
      label: "GitHub Container Registry",
      password: "Personal access token",
      hint: "Use your GitHub username and a personal access token (classic) with the read:packages scope.",
    },
    "quay.io": {
      label: "Quay.io",
      password: "Password or robot token",
      hint: "Use a robot account (name like org+robot) and its token, or your encrypted CLI password.",
    },
    "registry.gitlab.com": {
      label: "GitLab Container Registry",
      password: "Access token",
      hint: "Use a personal, project or group access token with the read_registry scope, or a deploy token.",
    },
    custom: {
      label: "Other registry",
      password: "Password or access token",
      hint: "The address is the host name of the registry, with its port if it is not 443.",
    },
  };

  const REGISTRY_NAMES = {
    "index.docker.io": "Docker Hub",
    "ghcr.io": "GitHub Container Registry",
    "quay.io": "Quay.io",
    "registry.gitlab.com": "GitLab Container Registry",
  };

  const RESULT_LABELS = {
    Fresh: ["Up to date", "ok"],
    Stale: ["Update available", "warn"],
    Updated: ["Updated", "info"],
    Failed: ["Failed", "err"],
    Skipped: ["Skipped", "err"],
    Scanned: ["Checked", ""],
    Unknown: ["Unknown", ""],
  };

  const TABS = ["overview", "containers", "activity", "registries", "logs", "settings"];

  const state = {
    token: null,
    status: null,
    containers: null,
    registries: null,
    logs: [],
    logSeq: 0,
    tab: "overview",
    wasRunning: false,
    statusTimer: null,
    logTimer: null,
    openRuns: new Set(),
  };

  // ------------------------------------------------------------------ helpers

  const $ = (id) => document.getElementById(id);

  function h(tag, attrs, ...children) {
    const el = document.createElement(tag);
    if (attrs) {
      for (const [key, value] of Object.entries(attrs)) {
        if (value === undefined || value === null || value === false) continue;
        if (key === "class") el.className = value;
        else if (key === "text") el.textContent = value;
        else if (key.startsWith("on")) el.addEventListener(key.slice(2), value);
        else if (value === true) el.setAttribute(key, "");
        else el.setAttribute(key, value);
      }
    }
    for (const child of children.flat()) {
      if (child === undefined || child === null || child === false) continue;
      el.append(child instanceof Node ? child : document.createTextNode(String(child)));
    }
    return el;
  }

  function svg(path) {
    const ns = "http://www.w3.org/2000/svg";
    const el = document.createElementNS(ns, "svg");
    el.setAttribute("viewBox", "0 0 24 24");
    el.setAttribute("aria-hidden", "true");
    const p = document.createElementNS(ns, "path");
    p.setAttribute("d", path);
    el.append(p);
    return el;
  }

  const ICONS = {
    check: "M20 6 9 17l-5-5",
    x: "M18 6 6 18M6 6l12 12",
    spin: "M21 12a9 9 0 1 1-6.2-8.56",
    search: "M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM21 21l-4.3-4.3",
    sun: "M12 17a5 5 0 1 0 0-10 5 5 0 0 0 0 10zM12 1v2M12 21v2M4.2 4.2l1.4 1.4M18.4 18.4l1.4 1.4M1 12h2M21 12h2M4.2 19.8l1.4-1.4M18.4 5.6l1.4-1.4",
    moon: "M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z",
    auto: "M12 3a9 9 0 1 0 0 18zM12 3a9 9 0 0 1 0 18",
  };

  function badge(text, kind) {
    return h("span", { class: "badge" + (kind ? " " + kind : "") }, text);
  }

  function replace(el, ...children) {
    el.replaceChildren(...children.flat().filter((c) => c !== null && c !== undefined && c !== false));
  }

  function relTime(date, now = new Date()) {
    const diff = (new Date(date).getTime() - now.getTime()) / 1000;
    const abs = Math.abs(diff);
    const units = [
      ["day", 86400],
      ["hour", 3600],
      ["minute", 60],
      ["second", 1],
    ];
    const fmt = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
    if (abs < 45) return diff < 0 ? "just now" : "in a few seconds";
    for (const [unit, secs] of units) {
      if (abs >= secs || unit === "second") {
        return fmt.format(Math.round(diff / secs), unit);
      }
    }
    return "";
  }

  function fmtDateTime(date) {
    return new Date(date).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
  }

  function fmtTime(date) {
    return new Date(date).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
  }

  function duration(start, end) {
    const secs = Math.max(0, Math.round((new Date(end) - new Date(start)) / 1000));
    if (secs < 60) return secs + "s";
    const mins = Math.floor(secs / 60);
    return mins + "m " + (secs % 60) + "s";
  }

  function registryName(host) {
    return REGISTRY_NAMES[host] || host;
  }

  const REGISTRY_INITIALS = { "index.docker.io": "DH", "ghcr.io": "GH", "quay.io": "Q", "registry.gitlab.com": "GL" };

  function registryAvatar(host) {
    return h("div", { class: "reg-avatar", "aria-hidden": "true" }, REGISTRY_INITIALS[host] || host.replace(/^www\./, "").slice(0, 2).toUpperCase());
  }

  function toast(message, kind) {
    const el = h("div", { class: "toast" + (kind ? " " + kind : ""), role: kind === "err" ? "alert" : "status" }, message);
    $("toasts").append(el);
    setTimeout(() => el.remove(), kind === "err" ? 7000 : 4000);
  }

  function confirmDialog(title, body, okLabel) {
    return new Promise((resolve) => {
      const dialog = $("confirm");
      $("confirm-title").textContent = title;
      $("confirm-body").textContent = body;
      $("confirm-ok").textContent = okLabel || "Confirm";
      dialog.addEventListener("close", () => resolve(dialog.returnValue === "ok"), { once: true });
      dialog.showModal();
    });
  }

  // ------------------------------------------------------------------ API

  class ApiError extends Error {
    constructor(status, message) {
      super(message);
      this.status = status;
    }
  }

  async function api(method, path, body) {
    const opts = { method, headers: { Authorization: "Bearer " + state.token }, cache: "no-store" };
    if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch(path, opts);
    } catch (err) {
      throw new ApiError(0, "Could not reach Watchtower");
    }
    if (res.status === 401) {
      signOut("Your session is no longer valid. Sign in again.");
      throw new ApiError(401, "Unauthorized");
    }
    if (res.status === 204) return null;
    let data = null;
    const text = await res.text();
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        data = null;
      }
    }
    if (!res.ok) {
      const message = (data && data.error) || (res.status === 404 || res.status === 405
        ? "This endpoint is not available. Is the dashboard enabled (WATCHTOWER_HTTP_API_UI)?"
        : "Request failed (" + res.status + ")");
      throw new ApiError(res.status, message);
    }
    return data;
  }

  // ------------------------------------------------------------------ auth

  function storedToken() {
    return sessionStorage.getItem(TOKEN_KEY) || localStorage.getItem(TOKEN_KEY);
  }

  async function signIn(token, remember) {
    state.token = token;
    await api("GET", "v1/status");
    sessionStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(TOKEN_KEY);
    (remember ? localStorage : sessionStorage).setItem(TOKEN_KEY, token);
  }

  function signOut(message) {
    state.token = null;
    sessionStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(TOKEN_KEY);
    clearTimeout(state.statusTimer);
    clearTimeout(state.logTimer);
    state.status = state.containers = state.registries = null;
    state.logs = [];
    state.logSeq = 0;
    $("app").hidden = true;
    $("login").hidden = false;
    $("login-token").value = "";
    const err = $("login-error");
    err.hidden = !message;
    err.textContent = message || "";
    $("login-token").focus();
  }

  function showApp() {
    $("login").hidden = true;
    $("app").hidden = false;
    route();
    refreshStatus();
    refreshContainers();
    refreshRegistries();
  }

  // ------------------------------------------------------------------ routing

  function route() {
    const tab = location.hash.replace(/^#\/?/, "") || "overview";
    state.tab = TABS.includes(tab) ? tab : "overview";
    for (const name of TABS) {
      $("tab-" + name).hidden = name !== state.tab;
    }
    for (const link of document.querySelectorAll(".tabs a")) {
      const active = link.dataset.tab === state.tab;
      link.classList.toggle("active", active);
      if (active) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
    }
    if (!state.token) return;
    if (state.tab === "containers") refreshContainers();
    if (state.tab === "registries") refreshRegistries();
    if (state.tab === "logs") pollLogs();
    else clearTimeout(state.logTimer);
  }

  // ------------------------------------------------------------------ status

  async function refreshStatus() {
    clearTimeout(state.statusTimer);
    try {
      state.status = await api("GET", "v1/status");
      renderStatus();
      const running = !!state.status.current;
      if (state.wasRunning && !running) {
        const last = state.status.runs[0];
        if (last) toast(runSummaryText(last), last.failed || last.error ? "err" : "ok");
        refreshContainers();
      }
      state.wasRunning = running;
    } catch (err) {
      if (err.status === 401) return;
    }
    if (state.token) {
      state.statusTimer = setTimeout(refreshStatus, state.wasRunning ? 2000 : 10000);
    }
  }

  function runSummaryText(run) {
    const what = run.mode === "check" ? "Check" : "Update";
    if (run.error) return what + " failed: " + run.error;
    const parts = [run.scanned + " scanned"];
    if (run.mode === "check") parts.push(run.stale + " with updates");
    else parts.push(run.updated + " updated");
    if (run.failed) parts.push(run.failed + " failed");
    return what + " finished: " + parts.join(", ");
  }

  function renderStatus() {
    const s = state.status;
    if (!s) return;
    $("version").textContent = s.config.version;

    const runState = $("run-state");
    const busy = !!s.current;
    runState.classList.toggle("busy", busy);
    runState.querySelector(".run-state-text").textContent = busy
      ? (s.current.mode === "check" ? "Checking for updates…" : "Updating…")
      : "Idle";
    $("btn-check").disabled = busy;
    $("btn-update").disabled = busy;

    renderOverview();
    renderActivity();
    renderSettings();
    if (state.containers) renderContainers();
  }

  function renderOverview() {
    const s = state.status;
    const now = new Date(s.now);

    // Watched containers
    if (state.containers) {
      const watched = state.containers.filter((c) => c.watched);
      $("stat-watched").textContent = watched.length;
      $("stat-watched-sub").textContent = "of " + state.containers.length + " visible";
      const stale = watched.filter((c) => c.lastResult && c.lastResult.state === "Stale");
      $("stat-stale").textContent = stale.length;
      $("stat-stale").classList.toggle("warn", stale.length > 0);
      $("stat-stale-sub").textContent = stale.length
        ? stale.slice(0, 3).map((c) => c.name).join(", ") + (stale.length > 3 ? "…" : "")
        : watched.some((c) => c.lastResult) ? "Everything is up to date" : "Not checked yet";
    }

    // Last run
    const last = s.runs.find((r) => !r.running);
    if (last) {
      $("stat-last").textContent = relTime(last.finishedAt, now);
      $("stat-last-sub").textContent = runSummaryText(last).replace(/^(Check|Update) finished: /, "");
    } else {
      $("stat-last").textContent = "Never";
      $("stat-last-sub").textContent = "No runs since startup";
    }

    // Next run
    if (s.nextRun) {
      $("stat-next").textContent = relTime(s.nextRun, now);
      $("stat-next-sub").textContent = fmtDateTime(s.nextRun);
    } else {
      $("stat-next").textContent = "Manual";
      $("stat-next-sub").textContent = s.config.updateApi ? "Triggered through the HTTP API" : "Periodic runs are disabled";
    }

    const runs = s.runs.slice(0, 5);
    replace($("overview-runs"), runs.length ? runs.map((r) => runRow(r, now)) : h("p", { class: "empty" }, "No runs yet. Use “Check for updates” to run one now."));

    renderOverviewRegistries();
  }

  function renderOverviewRegistries() {
    const target = $("overview-registries");
    const reg = state.registries;
    if (!reg) {
      replace(target, h("p", { class: "muted small" }, "Loading…"));
      return;
    }
    const items = reg.registries.map((r) => h("div", { class: "reg" },
      registryAvatar(r.registry),
      h("div", { class: "reg-main" },
        h("span", { class: "reg-name" }, registryName(r.registry)),
        h("span", { class: "reg-sub" }, r.username))));
    if (reg.other.envUsername) {
      items.push(h("div", { class: "reg" },
        h("div", { class: "reg-avatar", "aria-hidden": "true" }, "ENV"),
        h("div", { class: "reg-main" },
          h("span", { class: "reg-name" }, "All registries"),
          h("span", { class: "reg-sub" }, reg.other.envUsername + " (REPO_USER)"))));
    }
    if (!items.length) {
      replace(target,
        h("p", { class: "muted small" }, "No registry logins yet. Without a login, Docker Hub limits how often images can be checked and pulled, and private images cannot be updated."),
        h("p", null, h("a", { href: "#registries", class: "btn btn-sm", onclick: () => presetRegistry("docker.io") }, "Add a Docker Hub login")));
      return;
    }
    replace(target, h("div", { class: "reg-list" }, items));
  }

  // ------------------------------------------------------------------ runs

  function runIcon(run) {
    if (run.running) return h("span", { class: "run-icon busy" }, svg(ICONS.spin));
    if (run.error || run.failed) return h("span", { class: "run-icon err" }, svg(ICONS.x));
    return h("span", { class: "run-icon ok" }, svg(run.mode === "check" ? ICONS.search : ICONS.check));
  }

  const TRIGGER_LABELS = {
    schedule: "Scheduled",
    api: "HTTP API",
    dashboard: "Dashboard",
    "run-once": "Run once",
  };

  function runTitle(run) {
    const what = run.mode === "check" ? "Check for updates" : "Update";
    const targets = [...(run.containerNames || []), ...(run.images || [])];
    return targets.length ? what + " · " + targets.join(", ") : what;
  }

  function runMeta(run, now) {
    const parts = [TRIGGER_LABELS[run.trigger] || run.trigger];
    if (run.running) parts.push("started " + relTime(run.startedAt, now));
    else parts.push(relTime(run.finishedAt, now), "took " + duration(run.startedAt, run.finishedAt));
    return parts.join(" · ");
  }

  function runCounts(run) {
    if (run.running) return [badge("Running", "info")];
    if (run.error) return [badge("Error", "err")];
    const out = [badge(run.scanned + " scanned", "plain")];
    if (run.stale && run.mode === "check") out.push(badge(run.stale + " with updates", "warn"));
    if (run.updated) out.push(badge(run.updated + " updated", "info"));
    if (run.failed) out.push(badge(run.failed + " failed", "err"));
    if (run.skipped) out.push(badge(run.skipped + " skipped", "err"));
    return out;
  }

  function runRow(run, now) {
    return h("div", { class: "run" },
      h("div", { class: "run-row" },
        runIcon(run),
        h("div", { class: "run-main" },
          h("span", { class: "run-title" }, runTitle(run)),
          h("span", { class: "run-meta" }, runMeta(run, now))),
        h("div", { class: "run-counts" }, runCounts(run))));
  }

  function renderActivity() {
    const s = state.status;
    const now = new Date(s.now);
    const target = $("activity-runs");
    if (!s.runs.length) {
      replace(target, h("div", { class: "card" }, h("p", { class: "empty" }, "No runs yet since Watchtower started.")));
      return;
    }
    replace(target, s.runs.map((run) => {
      const details = h("details", { class: "run", open: state.openRuns.has(run.id) },
        h("summary", null,
          runIcon(run),
          h("div", { class: "run-main" },
            h("span", { class: "run-title" }, runTitle(run)),
            h("span", { class: "run-meta" }, runMeta(run, now))),
          h("div", { class: "run-counts" }, runCounts(run))),
        h("div", { class: "run-body" },
          run.error ? h("div", { class: "notice err run-error" }, run.error) : null,
          run.running ? h("p", { class: "empty" }, "In progress…")
            : run.containers.length ? runTable(run)
              : h("p", { class: "empty" }, "No containers matched.")));
      details.addEventListener("toggle", () => {
        if (details.open) state.openRuns.add(run.id);
        else state.openRuns.delete(run.id);
      });
      return details;
    }));
  }

  function resultBadge(stateName) {
    const [label, kind] = RESULT_LABELS[stateName] || [stateName, ""];
    return badge(label, kind);
  }

  function runTable(run) {
    return h("div", { class: "table-wrap" },
      h("table", { class: "table" },
        h("thead", null, h("tr", null, h("th", null, "Container"), h("th", null, "Image"), h("th", null, "Result"), h("th", null, "Image ID"))),
        h("tbody", null, run.containers.map((c) => h("tr", null,
          h("td", null, h("div", { class: "name" }, c.name), c.error ? h("div", { class: "error-text" }, c.error) : null),
          h("td", { class: "image-cell mono" }, c.image),
          h("td", null, resultBadge(c.state)),
          h("td", { class: "mono" },
            c.latestImage && c.latestImage !== c.currentImage ? c.currentImage + " → " + c.latestImage : c.currentImage || "–"))))));
  }

  async function startRun(mode, containers) {
    const label = mode === "check" ? "Check" : "Update";
    try {
      await api("POST", "v1/runs", { mode, containers: containers || [] });
      toast(label + " started" + (containers && containers.length ? " for " + containers.join(", ") : ""));
      state.wasRunning = true;
      refreshStatus();
    } catch (err) {
      if (err.status !== 401) toast(err.message, "err");
    }
  }

  // ------------------------------------------------------------------ containers

  async function refreshContainers() {
    try {
      state.containers = await api("GET", "v1/containers");
    } catch (err) {
      if (err.status === 401) return;
      state.containers = null;
      $("container-empty").hidden = false;
      $("container-empty").textContent = err.message;
      replace($("container-rows"));
      return;
    }
    renderContainers();
    if (state.status) renderOverview();
  }

  function renderContainers() {
    const all = state.containers || [];
    const query = $("container-search").value.trim().toLowerCase();
    const watchedOnly = $("container-watched").checked;
    const rows = all
      .filter((c) => !watchedOnly || c.watched)
      .filter((c) => !query || c.name.toLowerCase().includes(query) || c.image.toLowerCase().includes(query))
      .sort((a, b) => Number(b.watched) - Number(a.watched) || a.name.localeCompare(b.name));

    const busy = !!(state.status && state.status.current);
    replace($("container-rows"), rows.map((c) => {
      const tags = [];
      if (!c.watched) tags.push(badge("Not watched", "plain"));
      if (c.monitorOnly) tags.push(badge("Monitor only", "plain"));
      if (c.noPull) tags.push(badge("No pull", "plain"));
      if (c.isWatchtower) tags.push(badge("Watchtower", "info"));
      const result = c.lastResult;
      const canUpdate = c.watched && !c.monitorOnly;
      return h("tr", { class: c.watched ? "" : "unwatched" },
        h("td", null,
          h("div", { class: "name" }, c.name),
          h("div", { class: "sub mono" }, c.imageId || ""),
          tags.length ? h("div", { class: "tags" }, tags) : null),
        h("td", { class: "image-cell mono" }, c.image),
        h("td", null, badge(c.state || "unknown", c.state === "running" ? "ok" : c.state === "restarting" ? "warn" : "")),
        h("td", null,
          result ? resultBadge(result.state) : h("span", { class: "muted small" }, c.watched ? "Not checked yet" : "–"),
          result ? h("div", { class: "sub" }, relTime(result.checkedAt)) : null,
          result && result.error ? h("div", { class: "error-text" }, result.error) : null),
        h("td", { class: "right" },
          c.watched ? h("button", {
            class: "btn btn-sm" + (result && result.state === "Stale" && canUpdate ? " btn-primary" : ""),
            type: "button",
            disabled: busy,
            title: canUpdate ? "Pull the latest " + c.image + " and recreate " + c.name + " if it changed" : "Check " + c.image + " for a new version",
            onclick: () => startRun(canUpdate ? "update" : "check", [c.name]),
          }, canUpdate ? "Update" : "Check") : null));
    }));

    const empty = $("container-empty");
    empty.hidden = rows.length > 0;
    empty.textContent = all.length === 0 ? "Watchtower cannot see any containers."
      : watchedOnly && !all.some((c) => c.watched) ? "No containers are watched. Uncheck “Watched only” to see all containers."
        : "No containers match the filter.";
  }

  // ------------------------------------------------------------------ registries

  async function refreshRegistries() {
    try {
      state.registries = await api("GET", "v1/registries");
    } catch (err) {
      if (err.status !== 401) replace($("registry-list"), h("p", { class: "muted small" }, err.message));
      return;
    }
    renderRegistries();
    renderOverviewRegistries();
  }

  function renderRegistries() {
    const reg = state.registries;

    const readonly = $("registry-readonly");
    readonly.hidden = reg.writable;
    readonly.textContent = "Saving logins is disabled: no credentials file is configured, or it could not be read. Set WATCHTOWER_REGISTRY_CREDENTIALS_FILE and check the logs. You can still test logins.";
    $("registry-save").disabled = !reg.writable;

    replace($("registry-list"), reg.registries.length
      ? h("div", { class: "reg-list" }, reg.registries.map((r) => h("div", { class: "reg" },
        registryAvatar(r.registry),
        h("div", { class: "reg-main" },
          h("span", { class: "reg-name" }, registryName(r.registry)),
          h("span", { class: "reg-sub" }, r.username + (r.registry !== registryName(r.registry) ? " · " + r.registry : "") + " · saved " + relTime(r.updatedAt))),
        h("div", { class: "reg-actions" },
          h("button", { class: "btn btn-sm", type: "button", onclick: () => testStored(r) }, "Test"),
          h("button", { class: "btn btn-sm", type: "button", onclick: () => editRegistry(r) }, "Edit"),
          h("button", { class: "btn btn-sm btn-danger", type: "button", onclick: () => removeRegistry(r) }, "Remove")))))
      : h("p", { class: "muted small" }, "No logins have been saved in the dashboard yet."));

    $("registry-file").textContent = reg.file ? "Stored in " + reg.file + ". Mount a volume there to keep the logins when the container is recreated." : "";

    const other = [];
    other.push(h("div", { class: "source" },
      h("strong", null, "Environment variables"),
      reg.other.envUsername
        ? h("span", null, "REPO_USER is set to ", h("code", null, reg.other.envUsername), ". It is used for every registry without a login saved here.")
        : h("span", { class: "muted" }, "REPO_USER and REPO_PASS are not set.")));
    other.push(h("div", { class: "source" },
      h("strong", null, "Docker config file"),
      reg.other.configFile
        ? h("span", null,
          h("code", null, reg.other.configFile),
          reg.other.configRegistries.length ? " has credentials for " + reg.other.configRegistries.join(", ") : " has no stored credentials",
          reg.other.credentialsStore ? " (credential helper: " + reg.other.credentialsStore + ")" : "",
          ".")
        : h("span", { class: "muted" }, "No config file found. Mount one at /config.json, or set DOCKER_CONFIG.")));
    replace($("registry-other"), other);
  }

  function presetRegistry(value) {
    const select = $("registry-preset");
    select.value = value in REGISTRY_PRESETS ? value : "custom";
    if (select.value === "custom") $("registry-custom").value = value === "custom" ? "" : value;
    updateRegistryForm();
  }

  function updateRegistryForm() {
    const preset = $("registry-preset").value;
    const info = REGISTRY_PRESETS[preset];
    $("registry-custom-field").hidden = preset !== "custom";
    $("registry-password-label").textContent = info.password;
    $("registry-hint").textContent = info.hint;
    $("registry-result").hidden = true;
  }

  function registryFormValue() {
    const preset = $("registry-preset").value;
    return {
      registry: preset === "custom" ? $("registry-custom").value.trim() : preset,
      username: $("registry-username").value.trim(),
      password: $("registry-password").value,
    };
  }

  function showRegistryResult(kind, ...content) {
    const el = $("registry-result");
    el.className = "notice " + kind;
    replace(el, ...content);
    el.hidden = false;
  }

  function verificationContent(v) {
    const out = [h("strong", null, v.verified ? "Login successful. " : "Saved without a check. "), v.verified ? "" : v.message];
    if (v.rateLimit) {
      out.push(h("div", null, "Docker Hub pulls left: " + v.rateLimit.remaining + " of " + v.rateLimit.limit + (v.rateLimit.window ? " per " + v.rateLimit.window : "") + "."));
    }
    return out;
  }

  async function withBusy(buttons, fn) {
    const states = buttons.map((b) => b.disabled);
    buttons.forEach((b) => { b.disabled = true; });
    try {
      return await fn();
    } finally {
      buttons.forEach((b, i) => { b.disabled = states[i]; });
    }
  }

  async function testRegistry() {
    const value = registryFormValue();
    if (!value.registry) return showRegistryResult("err", "Enter the address of the registry.");
    showRegistryResult("", "Checking the login…");
    await withBusy([$("registry-test"), $("registry-save")], async () => {
      try {
        const res = await api("POST", "v1/registries/test", value);
        showRegistryResult(res.verification.verified ? "ok" : "warn", ...verificationContent(res.verification));
      } catch (err) {
        if (err.status !== 401) showRegistryResult("err", err.message);
      }
    });
  }

  async function saveRegistry(event) {
    event.preventDefault();
    const value = registryFormValue();
    if (!value.registry) return showRegistryResult("err", "Enter the address of the registry.");
    showRegistryResult("", "Checking and saving the login…");
    await withBusy([$("registry-test"), $("registry-save")], async () => {
      try {
        const res = await api("POST", "v1/registries", value);
        showRegistryResult("ok", h("strong", null, "Saved. "), "Watchtower uses this login for " + registryName(res.registry) + " from its next check.",
          res.verification && res.verification.rateLimit ? verificationContent(res.verification).slice(2) : "");
        $("registry-password").value = "";
        toast("Saved the login for " + registryName(res.registry), "ok");
        refreshRegistries();
      } catch (err) {
        if (err.status !== 401) showRegistryResult("err", err.message);
      }
    });
  }

  async function testStored(r) {
    try {
      const res = await api("POST", "v1/registries/test", { registry: r.registry });
      const v = res.verification;
      let message = registryName(r.registry) + ": " + (v.verified ? "login successful" : v.message);
      if (v.rateLimit) message += " · " + v.rateLimit.remaining + "/" + v.rateLimit.limit + " pulls left";
      toast(message, v.verified ? "ok" : "");
    } catch (err) {
      if (err.status !== 401) toast(registryName(r.registry) + ": " + err.message, "err");
    }
  }

  function editRegistry(r) {
    presetRegistry(r.registry === "index.docker.io" ? "docker.io" : r.registry);
    $("registry-username").value = r.username;
    $("registry-password").value = "";
    $("registry-password").focus();
    showRegistryResult("", "Enter the new password or token, or test the saved one by leaving it empty.");
  }

  async function removeRegistry(r) {
    const ok = await confirmDialog("Remove login?", "Watchtower will no longer use the login of " + r.username + " for " + registryName(r.registry) + ".", "Remove");
    if (!ok) return;
    try {
      await api("DELETE", "v1/registries/" + encodeURIComponent(r.registry));
      toast("Removed the login for " + registryName(r.registry), "ok");
      refreshRegistries();
    } catch (err) {
      if (err.status !== 401) toast(err.message, "err");
    }
  }

  // ------------------------------------------------------------------ logs

  const LEVEL_RANK = { panic: 0, fatal: 1, error: 2, warning: 3, info: 4 };

  async function pollLogs() {
    clearTimeout(state.logTimer);
    if (!state.token || state.tab !== "logs") return;
    try {
      const entries = await api("GET", "v1/logs?since=" + state.logSeq);
      if (entries.length) {
        state.logs.push(...entries);
        if (state.logs.length > 1000) state.logs.splice(0, state.logs.length - 1000);
        state.logSeq = entries[entries.length - 1].seq;
        renderLogs(entries);
      } else if (!$("log-view").childElementCount) {
        renderLogs();
      }
    } catch (err) {
      if (err.status === 401) return;
    }
    state.logTimer = setTimeout(pollLogs, 3000);
  }

  function logLine(entry) {
    const fields = entry.fields ? Object.entries(entry.fields).map(([k, v]) => k + "=" + v).join(" ") : "";
    return h("div", { class: "log" },
      h("span", { class: "log-time", title: fmtDateTime(entry.time) }, fmtTime(entry.time)),
      h("span", { class: "log-level " + entry.level }, entry.level === "warning" ? "warn" : entry.level),
      h("span", { class: "log-msg" }, entry.message, fields ? h("span", { class: "log-fields" }, "  " + fields) : null));
  }

  function renderLogs(newEntries) {
    const view = $("log-view");
    const max = LEVEL_RANK[$("log-level").value];
    const visible = (e) => (LEVEL_RANK[e.level] ?? 4) <= max;
    if (newEntries && view.childElementCount && !view.querySelector(".empty")) {
      view.append(...newEntries.filter(visible).map(logLine));
    } else {
      const lines = state.logs.filter(visible).map(logLine);
      replace(view, lines.length ? lines : h("p", { class: "empty" }, "No log messages yet."));
    }
    if ($("log-follow").checked) view.scrollTop = view.scrollHeight;
  }

  // ------------------------------------------------------------------ settings

  function renderSettings() {
    const c = state.status.config;
    const yes = (v) => (v ? "Yes" : "No");
    const rows = [
      ["Version", c.version],
      ["Schedule", c.periodicRuns ? c.schedule : "Disabled (HTTP API mode)"],
      ["Container selection", c.filter],
      ["Scope", c.scope || "None"],
      ["Only containers with the enable label", yes(c.labelEnable)],
      ["Labels take precedence", yes(c.labelPrecedence)],
      ["Monitor only", yes(c.monitorOnly)],
      ["Remove old images (cleanup)", yes(c.cleanup)],
      ["Skip restarts", yes(c.noRestart)],
      ["Skip pulls", yes(c.noPull)],
      ["Include stopped containers", yes(c.includeStopped)],
      ["Start stopped containers after updating", yes(c.reviveStopped)],
      ["Rolling restart", yes(c.rollingRestart)],
      ["Lifecycle hooks", yes(c.lifecycleHooks)],
      ["Stop timeout", c.stopTimeout],
      ["Notifications", c.notifiers.length ? c.notifiers.join(", ") : "None"],
      ["HTTP update API", yes(c.updateApi)],
      ["Metrics API", yes(c.metricsApi)],
      ["Registry logins file", c.credentialsFile || "Not set"],
      ["Docker host", c.dockerHost || "Default"],
    ];
    if (c.dockerApiVersion) rows.push(["Docker API version", c.dockerApiVersion]);
    replace($("settings-list"), rows.flatMap(([k, v]) => [h("dt", null, k), h("dd", null, v)]));
  }

  // ------------------------------------------------------------------ theme

  function applyTheme(theme) {
    if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
    else delete document.documentElement.dataset.theme;
    const btn = $("btn-theme");
    const next = { auto: "light", light: "dark", dark: "auto" }[theme] || "light";
    btn.replaceChildren(svg(theme === "light" ? ICONS.sun : theme === "dark" ? ICONS.moon : ICONS.auto));
    btn.title = "Theme: " + (theme || "auto") + " (switch to " + next + ")";
  }

  function cycleTheme() {
    const current = localStorage.getItem(THEME_KEY) || "auto";
    const next = { auto: "light", light: "dark", dark: "auto" }[current] || "auto";
    localStorage.setItem(THEME_KEY, next);
    applyTheme(next);
  }

  // ------------------------------------------------------------------ init

  function init() {
    applyTheme(localStorage.getItem(THEME_KEY) || "auto");

    $("login-form").addEventListener("submit", async (event) => {
      event.preventDefault();
      const token = $("login-token").value.trim();
      const btn = event.submitter || event.target.querySelector("button");
      btn.disabled = true;
      $("login-error").hidden = true;
      try {
        await signIn(token, $("login-remember").checked);
        showApp();
      } catch (err) {
        state.token = null;
        $("login-error").hidden = false;
        $("login-error").textContent = err.status === 401 ? "That token is not valid." : err.message;
      } finally {
        btn.disabled = false;
      }
    });

    $("btn-logout").addEventListener("click", () => signOut());
    $("btn-theme").addEventListener("click", cycleTheme);
    $("btn-check").addEventListener("click", () => startRun("check"));
    $("btn-update").addEventListener("click", async () => {
      const ok = await confirmDialog("Update all watched containers?", "Watchtower pulls new images and recreates every watched container that has a newer image.", "Update now");
      if (ok) startRun("update");
    });
    $("btn-refresh-containers").addEventListener("click", refreshContainers);
    $("container-search").addEventListener("input", renderContainers);
    $("container-watched").addEventListener("change", renderContainers);
    $("registry-preset").addEventListener("change", updateRegistryForm);
    $("registry-test").addEventListener("click", testRegistry);
    $("registry-form").addEventListener("submit", saveRegistry);
    $("log-level").addEventListener("change", () => renderLogs());
    $("btn-clear-logs").addEventListener("click", () => {
      state.logs = [];
      renderLogs();
    });
    window.addEventListener("hashchange", route);
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden && state.token) refreshStatus();
    });

    updateRegistryForm();

    const token = storedToken();
    if (!token) {
      signOut();
      return;
    }
    state.token = token;
    api("GET", "v1/status").then(showApp).catch((err) => {
      if (err.status !== 401) signOut(err.message);
    });
  }

  document.addEventListener("DOMContentLoaded", init);
})();
