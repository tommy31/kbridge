"use strict";

// The page reads /api/overview and never changes the cluster. Text from the cluster is only ever set as text, never as HTML.

const REFRESH_MS = 15000;
const STATES = [["", "All"], ["synced", "In sync"], ["drifted", "Drifted"], ["failing", "Failing"], ["pending", "Pending"], ["deleting", "Deleting"]];
const LABELS = Object.fromEntries(STATES);
const NOTES = { different: "differs", unobserved: "not reported by the API", unmanaged: "not declared" };

const $ = (id) => document.getElementById(id);
const filter = { state: "", provider: "", kind: "", namespace: "", search: "" };
let data = null;
let loading = false;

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
    showProblems(data.errors);
    render();
  } catch (err) {
    // The last reading stays on screen, with its age.
    showProblems([err.message]);
    if (!data) $("empty").textContent = "The cluster could not be read.";
  } finally {
    loading = false;
    $("refresh").disabled = false;
    showAge();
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
  const text = [r.name, r.externalName, r.message, r.reason, r.providerConfig].join("\n").toLowerCase();
  return (ignoreState || !filter.state || r.state === filter.state)
    && (!filter.provider || r.provider === filter.provider)
    && (!filter.kind || r.kind === filter.kind)
    && (!filter.namespace || r.namespace === filter.namespace)
    && text.includes(filter.search);
}

function render() {
  for (const [key, label] of [["provider", "providers"], ["kind", "kinds"], ["namespace", "namespaces"]]) renderSelect(key, label);
  renderCounters();
  renderRows();
  $("configs").replaceChildren(...data.providerConfigs.map(config));
  if (data.providerConfigs.length === 0) $("configs").append(el("p", { class: "muted" }, "No ProviderConfig in this cluster."));
}

function renderSelect(key, label) {
  const values = [...new Set(data.resources.map((r) => r[key]))].sort();
  // A filter whose last resource disappeared would hide everything without a way to see why.
  if (!values.includes(filter[key])) filter[key] = "";
  // Rebuilding the options closes an open list, so an unchanged one stays as it is.
  if ($(key).dataset.values === JSON.stringify(values)) { $(key).value = filter[key]; return; }
  $(key).dataset.values = JSON.stringify(values);
  const options = [el("option", { value: "" }, "All " + label), ...values.map((v) => el("option", { value: v }, v))];
  $(key).replaceChildren(...options);
  $(key).value = filter[key];
}

function renderCounters() {
  const focused = document.activeElement && document.activeElement.dataset.state;
  const visible = data.resources.filter((r) => matches(r, true));
  $("counters").replaceChildren(...STATES.map(([state, label]) => {
    const count = visible.filter((r) => !state || r.state === state).length;
    const name = el("span", { class: state ? "state " + state : "" }, label);
    return el("button", {
      type: "button", class: "counter", "data-state": state || "all", "aria-pressed": String(filter.state === state),
      onclick: () => { filter.state = filter.state === state ? "" : state; renderCounters(); renderRows(); },
    }, el("b", null, String(count)), name);
  }));
  if (focused) document.querySelector(`[data-state="${focused}"]`).focus();
}

function renderRows() {
  const focused = document.activeElement && document.activeElement.dataset.key;
  const visible = data.resources.filter((r) => matches(r, false));
  $("shown").textContent = visible.length === data.resources.length ? String(visible.length) : visible.length + " of " + data.resources.length;
  $("rows").replaceChildren(...visible.map(row));
  $("empty").hidden = visible.length > 0;
  $("empty").textContent = data.resources.length === 0 ? "kbridge manages no resource in this cluster." : "No resource matches the filters.";
  if (focused) {
    const again = [...document.querySelectorAll("[data-key]")].find((n) => n.dataset.key === focused);
    if (again) again.focus();
  }
}

function row(r) {
  const key = [r.group, r.kind, r.namespace, r.name].join("/");
  const why = r.state === "synced" && r.reason === "Synced" ? "" : [r.reason, r.message].filter(Boolean).join(": ");
  return el("tr", { onclick: () => open(r) },
    el("td", null, el("span", { class: "state " + r.state }, LABELS[r.state])),
    el("td", null, el("button", { type: "button", class: "name", "data-key": key }, r.name), why ? el("span", { class: "why" }, why) : ""),
    el("td", null, r.kind, el("span", { class: "why" }, r.provider)),
    el("td", null, r.namespace),
    el("td", { class: "mono" }, r.externalName || "-"),
    el("td", null, r.providerConfig),
    el("td", null, ago(r.lastSync)));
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
  return el("article", { class: "config" }, el("h3", { class: "mono" }, c.name), terms([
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

for (const key of ["provider", "kind", "namespace"]) {
  $(key).addEventListener("change", (e) => { filter[key] = e.target.value; renderCounters(); renderRows(); });
}
$("search").addEventListener("input", (e) => {
  filter.search = e.target.value.trim().toLowerCase();
  if (data) { renderCounters(); renderRows(); }
});
$("refresh").addEventListener("click", load);
$("close").addEventListener("click", () => $("detail").close());
$("detail").addEventListener("click", (e) => { if (e.target === $("detail")) $("detail").close(); });

// A hidden tab does not read the cluster; it catches up as soon as it is shown again.
setInterval(() => { showAge(); if (!document.hidden) load(); }, REFRESH_MS);
document.addEventListener("visibilitychange", () => { if (!document.hidden) load(); });
load();
