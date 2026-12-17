const $ = (id) => document.getElementById(id);

const state = {
  revision: "",
  contentHash: "",
  profiles: [],
  daemon: { ok: false },
  store: { state: "" },
  selectedId: null,
  filter: "",
  view: "all",
  sort: "name",
  pending: false,
};

let editing = null;
let pendingDelete = null;
let pendingSelectName = null;
let toastTimer = null;
let openMenuId = null;

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined && text !== null) node.textContent = text;
  return node;
}

function icon(paths) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.innerHTML = paths;
  return svg;
}

const icons = {
  database: '<ellipse cx="12" cy="5.5" rx="6.5" ry="2.5" stroke="currentColor" stroke-width="1.7"/><path d="M5.5 5.5v13c0 1.4 2.9 2.5 6.5 2.5s6.5-1.1 6.5-2.5v-13M5.5 12c0 1.4 2.9 2.5 6.5 2.5s6.5-1.1 6.5-2.5" stroke="currentColor" stroke-width="1.7"/>',
  status: '<circle cx="12" cy="12" r="7" stroke="currentColor" stroke-width="1.7"/><path d="m9 12 2 2 4-4" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/>',
  lock: '<rect x="5" y="10" width="14" height="10" rx="2" stroke="currentColor" stroke-width="1.7"/><path d="M8 10V8a4 4 0 0 1 8 0v2" stroke="currentColor" stroke-width="1.7"/>',
  route: '<circle cx="6" cy="7" r="2" stroke="currentColor" stroke-width="1.7"/><circle cx="18" cy="17" r="2" stroke="currentColor" stroke-width="1.7"/><path d="M8 7h5a3 3 0 0 1 3 3v3" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/>',
  rows: '<path d="M5 7h14M5 12h14M5 17h14" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/>',
  plus: '<path d="M12 5v14M5 12h14" stroke="currentColor" stroke-width="2" stroke-linecap="round"/>',
};

async function api(path, options = {}) {
  const headers = { "X-Querion-UI": "1", ...(options.headers || {}) };
  if (options.body) headers["Content-Type"] = "application/json";
  const res = await fetch(path, { credentials: "same-origin", ...options, headers });
  const text = await res.text();
  let data = {};
  if (text) {
    try { data = JSON.parse(text); } catch { data = { error: text }; }
  }
  if (!res.ok) {
    const err = new Error(data.error || res.statusText || "request failed");
    err.status = res.status;
    err.data = data;
    throw err;
  }
  return data;
}

function showToast(message, isError = false, sticky = false) {
  const node = $("toast");
  node.textContent = message;
  node.className = "toast" + (isError ? " err" : "");
  node.hidden = false;
  clearTimeout(toastTimer);
  if (!sticky) toastTimer = setTimeout(() => { node.hidden = true; }, 6000);
}

function setTestStatus(node, text, kind) {
  if (!node) return;
  node.textContent = text;
  node.className = "test-status" + (kind ? " " + kind : "");
}

function setButtonBusy(button, busy, label = "Testing…") {
  if (!button) return;
  if (busy) {
    if (!button.dataset.idle) button.dataset.idle = button.innerHTML;
    button.disabled = true;
    button.innerHTML = '<span class="spinner" aria-hidden="true"></span>' + label;
  } else {
    button.disabled = false;
    if (button.dataset.idle) {
      button.innerHTML = button.dataset.idle;
      delete button.dataset.idle;
    }
  }
}

function currentTheme() {
  return document.documentElement.dataset.theme === "dark" ? "dark" : "light";
}

function updateThemeButton() {
  const button = $("themeBtn");
  if (!button) return;
  const next = currentTheme() === "light" ? "dark" : "light";
  button.setAttribute("aria-label", "Switch to " + next + " theme");
  button.title = "Switch to " + next + " theme";
}

function setTheme(theme) {
  document.documentElement.dataset.theme = theme;
  try { localStorage.setItem("querion-theme", theme); } catch (_) {}
  updateThemeButton();
}

function showBanner(message) {
  const node = $("banner");
  if (!message) { node.hidden = true; node.textContent = ""; return; }
  node.textContent = message;
  node.hidden = false;
}

async function load() {
  try {
    const data = await api("/api/state");
    state.revision = (data.store && data.store.revision) || "";
    state.contentHash = (data.store && data.store.content_hash) || "";
    state.store = data.store || {};
    state.daemon = data.daemon || { ok: false };
    state.profiles = data.profiles || [];

    const selectedExists = state.profiles.some((entry) => entry.profile.id === state.selectedId);
    if (!selectedExists) state.selectedId = state.profiles[0] ? state.profiles[0].profile.id : null;
    if (pendingSelectName) {
      const added = state.profiles.find((entry) => entry.profile.name === pendingSelectName);
      if (added) state.selectedId = added.profile.id;
      pendingSelectName = null;
    }
    state.pending = !!(state.revision && state.daemon.ok && state.daemon.store_revision && state.revision !== state.daemon.store_revision);
    render();
  } catch (err) {
    showBanner(err.message);
  }
}

function render() {
  const daemon = state.daemon || { ok: false };
  const store = state.store || {};
  const all = state.profiles.length;
  const ssm = state.profiles.filter((entry) => entry.profile.aws && entry.profile.aws.ssm_tunnel).length;
  const direct = all - ssm;

  $("navCount").textContent = all;
  $("allCount").textContent = all;
  $("ssmCount").textContent = ssm;
  $("directCount").textContent = direct;
  $("tabAllCount").textContent = all;
  $("tabSsmCount").textContent = ssm;
  $("tabDirectCount").textContent = direct;

  $("pageSubtitle").textContent = all + " configured profile" + (all === 1 ? "" : "s") + " · " + (daemon.ok ? "daemon online" : "daemon offline");
  let dotKind = daemon.ok ? "ok" : "warn";
  if (store.error) dotKind = "err";
  $("daemonDot").className = "status-dot " + dotKind;
  $("daemonText").textContent = daemon.ok ? "Daemon online" : "Daemon offline";
  $("storeText").textContent = "Store " + (store.state || "unknown");
  $("genText").textContent = daemon.ok ? "Generation " + daemon.generation : "Generation —";
  $("applyBtn").disabled = !state.pending;
  $("applyBtn").classList.toggle("primary", state.pending);

  showBanner(store.error || "");
  for (const tab of document.querySelectorAll(".tab")) {
    const active = tab.dataset.view === state.view;
    tab.classList.toggle("active", active);
    tab.setAttribute("aria-selected", active ? "true" : "false");
  }
  for (const item of document.querySelectorAll(".collection")) {
    item.classList.toggle("active", item.dataset.view === state.view);
  }
  renderGrid();
}

function viewMatches(entry) {
  const tunnel = !!(entry.profile.aws && entry.profile.aws.ssm_tunnel);
  if (state.view === "ssm") return tunnel;
  if (state.view === "direct") return !tunnel;
  return true;
}

function queryMatches(entry) {
  if (!state.filter) return true;
  const p = entry.profile;
  const c = p.connection || {};
  return [p.name, c.database, c.host, c.user, p.id].filter(Boolean).join(" ").toLowerCase().includes(state.filter);
}

function sortProfiles(entries) {
  return [...entries].sort((a, b) => {
    const pa = a.profile;
    const pb = b.profile;
    if (state.sort === "database") return (pa.connection.database || "").localeCompare(pb.connection.database || "");
    if (state.sort === "tls") return (pa.connection.sslmode || "").localeCompare(pb.connection.sslmode || "");
    return (pa.name || "").localeCompare(pb.name || "");
  });
}

function renderGrid() {
  const grid = $("grid");
  grid.replaceChildren();
  openMenuId = null;
  const entries = sortProfiles(state.profiles.filter((entry) => viewMatches(entry) && queryMatches(entry)));
  grid.append(newCard());
  for (const entry of entries) grid.append(connectionCard(entry));
  const empty = $("gridEmpty");
  if (state.profiles.length === 0) {
    empty.textContent = "No connections yet. Use the new connection card to add your first profile.";
    empty.hidden = false;
  } else if (entries.length === 0) {
    empty.textContent = "No connections match this view or search.";
    empty.hidden = false;
  } else {
    empty.hidden = true;
  }
}

function newCard() {
  const card = el("button", "card new-card");
  card.type = "button";
  card.id = "newConnectionCard";
  const top = el("div", "card-head");
  const plus = el("span", "new-plus");
  plus.append(icon(icons.plus));
  const copy = el("div", "card-title-wrap");
  copy.append(el("h3", "", "New connection"));
  copy.append(el("p", "", "Add a PostgreSQL profile"));
  top.append(plus, copy);
  card.append(top);
  const features = el("div", "new-features");
  for (const label of ["Direct", "SSM", "Secrets"]) features.append(badge(label, "gray"));
  card.append(features);
  const hint = el("p", "new-hint");
  hint.append("Press ");
  const key = el("kbd", "", "a");
  hint.append(key, " to add");
  card.append(hint);
  card.addEventListener("click", () => openEditor(null));
  return card;
}

function connectionCard(entry) {
  const p = entry.profile;
  const c = p.connection || {};
  const card = el("article", "card");
  card.dataset.id = p.id;

  const open = el("button", "card-open");
  open.type = "button";
  open.setAttribute("aria-label", "Open " + p.name);
  open.addEventListener("click", () => openDetail(entry));
  card.append(open);

  const head = el("div", "card-head");
  const cardIcon = el("span", "card-icon");
  cardIcon.append(icon(icons.database));
  const titleWrap = el("div", "card-title-wrap");
  titleWrap.append(el("p", "card-title", p.name));
  titleWrap.append(el("p", "card-subtitle", [c.database || "—", c.host || ""].filter(Boolean).join(" · ")));
  head.append(cardIcon, titleWrap);
  card.append(head);

  const menuButton = el("button", "card-menu-button", "⋯");
  menuButton.type = "button";
  menuButton.setAttribute("aria-label", "Actions for " + p.name);
  menuButton.addEventListener("click", (event) => {
    event.stopPropagation();
    toggleMenu(card, p.id);
  });
  card.append(menuButton);

  const rows = el("div", "card-rows");
  rows.append(cardRow(icons.status, "Status", badge(p.allow_writes ? "writes" : "read-only", p.allow_writes ? "amber" : "green")));
  rows.append(cardRow(icons.lock, "TLS", badge(c.sslmode || "verify-full", verifies(c.sslmode) ? "green" : "amber")));
  rows.append(cardRow(icons.route, "Tunnel", el("span", "row-value", p.aws && p.aws.ssm_tunnel ? "SSM" : "Direct")));
  rows.append(cardRow(icons.rows, "Max rows", el("span", "row-value", String(p.max_rows || 1000))));
  card.append(rows);

  card.append(el("p", "card-foot", "ID " + (p.id ? p.id.slice(0, 14) : "legacy")));
  return card;
}

function cardRow(iconPaths, label, valueNode) {
  const row = el("div", "card-row");
  const labelNode = el("span", "row-label");
  labelNode.append(icon(iconPaths), el("span", "", label));
  row.append(labelNode);
  if (typeof valueNode === "string") row.append(el("span", "row-value", valueNode));
  else row.append(valueNode);
  return row;
}

function badge(text, kind) {
  return el("span", "badge " + kind, text);
}

function verifies(mode) {
  return mode === "verify-full" || mode === "verify-ca";
}

function toggleMenu(card, id) {
  document.querySelectorAll(".card-menu").forEach((menu) => menu.remove());
  if (openMenuId === id) { openMenuId = null; return; }
  openMenuId = id;
  const menu = el("div", "card-menu");
  for (const [label, action, cls] of [["Edit", "edit", ""], ["Test", "test", ""], ["Remove", "delete", "remove"]]) {
    const button = el("button", cls, label);
    button.type = "button";
    button.addEventListener("click", (event) => {
      event.stopPropagation();
      menu.remove();
      openMenuId = null;
      if (action === "edit") openEditor(selectedEntryById(id));
      if (action === "test") testSaved(selectedEntryById(id));
      if (action === "delete") confirmDelete(selectedEntryById(id));
    });
    menu.append(button);
  }
  card.append(menu);
}

function selectedEntryById(id) {
  return state.profiles.find((entry) => entry.profile.id === id) || null;
}

function openDetail(entry) {
  if (!entry) return;
  state.selectedId = entry.profile.id;
  const p = entry.profile;
  const c = p.connection || {};
  const cred = p.credentials || {};
  const userValue = (cred.provider || "inline") === "aws_secrets_manager" ? "from secret" : (c.user || "—");
  $("detailTitle").textContent = p.name;
  $("detailSubtitle").textContent = [c.engine || "postgres", c.database, formatHost(c)].filter(Boolean).join(" · ");
  const body = $("detailBody");
  body.replaceChildren();
  const grid = el("div", "detail-grid");
  grid.append(detailPanel("Connection", [
    ["Host", formatHost(c), true],
    ["Database", c.database || "—", true],
    ["User", userValue, true],
    ["SSL mode", c.sslmode || "verify-full", true],
    ["CA source", caLabel(c.sslrootcert), false],
    ["Client cert", c.sslcert || "—", true],
  ]));
  const credRows = [["Provider", providerLabel(cred.provider)]];
  if ((cred.provider || "inline") === "inline") {
    if (entry.has_inline_secret) credRows.push(["Secret", "Inline secret stored (redacted)"]);
    else if ((cred.password || "").startsWith("${")) credRows.push(["Environment", cred.password, true]);
    else credRows.push(["Secret", "Not configured"]);
  }
  if (cred.provider === "aws_secrets_manager") {
    credRows.push(["Secret ID", cred.secret_id || "—", true]);
    credRows.push(["AWS profile", cred.profile || "—"]);
    credRows.push(["AWS region", cred.region || "—"]);
    credRows.push(["Username field", cred.username_field || "username", true]);
    credRows.push(["Password field", cred.password_field || "password", true]);
    credRows.push(["Version stage", cred.version_stage || "AWSCURRENT"]);
  }
  if (cred.provider === "aws_iam") {
    credRows.push(["AWS profile", cred.profile || "—"]);
    credRows.push(["AWS region", cred.region || "—"]);
  }
  grid.append(detailPanel("Authentication", credRows));

  if (p.aws && p.aws.ssm_tunnel) {
    const t = p.aws.ssm_tunnel;
    const params = t.parameters || {};
    grid.append(detailPanel("SSM tunnel", [
      ["AWS profile", p.aws.profile || "—", true],
      ["AWS region", p.aws.region || "—"],
      ["Target", t.target || "—", true],
      ["Remote host", first(params.host) || "—", true],
      ["Remote port", first(params.portNumber) || "—", true],
      ["Local port", first(params.localPortNumber) || "ephemeral", true],
      ["Document", t.document_name || "—", true],
    ]));
  } else {
    grid.append(detailPanel("SSM tunnel", [["Tunnel", "Not configured"]]));
  }

  grid.append(detailPanel("Identity & policy", [
    ["ID", p.id || "—", true],
    ["Max rows", String(p.max_rows || 1000)],
    ["Writes", p.allow_writes ? "allowed" : "read-only"],
    ["TLS validation", verifies(c.sslmode) ? "on" : "off"],
  ]));
  body.append(grid);

  setTestStatus($("detailTestStatus"), "", "");
  $("detailEditBtn").onclick = () => { $("detail").close(); openEditor(entry); };
  $("detailTestBtn").onclick = () => testSaved(entry, $("detailTestBtn"), $("detailTestStatus"));
  $("detailDeleteBtn").onclick = () => { $("detail").close(); confirmDelete(entry); };
  $("detail").showModal();
}

function detailPanel(title, rows) {
  const panel = el("section", "detail-panel");
  panel.append(el("h3", "", title));
  for (const [label, value, mono] of rows) {
    const row = el("div", "property");
    row.append(el("span", "property-label", label));
    const val = el("span", "property-value" + (mono ? " mono" : ""), value || "—");
    row.append(val);
    panel.append(row);
  }
  return panel;
}

function formatHost(conn) {
  if (!conn) return "";
  return (conn.host || "127.0.0.1") + ":" + (conn.port || 5432);
}

function caLabel(value) {
  switch ((value || "").toLowerCase()) {
    case "aws-rds":
    case "aws-rds-global": return "AWS RDS (embedded)";
    case "":
    case "system": return "System roots";
    default: return "Custom file";
  }
}

function providerLabel(value) {
  switch (value) {
    case "aws_secrets_manager": return "AWS Secrets Manager";
    case "aws_iam": return "AWS IAM";
    default: return "Inline / environment";
  }
}

function first(value) {
  if (Array.isArray(value)) return value[0] || "";
  return value == null ? "" : String(value);
}

function toggleVisibility() {
  const provider = $("provider").value;
  const inline = provider === "inline";
  $("userRow").hidden = provider === "aws_secrets_manager";
  if (provider === "aws_iam") {
    $("userHelp").textContent = "IAM database user.";
  } else {
    $("userHelp").textContent = "Database user.";
  }
  $("user").placeholder = "";
  $("envRow").hidden = !inline;
  $("passwordRow").hidden = !inline;
  $("secretRow").hidden = provider !== "aws_secrets_manager";
  $("userFieldRow").hidden = provider !== "aws_secrets_manager";
  $("passwordFieldRow").hidden = provider !== "aws_secrets_manager";
  $("versionStageRow").hidden = provider !== "aws_secrets_manager";
  $("credProfileRow").hidden = provider !== "aws_secrets_manager" && provider !== "aws_iam";
  $("credRegionRow").hidden = provider !== "aws_secrets_manager" && provider !== "aws_iam";
  $("caPathRow").hidden = $("ssl_ca").value !== "custom";
  $("tunnelFields").hidden = !$("use_tunnel").checked;
}

function clearErrors() {
  for (const id of ["name", "database", "ca_path", "secret_id", "target", "remote_host", "aws_profile"]) {
    $(id).removeAttribute("aria-invalid");
    $(id + "-error").textContent = "";
  }
  const summary = $("formError");
  summary.hidden = true;
  summary.textContent = "";
}

function fieldError(id, message) {
  $(id).setAttribute("aria-invalid", "true");
  $(id + "-error").textContent = message;
}

function validateForm() {
  clearErrors();
  let firstInvalid = null;
  const invalid = (id, message) => {
    fieldError(id, message);
    if (!firstInvalid) firstInvalid = $(id);
  };
  if (!$("name").value.trim()) invalid("name", "Name is required.");
  if (!$("database").value.trim()) invalid("database", "Database is required.");
  if ($("ssl_ca").value === "custom" && !$("ca_path").value.trim()) invalid("ca_path", "CA bundle path is required.");
  if ($("provider").value === "aws_secrets_manager" && !$("secret_id").value.trim()) invalid("secret_id", "Secret ID is required.");
  if ($("use_tunnel").checked) {
    if (!$("aws_profile").value.trim()) invalid("aws_profile", "AWS profile is required.");
    if (!$("target").value.trim()) invalid("target", "SSM target is required.");
    if (!$("remote_host").value.trim()) invalid("remote_host", "Remote host is required.");
  }
  if (firstInvalid) {
    const summary = $("formError");
    summary.textContent = "Fix the highlighted fields before saving.";
    summary.hidden = false;
    firstInvalid.focus();
    return false;
  }
  return true;
}

function readForm() {
  const p = {
    name: $("name").value.trim(),
    connection: {
      engine: $("engine").value.trim() || "postgres",
      host: $("host").value.trim() || "127.0.0.1",
      port: Number($("port").value) || 0,
      database: $("database").value.trim(),
      user: $("user").value.trim(),
      sslmode: $("sslmode").value,
      sslcert: $("sslcert").value.trim(),
      sslkey: $("sslkey").value.trim(),
      allow_insecure_tunnel_tls: $("insecure_tls").checked,
    },
    credentials: { provider: $("provider").value },
    allow_writes: $("allow_writes").checked,
    max_rows: Number($("max_rows").value) || 1000,
  };
  if (editing) p.id = editing;

  const ca = $("ssl_ca").value;
  if (ca === "aws-rds") p.connection.sslrootcert = "aws-rds";
  else if (ca === "system") p.connection.sslrootcert = "system";
  else p.connection.sslrootcert = $("ca_path").value.trim();

  if (p.credentials.provider === "inline") {
    if ($("password").value) p.credentials.password = $("password").value;
    else if ($("env_ref").value.trim()) {
      let env = $("env_ref").value.trim();
      if (!env.includes("${")) env = "${" + env + "}";
      p.credentials.password = env;
    }
  } else {
    p.credentials.profile = $("cred_profile").value.trim();
    p.credentials.region = $("cred_region").value.trim();
    if (p.credentials.provider === "aws_secrets_manager") {
      p.credentials.secret_id = $("secret_id").value.trim();
      p.credentials.username_field = $("username_field").value.trim() || "username";
      p.credentials.password_field = $("password_field").value.trim() || "password";
      p.credentials.version_stage = $("version_stage").value.trim() || "AWSCURRENT";
    }
  }
  if (p.credentials.provider === "aws_secrets_manager") p.connection.user = "";

  if ($("use_tunnel").checked) {
    const parameters = {
      host: [$("remote_host").value.trim()],
      portNumber: [$("remote_port").value.trim() || "5432"],
    };
    if ($("local_port").value.trim()) parameters.localPortNumber = [$("local_port").value.trim()];
    p.aws = {
      profile: $("aws_profile").value.trim(),
      region: $("aws_region").value.trim(),
      ssm_tunnel: {
        target: $("target").value.trim(),
        document_name: $("ssm_document").value.trim() || "AWS-StartPortForwardingSessionToRemoteHost",
        parameters,
      },
    };
  }
  return p;
}

function openEditor(entry) {
  if ($("detail").open) $("detail").close();
  const p = entry ? entry.profile : null;
  editing = p ? p.id : null;
  $("editorForm").reset();
  clearErrors();
  setTestStatus($("testStatus"), "", "");
  $("editorEyebrow").textContent = p ? "Editing connection" : "New connection";
  $("editorTitle").textContent = p ? p.name : "Add a connection";
  $("password").placeholder = "Leave blank to keep an existing secret";

  if (p) {
    const conn = p.connection || {};
    const cred = p.credentials || {};
    $("name").value = p.name || "";
    $("engine").value = conn.engine || "postgres";
    $("host").value = conn.host || "127.0.0.1";
    $("port").value = conn.port || 5432;
    $("database").value = conn.database || "";
    $("user").value = conn.user || "";
    $("sslmode").value = conn.sslmode || "verify-full";
    $("sslcert").value = conn.sslcert || "";
    $("sslkey").value = conn.sslkey || "";
    $("allow_writes").checked = !!p.allow_writes;
    $("max_rows").value = p.max_rows || 1000;

    const ca = (conn.sslrootcert || "").toLowerCase();
    if (ca === "aws-rds" || ca === "aws-rds-global") $("ssl_ca").value = "aws-rds";
    else if (!ca || ca === "system") $("ssl_ca").value = (p.aws && p.aws.ssm_tunnel) ? "aws-rds" : "system";
    else { $("ssl_ca").value = "custom"; $("ca_path").value = conn.sslrootcert; }

    $("provider").value = cred.provider || "inline";
    if (cred.provider === "aws_secrets_manager" || cred.provider === "aws_iam") {
      $("cred_profile").value = cred.profile || "";
      $("cred_region").value = cred.region || "";
    }
    if (cred.provider === "aws_secrets_manager") {
      $("secret_id").value = cred.secret_id || "";
      $("username_field").value = cred.username_field || "username";
      $("password_field").value = cred.password_field || "password";
      $("version_stage").value = cred.version_stage || "AWSCURRENT";
    }
    if (cred.provider === "inline") {
      if ((cred.password || "").startsWith("${")) $("env_ref").value = cred.password;
      else if (cred.password) $("password").value = cred.password;
    }
    if (entry.has_inline_secret) $("password").placeholder = "Stored secret — leave blank to keep";

    const tunnel = p.aws && p.aws.ssm_tunnel;
    if (tunnel) {
      $("use_tunnel").checked = true;
      $("aws_profile").value = (p.aws && p.aws.profile) || "";
      $("aws_region").value = (p.aws && p.aws.region) || "";
      $("target").value = tunnel.target || "";
      $("ssm_document").value = tunnel.document_name || "AWS-StartPortForwardingSessionToRemoteHost";
      const params = tunnel.parameters || {};
      $("remote_host").value = first(params.host);
      $("remote_port").value = first(params.portNumber) || 5432;
      $("local_port").value = first(params.localPortNumber);
      $("insecure_tls").checked = !!conn.allow_insecure_tunnel_tls;
    }
  }

  toggleVisibility();
  $("editor").showModal();
  setTimeout(() => $("name").focus(), 0);
}

async function testProfile(profile) {
  return api("/api/test", { method: "POST", body: JSON.stringify({ profile }) });
}

async function save(event) {
  event.preventDefault();
  if (!validateForm()) return;
  $("saveBtn").disabled = true;
  try {
    const p = readForm();
    if ($("test_before_save").checked) {
      setTestStatus($("testStatus"), "Testing before save…", "");
      showToast("Testing before save…", false, true);
      const result = await testProfile(p);
      if (!result.ok) {
        setTestStatus($("testStatus"), result.error || "Connection test failed.", "err");
        showToast(result.error || "Connection test failed.", true);
        const summary = $("formError");
        summary.textContent = result.error || "Connection test failed.";
        summary.hidden = false;
        return;
      }
      setTestStatus($("testStatus"), "Test passed in " + result.latency_ms + "ms.", "ok");
      showToast("Test passed; saving…", false, true);
    } else {
      setTestStatus($("testStatus"), "", "");
    }
    const body = { expected_revision: state.revision, profile: p };
    let result;
    if (editing) {
      body.profile_id = editing;
      result = await api("/api/connections/update", { method: "POST", body: JSON.stringify(body) });
    } else {
      result = await api("/api/connections", { method: "POST", body: JSON.stringify(body) });
      pendingSelectName = p.name;
    }
    $("editor").close();
    if (result.applied) showToast("Saved and applied generation " + result.generation + ".");
    else if (result.apply_error) showToast("Saved, but apply failed: " + result.apply_error, true);
    else showToast("Saved. The daemon is offline; changes apply when it starts.");
    await load();
  } catch (err) {
    const summary = $("formError");
    summary.textContent = err.message;
    summary.hidden = false;
    showToast(err.message, true);
    if (err.status === 409) await load();
  } finally {
    $("saveBtn").disabled = false;
  }
}

async function testCurrent() {
  if (!validateForm()) return;
  const button = $("testBtn");
  const status = $("testStatus");
  setButtonBusy(button, true);
  setTestStatus(status, "Connecting…", "");
  showToast("Testing connection…", false, true);
  try {
    const result = await testProfile(readForm());
    if (result.ok) {
      setTestStatus(status, "Connected in " + result.latency_ms + "ms.", "ok");
      showToast("Connection validated in " + result.latency_ms + "ms.");
    } else {
      setTestStatus(status, result.error || "Connection test failed.", "err");
      const summary = $("formError");
      summary.textContent = result.error || "Connection test failed.";
      summary.hidden = false;
    }
  } catch (err) {
    setTestStatus(status, err.message, "err");
    const summary = $("formError");
    summary.textContent = err.message;
    summary.hidden = false;
  } finally {
    setButtonBusy(button, false);
  }
}

function confirmDelete(entry) {
  if (!entry) return;
  pendingDelete = entry;
  $("confirmText").textContent = "Remove " + entry.profile.name + "? This cannot be undone.";
  $("confirm").showModal();
}

async function removeConfirmed() {
  if (!pendingDelete) return;
  $("confirmYes").disabled = true;
  try {
    const result = await api("/api/connections/delete", {
      method: "POST",
      body: JSON.stringify({ expected_revision: state.revision, profile_id: pendingDelete.profile.id }),
    });
    $("confirm").close();
    state.selectedId = null;
    pendingDelete = null;
    showToast(result.applied ? "Removed and applied." : "Removed; daemon apply failed.", !result.applied && !!result.apply_error);
    await load();
  } catch (err) {
    showToast(err.message, true);
    if (err.status === 409) await load();
  } finally {
    $("confirmYes").disabled = false;
  }
}

async function testSaved(entry, button, statusEl) {
  if (!entry) return;
  setButtonBusy(button, true);
  setTestStatus(statusEl, "Connecting…", "");
  showToast("Testing " + entry.profile.name + "…", false, true);
  try {
    const result = await api("/api/test", { method: "POST", body: JSON.stringify({ profile_id: entry.profile.id }) });
    if (result.ok) {
      setTestStatus(statusEl, "Connected in " + result.latency_ms + "ms.", "ok");
      showToast("Validated " + entry.profile.name + " in " + result.latency_ms + "ms.");
    } else {
      setTestStatus(statusEl, result.error || "Connection test failed.", "err");
      showToast(result.error || "Connection test failed.", true);
    }
  } catch (err) {
    setTestStatus(statusEl, err.message, "err");
    showToast(err.message, true);
  } finally {
    setButtonBusy(button, false);
  }
}

async function applyPending() {
  if (!state.revision) return;
  $("applyBtn").disabled = true;
  try {
    const result = await api("/api/apply", {
      method: "POST",
      body: JSON.stringify({ revision: state.revision, content_hash: state.contentHash }),
    });
    showToast("Applied generation " + result.generation + ".");
    await load();
  } catch (err) {
    showToast(err.message, true);
  }
}

function setView(view) {
  state.view = view;
  render();
}

$("filter").addEventListener("input", (event) => {
  state.filter = event.target.value.trim().toLowerCase();
  renderGrid();
});

for (const tab of document.querySelectorAll(".tab")) {
  tab.addEventListener("click", () => setView(tab.dataset.view));
}
for (const item of document.querySelectorAll(".collection")) {
  item.addEventListener("click", () => setView(item.dataset.view));
}
$("navConnections").addEventListener("click", () => setView("all"));
$("navAdd").addEventListener("click", () => openEditor(null));
$("clearView").addEventListener("click", () => setView("all"));
$("sortSelect").addEventListener("change", (event) => {
  state.sort = event.target.value;
  renderGrid();
});

$("addBtn").addEventListener("click", () => openEditor(null));
$("refreshBtn").addEventListener("click", load);
$("refreshBtnTop").addEventListener("click", load);
$("applyBtn").addEventListener("click", applyPending);
$("detailClose").addEventListener("click", () => $("detail").close());
$("detailCloseFoot").addEventListener("click", () => $("detail").close());
$("closeEditor").addEventListener("click", () => $("editor").close());
$("cancelBtn").addEventListener("click", () => $("editor").close());
$("testBtn").addEventListener("click", testCurrent);
$("editorForm").addEventListener("submit", save);
$("confirmNo").addEventListener("click", () => { pendingDelete = null; $("confirm").close(); });
$("confirmYes").addEventListener("click", removeConfirmed);
$("provider").addEventListener("change", toggleVisibility);
$("ssl_ca").addEventListener("change", toggleVisibility);
$("use_tunnel").addEventListener("change", toggleVisibility);

for (const id of ["name", "database", "ca_path", "secret_id", "target", "remote_host", "aws_profile"]) {
  $(id).addEventListener("blur", () => {
    if (!$(id).value.trim() && $(id).getAttribute("aria-invalid") === "true") validateForm();
  });
}

document.addEventListener("click", () => {
  document.querySelectorAll(".card-menu").forEach((menu) => menu.remove());
  openMenuId = null;
});

document.addEventListener("keydown", (event) => {
  if (event.metaKey || event.ctrlKey || event.altKey) return;
  if ($("editor").open || $("detail").open || $("confirm").open) {
    if (event.key === "Escape") {
      if ($("editor").open) $("editor").close();
      else if ($("detail").open) $("detail").close();
    }
    return;
  }
  const tag = event.target.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;

  if (event.key === "/") {
    event.preventDefault();
    $("filter").focus();
  } else if (event.key === "a") {
    event.preventDefault();
    openEditor(null);
  } else if (event.key === "r") {
    event.preventDefault();
    load();
  } else if (event.key === "e") {
    event.preventDefault();
    const entry = selectedEntryById(state.selectedId);
    if (entry) openEditor(entry);
  }
});

$("themeBtn").addEventListener("click", () => setTheme(currentTheme() === "light" ? "dark" : "light"));
window.addEventListener("DOMContentLoaded", () => {
  updateThemeButton();
  load();
});
