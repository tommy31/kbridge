"use strict";

// The page reads /api/overview and never changes the cluster. Text from the cluster is only ever set as text, never as HTML.

const REFRESH_MS = 15000;
const STATES = [["", "All"], ["synced", "In sync"], ["drifted", "Drifted"], ["failing", "Failing"], ["pending", "Pending"], ["deleting", "Deleting"]];
const LABELS = Object.fromEntries(STATES);
const LEVELS = [["category", (r) => r.category], ["provider", (r) => r.provider], ["namespace", (r) => r.namespace], ["kind", (r) => r.kind + "." + r.group]];
const NOTES = { different: "differs", unobserved: "not reported by the API", unmanaged: "not declared" };

// What each policy means, shown when the pointer rests on it.
const POLICIES = {
  Reapply: "A change made outside is reverted", Alert: "A change made outside is reported, not reverted", Ignore: "A change made outside is left alone, without a report",
  Follow: "A change made outside is copied here; nothing is sent to the provider",
  Orphan: "Deleting the resource leaves the external object in place", Delete: "Deleting the resource deletes the external object",
};

const $ = (id) => document.getElementById(id);
const filter = { state: "", category: "", provider: "", kind: "", namespace: "", search: "" };
let data = null;
let loading = false;

// The view and the drawers opened or closed by hand survive a reload. A browser that refuses storage only forgets them.
const saved = (() => { try { return JSON.parse(localStorage.getItem("kbridge")) || {}; } catch { return {}; } })();
const drawers = new Map(Object.entries(saved.drawers || {}));
let view = saved.view === "list" ? "list" : "drawers";
// A search or a state opens every drawer that matches; what is closed meanwhile is only for that search.
const closedInSearch = new Set();

function save() {
  try {
    localStorage.setItem("kbridge", JSON.stringify({ view, mapAll: chart.all, mapFlow: chart.flow, mapFolded: [...chart.folded], drawers: Object.fromEntries(drawers) }));
  } catch { /* Nothing to do without storage. */ }
}

// el builds an element: attributes, then children given as nodes or strings.
function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs || {})) {
    if (name === "onclick") node.addEventListener("click", value);
    else node.setAttribute(name, value);
  }
  node.append(...children.filter((c) => c !== null && c !== undefined && c !== ""));
  return node;
}

// logo shows the first letter of a provider until its logo is loaded, and keeps it when there is none.
const logos = new Map();

function logo(provider) {
  const node = el("span", { class: "logo", "aria-hidden": "true" });
  const letter = () => node.replaceChildren(provider.slice(0, 1).toUpperCase());
  if (!data.logoSource || logos.get(provider) === "missing") { letter(); return node; }
  const image = el("img", { alt: "", src: data.logoSource + encodeURIComponent(provider) + ".svg" });
  image.addEventListener("load", () => { logos.set(provider, "loaded"); node.replaceChildren(image); });
  image.addEventListener("error", () => { logos.set(provider, "missing"); letter(); });
  // Every refresh draws the page again: a logo seen before goes in at once, so that it does not blink.
  if (logos.get(provider) === "loaded") node.append(image); else letter();
  return node;
}

// categoryOf returns what a provider is used for. The server lists every category, in the order of the page.
function categoryOf(provider) {
  const found = data && data.categories.find((c) => c.providers.includes(provider));
  return found ? found.name : "Other";
}

function categoryRank(name) { return data ? data.categories.findIndex((c) => c.name === name) : -1; }

function ago(iso) {
  const seconds = Math.max(0, (Date.now() - Date.parse(iso)) / 1000);
  if (Number.isNaN(seconds)) return "never";
  for (const [unit, size] of [["d", 86400], ["h", 3600], ["min", 60]]) {
    if (seconds >= size) return Math.floor(seconds / size) + " " + unit + " ago";
  }
  return "just now";
}

async function fetchJSON(url) {
  const response = await fetch(url, { headers: { Accept: "application/json" } });
  const type = response.headers.get("Content-Type") || "";
  if (!type.includes("json")) throw new Error("Unexpected answer (HTTP " + response.status + "). Reload the page: your session may have expired.");
  const body = await response.json();
  if (!response.ok) throw new Error(body.error || "HTTP " + response.status);
  return body;
}

async function load() {
  if (loading) return;
  loading = true;
  $("refresh").disabled = true;
  try {
    data = await fetchJSON("api/overview");
    for (const r of [...data.resources, ...data.providerConfigs]) r.category = categoryOf(r.provider);
    showProblems(data.errors);
    render();
    showPage();
    if (!$("page-map").hidden) await loadMap();
  } catch (err) {
    // The last reading stays on screen, with its age.
    showProblems([err.message]);
    if (!data) $("headline-count").textContent = $("empty").textContent = "The cluster could not be read.";
  } finally {
    loading = false;
    $("refresh").disabled = false;
    showAge();
  }
}

// showPage follows the address: the map has a tab only when the server offers it.
function showPage() {
  const onMap = Boolean(data && data.map) && /^#map(\/|$)/.test(location.hash);
  $("tabs").hidden = !(data && data.map);
  $("page-map").hidden = !onMap;
  $("page-resources").hidden = onMap;
  document.body.classList.toggle("on-map", onMap);
  if (onMap) setView(location.hash);
  const back = $("map-back");
  back.hidden = !onMap || !zoomed();
  for (const link of $("tabs").children) {
    if (link === back) continue;
    if ((link.hash === "#map") === onMap) link.setAttribute("aria-current", "page"); else link.removeAttribute("aria-current");
  }
}

function showAge() {
  $("updated").textContent = data ? "Read " + ago(data.generatedAt) : "";
}

function showProblems(messages) {
  $("problems").hidden = messages.length === 0;
  $("problems").replaceChildren(...messages.map((m) => el("p", null, m)));
}

function matches(r, ignoreState) {
  const text = [r.name, r.externalName, r.message, r.reason, r.providerConfig, r.driftPolicy, r.deletionPolicy].join("\n").toLowerCase();
  return (ignoreState || !filter.state || r.state === filter.state)
    && (!filter.category || r.category === filter.category)
    && (!filter.provider || r.provider === filter.provider)
    && (!filter.kind || r.kind === filter.kind)
    && (!filter.namespace || r.namespace === filter.namespace)
    && text.includes(filter.search);
}

function render() {
  for (const [key, label] of [["category", "categories"], ["provider", "providers"], ["kind", "kinds"], ["namespace", "namespaces"]]) renderSelect(key, label);
  renderHeadline();
  renderCounters();
  renderRows();
  const configs = data.categories.map((c) => [c.name, data.providerConfigs.filter((p) => p.category === c.name)]).filter(([, list]) => list.length > 0);
  $("configs").replaceChildren(...configs.map(([name, list]) => el("section", null, el("h3", { class: "category" }, name), el("div", { class: "configs" }, ...list.map(config)))));
  if (configs.length === 0) $("configs").append(el("p", { class: "muted" }, "No ProviderConfig in this cluster."));
}

function plural(count, name) {
  return count + " " + name + (count === 1 ? "" : "s");
}

// renderHeadline sums up the whole cluster, whatever the filters.
function renderHeadline() {
  const all = data.resources;
  const count = (...states) => all.filter((r) => states.includes(r.state)).length;
  const attention = count("drifted", "failing"), moving = count("pending", "deleting");
  let state = "All in sync.";
  if (data.errors.length > 0) state = "Some could not be read.";
  else if (attention > 0) state = attention + (attention === 1 ? " needs" : " need") + " attention.";
  else if (moving > 0) state = moving + " in progress.";
  else if (all.length === 0) state = "";
  $("headline-count").textContent = plural(all.length, "resource") + ".";
  $("headline-state").textContent = state;
  $("scope").textContent = [["provider", "provider"], ["namespace", "namespace"], ["kind", "kind"]]
    .map(([key, name]) => plural(new Set(all.map((r) => r[key])).size, name)).join(" · ");
}

function renderViews() {
  for (const button of $("views").children) button.setAttribute("aria-pressed", String(button.dataset.view === view));
}

function renderSelect(key, label) {
  const values = [...new Set(data.resources.map((r) => r[key]))].sort(key === "category" ? byCategory : undefined);
  // A filter whose last resource disappeared would hide everything without a way to see why.
  if (!values.includes(filter[key])) filter[key] = "";
  // Rebuilding the options closes an open list, so an unchanged one stays as it is.
  if ($(key).dataset.values === JSON.stringify(values)) { $(key).value = filter[key]; return; }
  $(key).dataset.values = JSON.stringify(values);
  const options = [el("option", { value: "" }, "All " + label), ...values.map((v) => el("option", { value: v }, v))];
  $(key).replaceChildren(...options);
  $(key).value = filter[key];
}

const byCategory = (a, b) => categoryRank(a) - categoryRank(b);

function renderCounters() {
  const focused = document.activeElement && document.activeElement.dataset.state;
  const visible = data.resources.filter((r) => matches(r, true));
  $("counters").replaceChildren(...STATES.map(([state, label]) => {
    const count = visible.filter((r) => !state || r.state === state).length;
    const name = el("span", { class: state ? "state " + state : "" }, label);
    return el("button", {
      type: "button", class: "counter", "data-state": state || "all", "aria-pressed": String(filter.state === state),
      onclick: () => { filter.state = filter.state === state ? "" : state; closedInSearch.clear(); renderCounters(); renderRows(); },
    }, el("b", null, String(count)), name);
  }));
  if (focused) document.querySelector(`[data-state="${focused}"]`).focus();
}

function renderRows() {
  const focused = document.activeElement && document.activeElement.dataset.key;
  const visible = data.resources.filter((r) => matches(r, false));
  $("shown").textContent = visible.length === data.resources.length ? String(visible.length) : visible.length + " of " + data.resources.length;
  const list = view === "list";
  $("resources").replaceChildren(...(visible.length === 0 ? [] : list ? [rows(visible, true)] : level(visible, 0, [])));
  $("empty").hidden = visible.length > 0;
  $("empty").textContent = data.resources.length === 0 ? "kbridge manages no resource in this cluster." : "No resource matches the filters.";
  if (focused) {
    const again = [...document.querySelectorAll("[data-key]")].find((n) => n.dataset.key === focused);
    if (again) again.focus();
  }
}

// level groups resources into the drawers of one level, down to the tables of the last one.
function level(resources, depth, path) {
  if (depth === LEVELS.length) return [rows(resources, false)];
  const [name, keyOf] = LEVELS[depth];
  const groups = new Map();
  for (const r of resources) groups.set(keyOf(r), [...(groups.get(keyOf(r)) || []), r]);
  return [...groups.keys()].sort(name === "category" ? byCategory : undefined).map((key) => drawer(name, groups.get(key), depth, [...path, key], groups.size === 1));
}

// drawer opens by itself when it has no sibling, because closing it would only cost a click.
function drawer(name, resources, depth, path, only) {
  const key = path.join("/");
  const searching = Boolean(filter.search || filter.state);
  const isOpen = searching ? !closedInSearch.has(key) : drawers.has(key) ? drawers.get(key) : only;
  const states = STATES.filter(([s]) => s && resources.some((r) => r.state === s))
    .map(([s, label]) => el("span", { class: "state " + s }, resources.filter((r) => r.state === s).length + " " + label.toLowerCase()));
  const head = el("summary", { "data-key": key }, name === "provider" ? logo(resources[0].provider) : "",
    el("span", { class: "drawer-name" }, resources[0][name]), el("span", { class: "muted drawer-level" }, name), el("span", { class: "drawer-states" }, ...states));
  const node = el("details", { class: "drawer", ...(isOpen ? { open: "" } : {}) }, head, el("div", { class: "drawer-body" }, ...level(resources, depth + 1, path)));
  // The click comes before the drawer moves, from the keyboard too.
  head.addEventListener("click", () => {
    if (!searching) { drawers.set(key, !node.open); save(); } else if (node.open) closedInSearch.add(key); else closedInSearch.delete(key);
  });
  return node;
}

// rows is the table of some resources; in a drawer, the kind and the namespace are already known.
function rows(resources, full) {
  const head = ["State", "Name", ...(full ? ["Kind", "Namespace"] : []), "Policies", "External name", "ProviderConfig", "Last sync"];
  return table("rows", head, resources.map((r) => row(r, full)));
}

function row(r, full) {
  const key = [r.group, r.kind, r.namespace, r.name].join("/");
  const why = r.state === "synced" && r.reason === "Synced" ? "" : [r.reason, r.message].filter(Boolean).join(": ");
  return el("tr", { onclick: () => open(r) },
    el("td", null, el("span", { class: "state " + r.state }, LABELS[r.state])),
    el("td", null, el("button", { type: "button", class: "name", "data-key": key }, r.name), why ? el("span", { class: "why" }, why) : ""),
    full ? el("td", null, r.kind, el("span", { class: "why" }, r.provider)) : "",
    full ? el("td", null, r.namespace) : "",
    el("td", null, policies(r)),
    el("td", { class: "mono" }, r.externalName || "-"),
    el("td", null, r.providerConfig),
    el("td", null, ago(r.lastSync)));
}

// policies shows what kbridge does with an external change, then with a deletion of the resource.
function policies(r) {
  const drift = r.driftPolicy
    ? el("span", { class: "policy " + r.driftPolicy.toLowerCase(), title: POLICIES[r.driftPolicy] || "" }, r.driftPolicy)
    : el("span", { class: "policy", title: "The resource sets no drift policy, so the provider's applies" }, "Default");
  const deletion = r.deletionPolicy || "Delete";
  return el("span", { class: "policies" }, drift, el("span", { class: "policy " + deletion.toLowerCase(), title: POLICIES[deletion] || "" }, deletion));
}

function terms(pairs) {
  return el("dl", null, ...pairs.filter(([, v]) => v).flatMap(([k, v]) => [el("dt", null, k), el("dd", null, v)]));
}

function config(c) {
  const used = data.resources.filter((r) => r.providerConfig === c.name).length;
  const d = c.discovered;
  let discovery = "Off";
  if (c.discoveryMode) {
    const state = d.status === "True" ? "synced" : d.status === "False" ? "failing" : "pending";
    discovery = el("span", null, el("span", { class: "state " + state }, c.discoveryMode), d.message ? el("span", { class: "why" }, d.message) : "");
  }
  return el("article", { class: "config" }, el("h4", { class: "mono" }, logo(c.provider), c.name), terms([
    ["Provider", c.provider], ["Endpoint", c.endpoint], ["Resources", String(used)],
    ["Namespaces", (c.namespaces || []).map((n) => (n === "*" ? "all" : n)).join(", ")], ["Discovery", discovery],
  ]));
}

let opened = 0;

async function open(r) {
  const request = ++opened;
  $("detail-title").textContent = r.name;
  $("detail-sub").textContent = r.kind + " in " + r.namespace;
  $("detail-body").replaceChildren(el("p", { class: "empty" }, "Loading…"));
  if (!$("detail").open) $("detail").showModal();
  let content;
  try {
    const query = new URLSearchParams({ group: r.group, kind: r.kind, namespace: r.namespace, name: r.name });
    content = detail(await fetchJSON("api/resource?" + query));
  } catch (err) {
    content = [el("p", { class: "problems" }, err.message)];
  }
  // Another resource may have been opened while this one was loading.
  if (request === opened) $("detail-body").replaceChildren(...content);
}

function detail(r) {
  return [
    el("p", null, el("span", { class: "state " + r.state }, LABELS[r.state])),
    terms([
      ["API group", r.group], ["ProviderConfig", r.providerConfig], ["External name", r.externalName],
      ["Drift policy", r.driftPolicy || "provider default"], ["Deletion policy", r.deletionPolicy], ["Discovered by", r.discoveredBy],
      ["Created", ago(r.created)], ["Last sync", ago(r.lastSync)],
    ]),
    el("h3", null, "Conditions"), conditions(r.conditions || []),
    el("h3", null, "Declared and observed fields"), fields(r.fields),
  ];
}

function table(cls, head, rows) {
  return el("div", { class: "table" }, el("table", { class: cls },
    el("thead", null, el("tr", null, ...head.map((h) => el("th", { scope: "col" }, h)))), el("tbody", null, ...rows)));
}

function conditions(list) {
  if (list.length === 0) return el("p", { class: "muted" }, "The controller has not reported on this resource yet.");
  return table("", ["Type", "Status", "Since"], list.map((c) => el("tr", null,
    el("td", null, c.type),
    el("td", null, c.status, el("span", { class: "why" }, [c.reason, c.message].filter(Boolean).join(": "))),
    el("td", null, ago(c.lastTransitionTime)))));
}

function fields(list) {
  if (list.length === 0) return el("p", { class: "muted" }, "No field.");
  const order = { different: 0, same: 1, unobserved: 1, unmanaged: 2 };
  const sorted = [...list].sort((a, b) => order[a.state] - order[b.state]);
  return table("fields", ["Field", "Declared", "Observed"], sorted.map((f) => el("tr", { class: f.state },
    el("td", { class: "mono" }, f.name, NOTES[f.state] ? el("span", { class: "note" }, NOTES[f.state]) : ""),
    el("td", null, value(f.declared)), el("td", null, value(f.observed)))));
}

function value(v) {
  if (v === undefined) return el("span", { class: "muted" }, "-");
  return el("pre", null, typeof v === "string" ? v || '""' : JSON.stringify(v, null, 2));
}

for (const key of ["category", "provider", "kind", "namespace"]) {
  $(key).addEventListener("change", (e) => { filter[key] = e.target.value; renderCounters(); renderRows(); });
}
$("search").addEventListener("input", (e) => {
  filter.search = e.target.value.trim().toLowerCase();
  closedInSearch.clear();
  if (data) { renderCounters(); renderRows(); }
});
for (const button of $("views").children) {
  button.addEventListener("click", () => { view = button.dataset.view; save(); renderViews(); if (data) renderRows(); });
}
renderViews();
startMap(saved.mapAll === true, saved.mapFlow !== false, Array.isArray(saved.mapFolded) ? saved.mapFolded : []);
window.addEventListener("hashchange", () => { showPage(); window.scrollTo(0, 0); if (!$("page-map").hidden) loadMap(); });
$("refresh").addEventListener("click", load);
$("close").addEventListener("click", () => $("detail").close());
$("detail").addEventListener("click", (e) => { if (e.target === $("detail")) $("detail").close(); });

// A hidden tab does not read the cluster; it catches up as soon as it is shown again.
setInterval(() => { showAge(); if (!document.hidden) load(); }, REFRESH_MS);
document.addEventListener("visibilitychange", () => { if (!document.hidden) load(); });
load();
