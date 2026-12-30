"use strict";

// The map tab: what runs where, what needs what, and what is broken. It is read from /api/map, only when "kbridge ui" runs
// with --map. app.js loads after this file and starts it.

const MAP_LABELS = { ok: "Operational", degraded: "Degraded", failing: "Failing", affected: "Impacted", interrupted: "Interrupted", idle: "Inactive", unknown: "Not monitored", drifted: "Drifted", unsynced: "Not synced", pending: "Pending", deleting: "Deleting" };
const KIND_LABELS = {
  Route: "Route", Entry: "Ingress class", Service: "External service", Device: "External device", Volume: "Volume",
  Storage: "Storage", VM: "Virtual machine", Machine: "Host", Provider: "ProviderConfig", Resource: "Managed resource", Group: "Managed resources",
};
const KIND_ORDER = ["Route", "Deployment", "StatefulSet", "DaemonSet", "Service", "Volume", "Storage", "Resource", "Group", "Provider", "Entry", "Node", "VM", "Machine", "Device"];
const WORKLOADS = ["Deployment", "StatefulSet", "DaemonSet"];
// An item survives the loss of one of these when it has another. The overview shows FRAMES by the frame around an item, not by a line.
const PLACES = ["runs on", "replica on", "hosted by"];
const FRAMES = ["runs on", "hosted by", "managed by"];
// More managed resources of one kind than this share a box.
const GROUP_OVER = 6;
// An incident names this many interrupted services, and folds the others.
const INTERRUPTIONS = 6;
const TITLES = { several: "Multiple hosts", nowhere: "Not scheduled", external: "External devices", storage: "Shared storage" };

const chart = { data: null, items: new Map(), needs: new Map(), usedBy: new Map(), groups: new Map(), selected: "", hovered: "", all: false, flow: true, folded: new Set(), stack: "", shown: new Set(), lines: [], error: "" };

async function loadMap() {
  try {
    setMap(await fetchJSON("api/map"));
    chart.error = "";
  } catch (err) {
    chart.error = "The map could not be read: " + err.message; // The last one stays on screen.
  }
  renderMap();
}

// setMap indexes a reading of the map.
function setMap(reading) {
  chart.data = reading;
  chart.items = new Map(reading.items.map((it) => [it.id, it]));
  chart.needs = new Map(reading.items.map((it) => [it.id, []]));
  chart.usedBy = new Map(reading.items.map((it) => [it.id, []]));
  for (const e of reading.edges) {
    chart.needs.get(e.from).push(e);
    chart.usedBy.get(e.to).push(e);
  }
  chart.hovered = "";
  setGroups();
}

// setGroups adds one item for all the managed resources of a kind and a ProviderConfig. Only the page knows these items.
function setGroups() {
  const groups = new Map();
  for (const it of chart.data.items) {
    if (it.kind !== "Resource") continue;
    const id = "Group/" + configOf(it) + "/" + it.detail;
    groups.set(id, [...(groups.get(id) || []), it]);
  }
  chart.groups = new Map([...groups].filter(([, list]) => list.length > GROUP_OVER));
  for (const [id, list] of chart.groups) {
    const states = list.map(mapState), synced = states.filter((state) => state === "ok").length;
    const edges = new Map(list.flatMap((it) => chart.needs.get(it.id)).map((e) => [e.to + " " + e.relation, { ...e, from: id }]));
    const places = [...new Set(list.flatMap((it) => it.places || []))];
    const state = ["affected", "unsynced", "drifted", "deleting", "pending"].find((name) => states.includes(name)) || "ok";
    chart.items.set(id, { id, kind: "Group", name: list[0].detail, detail: synced + "/" + list.length + " in sync", state, places, members: list });
    chart.needs.set(id, [...edges.values()]);
    chart.usedBy.set(id, []);
  }
}

// configOf returns the name of the ProviderConfig of a managed resource.
function configOf(it) {
  const edge = chart.needs.get(it.id).find((e) => e.relation === "managed by");
  return edge ? chart.items.get(edge.to).name : "";
}

// condense replaces the resources of a group by the group. The few that need attention stay next to it.
function condense(ids, except) {
  const out = new Set(ids);
  for (const [group, list] of chart.groups) {
    const present = list.filter((it) => out.has(it.id) && it.id !== except);
    if (present.length <= GROUP_OVER) continue;
    const attention = present.filter((it) => mapState(it) !== "ok");
    for (const it of present) {
      if (attention.length > GROUP_OVER || !attention.includes(it)) out.delete(it.id);
    }
    out.add(group);
  }
  return out;
}

const isBroken = (it) => it.state === "failing" || it.state === "degraded";
const isWorkload = (it) => WORKLOADS.includes(it.kind);

// mapState is what a box shows. A service is interrupted when a measure says so: its address does not answer. One that only depends
// on something broken is impacted.
function mapState(it) {
  const caused = (it.causes || []).length > 0;
  if (caused && (isDown(it) || (isWorkload(it) && !isBroken(it) && routesOf(it.id).some(isDown)))) return "interrupted";
  return !isBroken(it) && it.state !== "idle" && caused ? "affected" : it.state;
}

const isDown = (it) => Boolean(it.probe && it.probe.down);
const routesOf = (id) => chart.usedBy.get(id).filter((e) => e.relation === "served by").map((e) => chart.items.get(e.from)).filter((it) => it.kind === "Route");

// noteOf writes a state, with what interrupts a service, or whether an impacted one still answers.
function noteOf(it) {
  const state = mapState(it);
  if (state === "interrupted" && it.causes.length === 1) return "Interrupted by " + chart.items.get(it.causes[0]).name;
  if (state === "affected" && it.kind === "Route") return "Impacted, " + (it.probe && !it.probe.login ? "still answers" : "not measured");
  return MAP_LABELS[state];
}

// measure writes what a route answered.
function measure(it) {
  if (!it.probe) return "Not measured";
  return it.probe.login ? "The login answers, the application is not measured" : it.probe.answer + (it.probe.down ? "" : " in " + it.probe.millis + " ms");
}

const servedBy = (id) => chart.needs.get(id).filter((e) => e.relation === "served by").map((e) => e.to);

// interruptions lists the services that some incidents stop, as measured on their address or their pods, each with its addresses. An address stands for itself when what
// serves it still runs, for example behind a login that fails.
function interruptions(incidents) {
  const down = [...new Set(incidents.flatMap((i) => i.affected))].map((id) => chart.items.get(id)).filter((it) => ["interrupted", "failing"].includes(mapState(it)));
  const apps = down.filter(isWorkload), routes = down.filter((it) => it.kind === "Route");
  const alone = routes.filter((r) => !apps.some((a) => servedBy(r.id).includes(a.id)));
  return [...apps.map((it) => ({ it, routes: routes.filter((r) => servedBy(r.id).includes(it.id)) })), ...alone.map((it) => ({ it, routes: [] }))]
    .sort((a, b) => b.routes.length - a.routes.length || a.it.name.localeCompare(b.it.name));
}

function stateChip(state) {
  const colour = { ok: "synced", degraded: "drifted", affected: "drifted", failing: "failing", interrupted: "failing" }[state] || "deleting";
  return el("span", { class: "state " + colour }, MAP_LABELS[state] || state);
}

// isShown keeps the map readable: an address stands for the workload behind it, and what nothing else needs is left out
// unless it is broken.
function isShown(it) {
  if (it.kind === "VM") return !["ok", "idle"].includes(it.state) || !chart.usedBy.get(it.id).some((e) => chart.items.get(e.from).kind === "Node");
  if (["Volume", "Service"].includes(it.kind) || isWorkload(it)) {
    // The address of an interrupted workload already tells it.
    if (mapState(it) === "interrupted" && isWorkload(it) && !chart.usedBy.get(it.id).some((e) => e.relation === "served by")) return true;
    return chart.all || isBroken(it) || (it.kind !== "DaemonSet" && isWorkload(it) && chart.usedBy.get(it.id).some((e) => e.relation !== "served by"));
  }
  return true;
}

function renderMap() {
  const errors = [...(chart.error ? [chart.error] : []), ...(chart.data ? chart.data.errors || [] : [])];
  $("map-problems").hidden = errors.length === 0;
  $("map-problems").replaceChildren(...errors.map((m) => el("p", null, m)));
  if (!chart.data) {
    $("map-status").textContent = chart.error ? "Unavailable" : "Loading…";
    return;
  }
  renderStacks();
  if (zoomed()) chart.shown = condense(zoomItems(), chart.selected);
  else {
    const ids = chart.data.items.filter(isShown).map((it) => it.id);
    chart.shown = chart.all ? new Set(ids) : condense(ids);
  }
  renderMapHeadline(errors.length > 0);
  $("map-modes").hidden = zoomed();
  for (const button of $("map-modes").children) button.setAttribute("aria-pressed", String((button.dataset.mode === "all") === chart.all));
  const focused = document.activeElement && document.activeElement.dataset.item;
  const inPanel = $("map-panel").contains(document.activeElement);
  renderBoard();
  renderPanel();
  if (focused) focusItem(inPanel ? $("map-panel") : $("map-board"), focused);
  drawLines();
}

function focusItem(root, id) {
  const again = [...root.querySelectorAll("[data-item]")].find((n) => n.dataset.item === id);
  if (again) again.focus({ preventScroll: true });
}

// scoped returns the incidents of the view: all of them, or those that reach the stack.
function scoped() {
  const isIn = (id) => chart.shown.has(id);
  return zoomed() ? chart.data.incidents.filter((i) => isIn(i.item) || i.affected.some((id) => members().includes(chart.items.get(id)))) : chart.data.incidents;
}

// renderMapHeadline never reports a clean state when a part of the cluster could not be read.
function renderMapHeadline(partial) {
  const count = (list, state) => list.filter((i) => chart.items.get(i.item).state === state).length;
  const down = count(scoped(), "failing"), degraded = count(scoped(), "degraded");
  const stopped = interruptions(scoped()).length;
  const parts = [down > 0 ? down + " failing" : "", degraded > 0 ? degraded + " degraded" : "", stopped > 0 ? plural(stopped, "service") + " interrupted" : ""].filter(Boolean);
  const status = parts.length > 0 ? "Active incidents: " + parts.join(", ") : partial ? "No incident detected, incomplete data" : "No active incident";
  const focus = chart.items.get(chart.selected);
  $("map-title").textContent = chart.stack || (focus ? focus.name : zoomed() ? "Not found" : "Infrastructure map");
  // An unchanged status is not announced again.
  if ($("map-status").textContent !== status) $("map-status").replaceChildren(el("span", { class: "state " + (down > 0 ? "failing" : degraded > 0 || partial ? "drifted" : "synced") }, status));
  renderFacts(zoomed() ? [...chart.shown].flatMap((id) => chart.items.get(id).members || [chart.items.get(id)]) : chart.data.items);
  const failing = count(chart.data.incidents, "failing");
  document.title = failing > 0 ? "(" + failing + ") kbridge" : "kbridge";
}

// renderFacts counts what is available, out of what should be.
function renderFacts(items) {
  const facts = [["Routes", "Route"], ["Workloads", ...WORKLOADS], ["Volumes", "Volume"], ["Nodes", "Node"], ["Hosts", "Machine"], ["Managed resources", "Resource", "VM"], ["ProviderConfigs", "Provider"]].map(([name, ...kinds]) => {
    const all = items.filter((it) => kinds.includes(it.kind) && !["idle", "unknown"].includes(it.state));
    return [name, all.filter((it) => mapState(it) === "ok").length, all.length];
  });
  $("map-facts").replaceChildren(...facts.filter(([, , total]) => total > 0).map(([name, up, total]) =>
    el("div", up < total ? { class: "is-low" } : null, el("dt", null, name), el("dd", null, up + "/" + total))));
}

// Zoom: the dependencies of a stack, or of one item

const zoomed = () => Boolean(chart.stack || chart.selected);

// members returns what the zoom is on.
function members() {
  if (chart.stack) return chart.data.items.filter((it) => it.stack === chart.stack);
  return [chart.items.get(chart.selected)].filter(Boolean);
}

// renderStacks lists the stacks, with their state. An open list is left alone unless it changed.
function renderStacks() {
  const states = new Map();
  for (const it of chart.data.items) {
    if (it.stack) states.set(it.stack, [...(states.get(it.stack) || []), mapState(it)]);
  }
  const options = [["", "All stacks"], ...[...states.keys()].sort().map((name) => {
    const worst = ["failing", "interrupted", "degraded", "affected"].find((state) => states.get(name).includes(state));
    return [name, name + (worst ? " (" + MAP_LABELS[worst].toLowerCase() + ")" : "")];
  })];
  if (chart.stack && !states.has(chart.stack)) options.push([chart.stack, chart.stack + " (not found)"]);
  const key = JSON.stringify(options), list = $("map-stack");
  if (list.dataset.values !== key) {
    list.dataset.values = key;
    list.replaceChildren(...options.map(([value, label]) => el("option", { value }, label)));
  }
  list.value = chart.stack;
}

// zoomItems returns what the zoom is on, what uses it, and what it needs down to the hosts.
function zoomItems() {
  const own = members().map((it) => it.id), lost = interrupted(...own), met = new Set([...own, ...lost]);
  // What only has a part here, such as one pod of two, is shown; what uses it does not stop, and is not.
  for (const id of [...met]) {
    for (const e of chart.usedBy.get(id)) {
      if (!e.soft || PLACES.includes(e.relation) || own.includes(id)) met.add(e.from);
    }
  }
  // A route to it also shows how it is exposed; what its other users need is out of scope.
  const down = [...own, ...[...met].filter((id) => chart.items.get(id).kind === "Route" && chart.needs.get(id).some((e) => e.relation === "served by" && own.includes(e.to)))];
  const first = new Set(down);
  while (down.length > 0) {
    const id = down.shift();
    for (const e of chart.needs.get(id)) {
      if (met.has(e.to) || (e.soft && !PLACES.includes(e.relation) && !first.has(id))) continue;
      met.add(e.to);
      // How kbridge reaches what it manages is not a dependency of it.
      if (e.relation !== "managed by") down.push(e.to);
    }
  }
  // As in the overview, a node stands for its virtual machine.
  return new Set([...met].filter((id) => own.includes(id) || chart.items.get(id).kind !== "VM" || isShown(chart.items.get(id))));
}

// renderZoom draws the dependencies from the users, on the left, to the hosts, on the right.
function renderZoom() {
  const shown = [...chart.shown].map((id) => chart.items.get(id)).sort((a, b) => KIND_ORDER.indexOf(a.kind) - KIND_ORDER.indexOf(b.kind) || a.id.localeCompare(b.id));
  const own = new Set(members()), upstream = new Set([...own].flatMap((it) => [...usersOf(it.id)]));
  const isUp = (it) => (it.members || [it]).some((o) => upstream.has(o.id));
  const of = (...kinds) => shown.filter((it) => kinds.includes(it.kind));
  const others = shown.filter((it) => isWorkload(it) && !own.has(it)), managed = of("Resource", "Group");
  const isOwnWorkload = (it) => own.has(it) && isWorkload(it);
  const columns = [
    [["Ingress classes", of("Entry")]],
    [["Routes", of("Route")], ["ProviderConfigs", of("Provider")], ["Managed resources", managed.filter(isUp)]],
    [["Dependents", others.filter(isUp)]],
    [["Workloads", shown.filter(isOwnWorkload)]],
    [["Dependencies", [...others.filter((it) => !isUp(it)), ...of("Service")]]],
    [["Volumes", of("Volume")], ["Storage", of("Storage")], ["Managed resources", managed.filter((it) => !isUp(it))]],
    [["Nodes", of("Node", "VM")], ["Hosts", of("Machine")], ["External devices", of("Device")]],
  ].filter((groups) => groups.some(([, items]) => items.length > 0));
  $("map-columns").replaceChildren(...columns.map((groups) => el("div", { class: "map-side" }, ...groups.map(([title, items]) => sideGroup(title, items)))));
  if (shown.length === 0) $("map-columns").append(el("p", { class: "muted" }, "Not found in the cluster."));
}

function usersOf(id) {
  const met = new Set(), queue = [id];
  while (queue.length > 0) {
    for (const e of chart.usedBy.get(queue.shift())) {
      if (!met.has(e.from)) { met.add(e.from); queue.push(e.from); }
    }
  }
  return met;
}

// renderDependencies lists the relations of the view, those of the zoomed items first.
function renderDependencies() {
  $("map-dependencies").hidden = !zoomed();
  if (!zoomed()) return;
  const ids = new Set(members().map((it) => it.id)), own = (e) => ids.has(e.from) || ids.has(e.to);
  const edges = chart.data.edges.filter((e) => chart.shown.has(e.from) && chart.shown.has(e.to)).sort((a, b) => own(b) - own(a));
  $("map-relations").replaceChildren(table("", ["Source", "Relation", "Target", "Port", "Target state"], edges.map((e) => {
    const from = chart.items.get(e.from), to = chart.items.get(e.to);
    const cell = (it) => el("td", null, itemLink(it, true), el("span", { class: "why" }, kindOf(it) + (it.namespace ? " in " + it.namespace : "")));
    return el("tr", null, cell(from), el("td", null, e.relation, e.soft && !PLACES.includes(e.relation) && e.relation !== "managed by" ? el("span", { class: "why" }, "optional") : ""), cell(to), el("td", { class: "mono" }, e.port || "-"), el("td", null, stateChip(mapState(to))));
  })));
}

function renderBoard() {
  $("map-board").classList.toggle("is-zoom", zoomed());
  renderDependencies();
  if (zoomed()) { renderZoom(); return; }
  const shown = [...chart.items.values()].filter((it) => chart.shown.has(it.id)), frames = new Map();
  const put = (key, it) => frames.set(key, [...(frames.get(key) || []), ...(it ? [it] : [])]);
  for (const it of shown) {
    if (isFrame(it)) put(it.id);
    else if (it.kind !== "Entry" && !(it.kind === "Provider" && managesHosts(it))) put(frameOf(it), it);
  }
  const entries = shown.filter((it) => it.kind === "Entry");
  const side = (right) => entries.filter((it, i) => (i % 2 === 1) === right);
  const keys = [...frames.keys()].sort((a, b) => categoryRank(frameCategory(a)) - categoryRank(frameCategory(b)) || frameOrder(a) - frameOrder(b) || a.localeCompare(b));
  const titled = keys.flatMap((key, i) => {
    const name = frameCategory(key), drawn = frame(key, frames.get(key));
    return i > 0 && name === frameCategory(keys[i - 1]) ? [drawn] : [el("h2", { class: "category" }, name), drawn];
  });
  $("map-columns").replaceChildren(
    el("div", { class: "map-side" }, ...side(false).map((it) => box(it))),
    el("div", { class: "map-frames" }, ...titled),
    el("div", { class: "map-side" }, ...side(true).map((it) => box(it))));
  $("map-columns").classList.toggle("one-side", entries.length < 2);
}

// entryIndex gives the rank of the ingress class of a route: it sets its colour, and its side of the map.
function entryIndex(it) {
  const id = it.kind === "Entry" ? it.id : (chart.needs.get(it.id).find((e) => e.relation === "exposed by") || {}).to;
  return chart.data.items.filter((o) => o.kind === "Entry").findIndex((o) => o.id === id);
}

const managers = (it) => chart.needs.get(it.id).filter((e) => e.relation === "managed by").map((e) => chart.items.get(e.to));
const deviceOf = (it) => (chart.needs.get(it.id).find((e) => e.relation === "reached via" && chart.items.get(e.to).kind === "Device") || {}).to;
// The ProviderConfig of a hypervisor is written on each of its hosts.
const managesHosts = (it) => chart.usedBy.get(it.id).some((e) => e.relation === "managed by" && chart.items.get(e.from).kind === "Machine");

// isFrame tells what has a frame of its own: a host, a device or an API that kbridge manages.
function isFrame(it) {
  if (it.kind === "Device") return chart.usedBy.get(it.id).some((e) => e.relation === "reached via");
  return it.kind === "Machine" || (it.kind === "Provider" && !managesHosts(it) && !deviceOf(it));
}

function frameOf(it) {
  if (it.kind === "Provider") return deviceOf(it);
  if (it.kind === "Device") return "external";
  if (it.system) return "system:" + it.system;
  // A volume goes with what mounts it.
  const places = it.kind === "Volume" ? [...new Set(chart.usedBy.get(it.id).flatMap((e) => chart.items.get(e.from).places || []))] : it.places || [];
  if (places.length !== 1 && ["Resource", "Group"].includes(it.kind)) return (managers(it)[0] || { id: "nowhere" }).id;
  if (places.length > 1) return "several";
  if (places.length === 0) return it.kind === "Storage" ? "storage" : "nowhere";
  // A node without a known host stands for itself.
  return isFrame(chart.items.get(places[0])) ? places[0] : places[0].startsWith("Device/") ? "external" : "nowhere";
}

// frameCategory is what a frame is used for: the category of the provider that manages it. What runs on several hosts goes with them.
function frameCategory(key) {
  if (key.startsWith("system:") || key === "storage") return "Storage";
  if (key === "external") return "Other";
  const place = chart.items.get(key);
  if (!place) return "Hypervisors";
  const reached = chart.usedBy.get(key).find((e) => e.relation === "reached via");
  const provider = place.kind === "Provider" ? place : place.kind === "Machine" ? managers(place)[0] : reached && chart.items.get(reached.from);
  return provider ? categoryOf(provider.detail) : "Hypervisors";
}

function frameOrder(key) {
  const order = ["Machine/", "several", "nowhere", "system:", "storage", "Device/", "external", "Provider/"];
  return order.findIndex((start) => key.startsWith(start));
}

function sideGroup(title, items) {
  return items.length === 0 ? "" : el("section", { class: "map-group" }, el("h3", null, title), ...items.map((it) => box(it)));
}

// frame is a host, a device, an API, a storage system, or a group of items that none of them holds. Routes stand on the side of
// their ingress class, with the workloads and the storage that they depend on between them.
function frame(key, items) {
  const place = chart.items.get(key), system = key.startsWith("system:") ? key.slice("system:".length) : "";
  const isHead = (it) => ["Node", "VM", "Device", "Provider"].includes(it.kind);
  const heads = items.filter(isHead), hosts = heads.filter((it) => it.kind !== "Provider"), cut = commonPrefix(hosts.map((it) => it.name));
  const rest = items.filter((it) => !isHead(it)), routes = rest.filter((it) => it.kind === "Route");
  const column = (label, cls, list) => el("div", { class: "map-boxes " + cls, ...(list.length ? { role: "group", "aria-label": label } : {}) },
    ...list.map((it) => box(it, system ? hostName(it) : "")));
  const on = (right) => routes.filter((it) => (entryIndex(it) % 2 === 1) === right);
  const middle = rest.filter((it) => it.kind !== "Route").sort((a, b) => (b.kind === "Storage") - (a.kind === "Storage"));
  const isRow = system || (place && place.kind === "Provider");
  const tags = place && place.kind === "Machine" ? managers(place).map(providerTag) : [];
  const title = place ? place.name : system ? system + " storage" : TITLES[key];
  const name = place ? box(place) : el("h3", null, title);
  if (place) name.classList.add("is-title");
  const head = [name, ...tags, ...heads.map((it) => box(it, it.name.slice(it.kind === "Provider" ? 0 : cut)))];
  const state = place ? " is-" + mapState(place) : "";
  if (rest.length === 0) return el("section", { class: "map-frame" + state }, el("div", { class: "map-frame-head" }, ...head));
  const toggle = el("button", { type: "button", class: "map-toggle", "aria-label": title + " content" });
  const drawer = el("div", { class: "map-drawer" }, isRow ? column("Items", "map-row", middle)
    : el("div", { class: "map-frame-body" }, column("Routes", "", on(false)), column("Workloads and storage", "middle", middle), column("Routes", "", on(true))));
  const node = el("section", { class: "map-frame has-drawer" + state, "data-frame": key }, el("div", { class: "map-frame-head" }, toggle, ...head, foldedNote(rest)), drawer);
  const fold = (closed) => {
    node.classList.toggle("folded", closed);
    toggle.setAttribute("aria-expanded", String(!closed));
    drawer.inert = closed;
  };
  fold(chart.folded.has(key));
  // Every box has its own click: the rest of the frame opens and closes it.
  node.addEventListener("click", (e) => {
    if (e.target !== toggle && (e.target.closest("button") || String(getSelection()))) return;
    if (!chart.folded.delete(key)) chart.folded.add(key);
    fold(chart.folded.has(key));
    save();
    drawLines();
  });
  return node;
}

// foldedNote tells what a closed frame holds. What goes wrong inside stays visible.
function foldedNote(items) {
  const states = items.map(mapState), wrong = ["failing", "interrupted", "degraded", "affected", "drifted", "unsynced", "pending"].filter((s) => states.includes(s));
  const routes = items.filter((it) => it.kind === "Route").length, others = items.length - routes;
  const count = (n, name) => (n === 0 ? [] : [n + " " + name + (n > 1 ? "s" : "")]);
  return el("span", { class: "map-folded" }, [...count(routes, "route"), ...count(others, "item")].join(", "),
    ...wrong.map((s) => el("span", { class: "map-note is-" + s }, states.filter((o) => o === s).length + " " + MAP_LABELS[s].toLowerCase())));
}

// hostName is the name of the host that holds a part of a storage system.
function hostName(it) {
  const place = chart.items.get((it.places || [])[0]);
  return place ? place.name : it.name;
}

// providerTag names the ProviderConfig of a hypervisor on one of its hosts.
function providerTag(it) {
  const node = box(it);
  node.classList.add("map-tag");
  return node;
}

// commonPrefix is the length of what all names start with, up to a dash; a single name is kept whole.
function commonPrefix(names) {
  if (names.length < 2) return 0;
  let n = 0;
  while (n < names[0].length && names.every((name) => name[n] === names[0][n])) n++;
  return names[0].lastIndexOf("-", n - 1) + 1;
}

// box is the button of one item. A state other than operational is written, not only coloured.
function box(it, label) {
  const state = mapState(it);
  const node = el("button", {
    type: "button", class: "map-box is-" + state + " " + tint(it), "data-item": it.id, "aria-pressed": String(chart.selected === it.id),
    title: [kindOf(it), it.namespace ? it.namespace + "/" + it.name : it.name].join(" "), onclick: () => zoom(chart.selected === it.id ? "" : it.id),
  }, it.kind === "Provider" && it.detail ? logo(it.detail) : "", ...caption(it, label), state === "ok" ? "" : el("span", { class: "map-note" }, noteOf(it)));
  node.addEventListener("pointerenter", (e) => { if (e.pointerType === "mouse") hover(it.id); });
  node.addEventListener("pointerleave", () => hover(""));
  return node;
}

// caption is the name of an item and what tells it from the others.
function caption(it, label) {
  let name = label || it.name, rest = "";
  if (it.kind === "Route") {
    const login = chart.needs.get(it.id).find((e) => e.relation === "authenticated by");
    rest = login ? "auth: " + chart.items.get(login.to).name : it.namespace;
    if (name.includes(".")) name = name.slice(0, name.indexOf("."));
  } else if (it.kind === "Storage" && label) {
    rest = it.detail || "";
  } else if (it.kind === "Storage" && name.includes(" ")) {
    [name, rest] = [name.slice(0, name.indexOf(" ")), name.slice(name.indexOf(" ") + 1)];
  } else if (it.kind === "Provider") {
    rest = [it.detail === name ? "" : it.detail, zoomed() ? categoryOf(it.detail) : ""].filter(Boolean).join(", ");
  } else if (it.kind === "Device") {
    rest = it.detail || "";
  } else if (it.kind === "Entry") {
    rest = "ingress class";
  } else if (isWorkload(it) || ["Resource", "Group"].includes(it.kind)) {
    rest = it.detail || "";
  }
  const ports = portsOf(it);
  const line = ports ? el("span", { class: "map-line" }, el("span", { class: "map-rest" }, rest), el("span", { class: "map-port" }, ports)) : rest ? el("span", { class: "map-rest" }, rest) : "";
  return [el("span", { class: "map-name" }, name), line];
}

// portsOf writes the ports on a box: those of the workload behind a route, or those that a Service leads to, if any does.
function portsOf(it) {
  let list = [];
  if (it.kind === "Route") {
    list = [...new Set(chart.needs.get(it.id).filter((e) => e.relation === "served by" && e.port).flatMap((e) => e.port.split(", ")))];
  } else {
    const all = it.ports || [], used = all.filter((p) => (p.exposed || []).length > 0);
    list = (used.length > 0 ? used : all).map(portText);
  }
  return list.slice(0, 2).map((p) => ":" + p).join(" ") + (list.length > 2 ? " +" + (list.length - 2) : "");
}

function portText(p) { return p.port + (p.protocol === "TCP" ? "" : "/" + p.protocol); }

// tint is the colour of a box and of the lines to it: one for each ingress class, one for the storage of the cluster, one for the other.
function tint(it) {
  if (it.kind === "Route" || it.kind === "Entry") return "tint-entry-" + (Math.max(0, entryIndex(it)) % 4);
  if (it.kind === "Storage") return (it.places || []).some((p) => p.startsWith("Device/")) ? "tint-remote" : "tint-storage";
  if (it.kind === "Resource") return chart.usedBy.get(it.id).some((e) => ["mounts", "stored on"].includes(e.relation)) ? "tint-remote" : "tint-managed";
  if (it.kind === "Group") return "tint-managed";
  return "";
}

function kindOf(it) { return it.kind === "Resource" ? it.detail : it.kind === "Provider" ? "ProviderConfig, " + categoryOf(it.detail) : KIND_LABELS[it.kind] || it.kind; }

function hover(id) {
  if (chart.hovered === id) return;
  chart.hovered = id;
  markLines();
}

// needed returns what an item cannot work without, down to the machines.
function needed(id) {
  const met = new Set(), queue = [id];
  while (queue.length > 0) {
    const from = queue.shift();
    for (const e of chart.needs.get(from)) {
      if ((e.soft && from !== id && e.relation !== "replica on") || met.has(e.to) || e.to === id) continue;
      met.add(e.to);
      // What a soft need depends on itself is a detail of that other item.
      if (!e.soft) queue.push(e.to);
    }
  }
  return met;
}

// interrupted returns what stops with some items: what cannot work without them, and what has no other node or replica left.
function interrupted(...ids) {
  const lost = new Set(ids), queue = [...ids];
  while (queue.length > 0) {
    for (const e of chart.usedBy.get(queue.shift())) {
      if (lost.has(e.from)) continue;
      const left = e.soft && (!PLACES.includes(e.relation) || chart.needs.get(e.from).some((o) => o.relation === e.relation && !lost.has(o.to)));
      if (left) continue;
      lost.add(e.from);
      queue.push(e.from);
    }
  }
  for (const id of ids) lost.delete(id);
  return lost;
}

// Lines

// lineEnds finds the pairs of boxes to join. A line goes through the items that are not shown.
function lineEnds() {
  const shown = chart.shown, hidden = zoomed() ? ["managed by"] : FRAMES;
  const lines = new Map();
  for (const start of shown) {
    const queue = [[start, false]], seen = new Set([start]);
    while (queue.length > 0) {
      const [from, soft] = queue.shift();
      for (const e of chart.needs.get(from)) {
        if (hidden.includes(e.relation) || seen.has(e.to)) continue;
        seen.add(e.to);
        const optional = soft || (Boolean(e.soft) && !PLACES.includes(e.relation));
        if (shown.has(e.to)) lines.set(start + " " + e.to, { from: start, to: e.to, soft: optional });
        else queue.push([e.to, optional]);
      }
    }
  }
  return [...lines.values()];
}

function drawLines() {
  if (!chart.data || $("page-map").hidden) return;
  const svg = $("map-lines"), board = $("map-board").getBoundingClientRect();
  const boxes = new Map([...$("map-columns").querySelectorAll("[data-item]:not(.map-tag)")].map((n) => [n.dataset.item, n]));
  svg.setAttribute("viewBox", "0 0 " + board.width + " " + board.height);
  // What a closed frame holds is joined by the frame, with one line for all that goes to the same place.
  const closed = (node) => node.closest(".folded > .map-drawer"), frameAt = (node) => node.closest(".map-frame"), head = (node) => node.closest(".map-frame-head");
  const lines = new Map();
  for (const end of lineEnds()) {
    const nodes = [end.from, end.to].map((id) => boxes.get(id));
    if (nodes.includes(undefined)) continue;
    const [a, b] = nodes, isClosed = nodes.some(closed);
    // Two boxes of one title already stand together.
    if (isClosed ? frameAt(a) === frameAt(b) : head(a) && head(a) === head(b)) continue;
    const ends = nodes.map((node) => (closed(node) ? frameAt(node) : node)), key = ends.map((node) => node.dataset.frame || node.dataset.item).join(" ");
    if (lines.has(key)) lines.get(key).ends.push(end);
    else lines.set(key, { nodes: ends, ends: [end] });
  }
  chart.lines = [...lines.values()];
  for (const line of chart.lines) {
    const [p, m, n, q] = curve(...line.nodes, board);
    line.node = document.createElementNS("http://www.w3.org/2000/svg", "path");
    line.node.setAttribute("d", `M${p}C${m} ${n} ${q}`);
    line.track = track(p, m, n, q);
  }
  svg.replaceChildren(...chart.lines.map((l) => l.node));
  markLines();
}

// curve joins the facing sides of two boxes, or their right sides when one is above the other. A box of a row is reached from
// above or from below, because the others stand at its sides.
function curve(from, to, board) {
  const [a, b] = [from, to].map((node) => {
    const r = node.getBoundingClientRect();
    return { left: r.left - board.left, right: r.right - board.left, top: r.top - board.top, bottom: r.bottom - board.top, x: r.left + r.width / 2 - board.left, y: r.top + r.height / 2 - board.top, row: Boolean(node.closest(".map-row")) };
  });
  // A closed frame is as wide as the map: a line from above or from below reaches it straight.
  for (const [node, e, other] of [[from, a, b], [to, b, a]]) {
    if (!node.dataset.frame) continue;
    e.row = other.x > e.left && other.x < e.right;
    if (e.row && !(node === to && from.dataset.frame)) e.x = Math.max(e.left + 24, Math.min(e.right - 24, other.x));
  }
  const [p, q] = [end(a, b), end(b, a)];
  const bend = (e, dx, dy) => Math.max(24, Math.min(90, Math.abs(e.dx ? dx : dy) / 2));
  const m = bend(p, q.x - p.x, q.y - p.y), n = bend(q, q.x - p.x, q.y - p.y);
  return [[p.x, p.y], [p.x + p.dx * m, p.y + p.dy * m], [q.x + q.dx * n, q.y + q.dy * n], [q.x, q.y]];
}

// end is where a line leaves a box for another, and in which direction.
function end(a, b) {
  if (a.row && !(b.row && Math.abs(a.y - b.y) < 1)) return b.y < a.y ? { x: a.x, y: a.top, dx: 0, dy: -1 } : { x: a.x, y: a.bottom, dx: 0, dy: 1 };
  const isLeft = b.row ? b.x < a.x : b.right <= a.left;
  return isLeft ? { x: a.left, y: a.y, dx: -1, dy: 0 } : { x: a.right, y: a.y, dx: 1, dy: 0 };
}

// markLines highlights what goes with the item under the pointer.
function markLines() {
  const id = chart.hovered;
  const down = id ? needed(id).add(id) : new Set(), up = id ? interrupted(id).add(id) : new Set();
  // Its soft users and its hosts go with an item, although they do not stop with it.
  const near = new Set(id ? [...chart.usedBy.get(id).map((e) => e.from), ...(chart.items.get(id).places || [])] : []);
  $("map-board").classList.toggle("focused", Boolean(id));
  for (const node of $("map-columns").querySelectorAll("[data-item]")) {
    const it = chart.items.get(node.dataset.item);
    node.classList.toggle("related", [it, ...(it.members || [])].some((o) => down.has(o.id) || up.has(o.id) || near.has(o.id)));
  }
  for (const line of chart.lines) {
    const ends = line.ends.map((l) => {
      const to = chart.items.get(l.to), from = chart.items.get(l.from);
      return {
        soft: l.soft, tint: tint(to), lost: to.state === "failing",
        related: (down.has(l.from) && down.has(l.to)) || (up.has(l.from) && up.has(l.to)) || (l.to === id && (near.has(l.from) || l.from.startsWith("Group/"))),
        // The line to something lost is red, and so is the way to what it interrupts.
        hurt: to.state === "failing" || (!l.soft && ["affected", "interrupted"].includes(mapState(to)) && mapState(from) !== "ok"),
        // Nothing flows to or from what is stopped.
        still: [to, from].some((it) => ["failing", "idle"].includes(it.state)),
      };
    });
    const some = (key) => ends.some((e) => e[key]), every = (key) => ends.every((e) => e[key]);
    const related = some("related"), soft = every("soft"), colour = ends.every((e) => e.tint === ends[0].tint) ? ends[0].tint : "";
    line.node.setAttribute("class", [colour, soft ? "soft" : "", related ? "related" : "", every("lost") ? "lost" : "", some("hurt") ? "hurt" : ""].filter(Boolean).join(" "));
    line.dots = every("still") || (id && !related) ? null : { color: getComputedStyle(line.node).stroke, radius: related ? 4 : soft ? 2 : 2.5, alpha: soft && !related ? .5 : .9 };
  }
  runFlow();
}

// Flow: dots go along the lines, from an item to what it needs. They tell the direction, not a measured traffic. They are
// painted on the visible part of the map only: to animate the lines themselves costs the browser several times more.

const FLOW = { gap: 220, speed: .03, frame: 30, next: 0, painted: 0 };
const calm = matchMedia("(prefers-reduced-motion: reduce)");

// track cuts a line into short segments, with the distance from its start.
function track(...ends) {
  const points = [];
  for (let i = 0; i <= 40; i++) {
    const t = i / 40, u = 1 - t, weights = [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t];
    const [x, y] = [0, 1].map((axis) => ends.reduce((sum, e, k) => sum + e[axis] * weights[k], 0));
    const last = points[i - 1];
    points.push({ x, y, at: last ? last.at + Math.hypot(x - last.x, y - last.y) : 0 });
  }
  return points;
}

function runFlow() {
  if (!FLOW.next) FLOW.next = requestAnimationFrame(paintFlow);
}

function paintFlow(now) {
  FLOW.next = 0;
  const canvas = $("map-dots"), on = chart.flow && !calm.matches && !$("page-map").hidden;
  canvas.hidden = !on;
  if (!on || canvas.clientWidth === 0) return; // markLines, setFlow and a new size start it again.
  runFlow();
  if (now - FLOW.painted < FLOW.frame - 4) return;
  FLOW.painted = now;
  const board = $("map-board").getBoundingClientRect(), scale = devicePixelRatio || 1;
  const top = Math.max(0, -board.top), height = Math.max(0, Math.min(board.height - top, innerHeight));
  const [w, h] = [board.width, height].map((v) => Math.round(v * scale));
  if (canvas.width !== w || canvas.height !== h) {
    [canvas.width, canvas.height] = [w, h];
    canvas.style.height = height + "px";
  }
  canvas.style.transform = "translateY(" + top + "px)";
  const pen = canvas.getContext("2d");
  pen.setTransform(1, 0, 0, 1, 0, 0);
  pen.clearRect(0, 0, w, h);
  pen.setTransform(scale, 0, 0, scale, 0, -top * scale);
  chart.lines.forEach((line, i) => {
    if (!line.dots) return;
    const { color, radius, alpha } = line.dots, points = line.track;
    [pen.fillStyle, pen.globalAlpha] = [color, alpha];
    pen.beginPath();
    // The clock of the page gives the place of the dots, so a new reading does not send them back. Each line has its own shift.
    let k = 1;
    for (let at = (now * FLOW.speed + i * 47) % FLOW.gap; at < points[points.length - 1].at; at += FLOW.gap) {
      while (points[k].at < at) k++;
      const [a, b] = [points[k - 1], points[k]], part = (at - a.at) / (b.at - a.at);
      const x = a.x + (b.x - a.x) * part, y = a.y + (b.y - a.y) * part;
      if (y < top - radius || y > top + height + radius) continue;
      pen.moveTo(x + radius, y);
      pen.arc(x, y, radius, 0, 2 * Math.PI);
    }
    pen.fill();
  });
}

function setFlow(on) {
  chart.flow = on;
  $("map-flow").setAttribute("aria-pressed", String(on));
  runFlow();
}

// Panel

function renderPanel() {
  const it = chart.items.get(chart.selected);
  $("map-panel").replaceChildren(...(it ? itemPanel(it) : incidentsPanel()));
}

function incidentsPanel() {
  const list = scoped();
  const unknown = [...chart.shown].map((id) => chart.items.get(id)).filter((it) => it.state === "unknown");
  return [
    el("h2", null, "Active incidents"),
    list.length === 0 ? el("p", { class: "muted" }, "None.") : "",
    ...list.map(incident),
    zoomed() ? managedSummary() : "",
    missing(zoomed() ? members() : chart.data.items), measureSummary(),
    unknown.length === 0 ? "" : el("section", null, el("h3", null, "Not monitored"), links(unknown)),
  ];
}

// managedSummary counts what kbridge manages through the ProviderConfigs of the stack.
function managedSummary() {
  const providers = [...chart.shown].map((id) => chart.items.get(id)).filter((it) => it.kind === "Provider");
  if (providers.length === 0 || !data) return "";
  return el("section", null, el("h3", null, "Managed by kbridge"), ...providers.map((p) => {
    const used = data.resources.filter((r) => r.providerConfig === p.name);
    const states = STATES.filter(([s]) => s && used.some((r) => r.state === s)).map(([s, label]) => used.filter((r) => r.state === s).length + " " + label.toLowerCase());
    return el("p", null, itemLink(p), el("span", { class: "why" }, plural(used.length, "resource") + (states.length ? ": " + states.join(", ") : "")));
  }));
}

function incident(i) {
  const it = chart.items.get(i.item), affected = i.affected.map((id) => chart.items.get(id));
  const routes = affected.filter((a) => a.kind === "Route").length;
  return el("article", { class: "map-incident is-" + it.state },
    el("p", null, stateChip(it.state), it.since ? el("span", { class: "muted" }, " " + ago(it.since)) : ""),
    el("p", { class: "map-title" }, itemLink(it)), el("p", { class: "muted" }, kindOf(it) + (it.namespace ? " in " + it.namespace : "")),
    it.message ? el("p", { class: "map-message" }, it.message) : "", interruptionList(i),
    affected.length === 0 ? el("p", { class: "muted" }, "No impact on other items.")
      : fold("Full impact: " + plural(affected.length, "item") + (routes ? ", " + plural(routes, "route") : ""), affected, false));
}

// measureSummary tells which routes of the view were asked, so that a silence is not taken for health.
function measureSummary() {
  if (!chart.data.measured) return "";
  const routes = [...chart.shown].map((id) => chart.items.get(id)).filter((it) => it.kind === "Route"), asked = routes.filter((it) => it.probe && !it.probe.login);
  if (routes.length === 0) return "";
  const rest = routes.filter((it) => !asked.includes(it)), latest = asked.map((it) => it.probe.at).sort().pop();
  return el("section", null, el("h3", null, "Measures"), el("p", null, asked.length + " of " + plural(routes.length, "route") + " measured" + (latest ? ", " + ago(latest) : "")),
    rest.length === 0 ? "" : el("details", { class: "map-fold" }, el("summary", null, rest.length + " not measured"), el("ul", null, ...rest.map((it) => el("li", null, itemLink(it, true), el("span", { class: "why" }, measure(it)))))));
}

// missing lists the declared dependencies that lead to nothing: a name is misspelt, or its target is gone.
function missing(items) {
  const list = items.filter((it) => it.missing);
  return list.length === 0 ? "" : el("section", null, el("h3", null, "Declared dependencies not found"),
    ...list.map((it) => el("p", null, itemLink(it), el("span", { class: "why" }, it.missing.join(", ")))));
}

function portList(it) {
  return el("section", null, el("h3", null, "Ports"), el("ul", { class: "map-ports" }, ...it.ports.map((p) => el("li", null,
    el("span", { class: "mono" }, p.port + "/" + p.protocol), p.name ? " " + p.name : "", ...(p.exposed || []).map((text) => el("span", { class: "why" }, text))))));
}

// interruptionList names the services that an incident stops, the ones with an address first.
function interruptionList(i) {
  const list = interruptions([i]), answering = i.affected.map((id) => chart.items.get(id)).filter((it) => it.kind === "Route" && mapState(it) === "affected");
  const others = answering.length === 0 ? "" : el("details", { class: "map-fold" }, el("summary", null, plural(answering.length, "impacted route") + " not interrupted"),
    el("ul", null, ...answering.map((it) => el("li", null, itemLink(it, true), el("span", { class: "why" }, measure(it))))));
  if (list.length === 0) return others;
  const line = ({ it, routes }) => el("li", null, itemLink(it, true), el("span", { class: "why" }, routes.length > 0 ? routes.map((r) => r.name + (isDown(r) ? ": " + measure(r) : "")).join(", ") : it.kind === "Route" ? measure(it) : kindOf(it) + " in " + it.namespace + ": " + it.detail));
  const rest = list.slice(INTERRUPTIONS);
  return el("section", { class: "map-interruptions" }, el("h3", null, "Interrupted services (" + list.length + ")"), el("ul", null, ...list.slice(0, INTERRUPTIONS).map(line)),
    rest.length === 0 ? "" : el("details", { class: "map-fold" }, el("summary", null, plural(rest.length, "other service")), el("ul", null, ...rest.map(line))), others);
}

function itemPanel(it) {
  if (it.members) return groupPanel(it);
  const state = mapState(it), causes = (it.causes || []).map((id) => chart.items.get(id));
  const lost = [...interrupted(it.id)].map((id) => chart.items.get(id));
  const managed = it.managed && data && data.resources.find((r) => ["group", "kind", "namespace", "name"].every((k) => r[k] === it.managed[k]));
  const button = (label, onclick) => el("button", { type: "button", onclick }, label);
  const stacks = it.stack ? [it.stack] : it.kind === "Route" ? [...new Set(chart.needs.get(it.id).filter((e) => e.relation === "served by").map((e) => chart.items.get(e.to).stack))].filter(Boolean) : [];
  return [
    el("div", { class: "map-actions" }, ...stacks.map((name) => button("View stack " + name, () => viewStack(name))),
      managed ? button("Resource details", () => open(managed)) : ""),
    el("h2", null, it.name), el("p", { class: "muted" }, kindOf(it) + (it.namespace ? " in " + it.namespace : "") + (it.stack ? ", stack " + it.stack : "")),
    el("p", null, stateChip(state), isBroken(it) && it.since ? el("span", { class: "muted" }, " " + ago(it.since)) : ""),
    it.message ? el("p", { class: "map-message" }, it.message) : "", it.detail && it.kind !== "Resource" ? el("p", { class: "muted" }, it.detail) : "",
    causes.length === 0 ? "" : el("section", null, el("h3", null, "Root cause"), links(causes)),
    it.unchecked ? el("p", { class: "muted" }, "No readiness probe: ready only means that the container started.") : "",
    it.kind === "Route" && chart.data.measured ? el("section", null, el("h3", null, "Measure"), el("p", null, measure(it), it.probe ? el("span", { class: "why" }, ago(it.probe.at)) : "")) : "",
    ...chart.data.incidents.filter((i) => i.item === it.id).map(interruptionList),
    it.ports ? portList(it) : "", missing([it]),
    relations("Dependencies", chart.needs.get(it.id), "to"), relations("Dependents", chart.usedBy.get(it.id), "from"),
    el("section", null, el("h3", null, "Failure impact"), ...impact(it, lost)),
  ];
}

function groupPanel(it) {
  const order = (o) => (mapState(o) === "ok" ? 1 : 0);
  return [
    el("h2", null, it.name), el("p", { class: "muted" }, it.detail), relations("Dependencies", chart.needs.get(it.id), "to"),
    el("section", null, el("h3", null, "Managed resources"), links([...it.members].sort((a, b) => order(a) - order(b) || a.name.localeCompare(b.name)))),
  ];
}

function impact(it, lost) {
  if (lost.length === 0) return [el("p", { class: "muted" }, "No known impact.")];
  const kinds = KIND_ORDER.filter((kind) => lost.some((o) => o.kind === kind));
  return [
    ["Node", "VM", "Machine"].includes(it.kind) ? el("p", { class: "muted" }, "Before rescheduling to other nodes.") : "",
    ...kinds.map((kind) => {
      const list = lost.filter((o) => o.kind === kind);
      return fold((KIND_LABELS[kind] || kind) + " (" + list.length + ")", list, list.length <= 6);
    }),
  ];
}

// relations lists the neighbours of an item, by relation.
function relations(title, edges, end) {
  if (edges.length === 0) return "";
  const names = [...new Set(edges.map((e) => e.relation))];
  return el("section", null, el("h3", null, title), ...names.map((name) => {
    const same = edges.filter((e) => e.relation === name), list = same.map((e) => chart.items.get(e[end]));
    return fold(name + (list.length > 6 ? " (" + list.length + ")" : ""), list, list.length <= 6, new Map(same.map((e) => [e[end], e.port])));
  }));
}

function fold(title, items, isOpen, ports) {
  return el("details", { class: "map-fold", ...(isOpen ? { open: "" } : {}) }, el("summary", null, title), links(items, ports));
}

// links lists items, with the port that a relation uses when it is known.
function links(items, ports) {
  return el("ul", null, ...items.map((it) => el("li", null, itemLink(it), ports && ports.get(it.id) ? el("span", { class: "map-port" }, " :" + ports.get(it.id)) : "")));
}

// itemLink zooms on an item; quiet leaves its state out where it is already written.
function itemLink(it, quiet) {
  const state = quiet ? "ok" : mapState(it);
  return el("button", { type: "button", class: "name map-link is-" + state, "data-item": it.id, onclick: () => zoom(it.id) },
    it.name, state === "ok" ? "" : el("span", { class: "map-note" }, MAP_LABELS[state]));
}

// The address holds the zoom, so that a view can be shared and the browser can go back. An item is told from a stack by a "@".
function viewStack(name) { location.hash = "#map" + (name ? "/" + encodeURIComponent(name) : ""); }
function zoom(id) { viewStack(id ? "@" + id : ""); }

// setView follows the address.
function setView(hash) {
  let name = "";
  try { name = decodeURIComponent(hash.slice("#map/".length)); } catch { /* A broken address shows the overview. */ }
  const [stack, selected] = name.startsWith("@") ? ["", name.slice(1)] : [name, ""];
  if (stack === chart.stack && selected === chart.selected) return;
  [chart.stack, chart.selected, chart.hovered] = [stack, selected, ""];
  if (chart.data) renderMap();
}

// startMap connects the controls of the tab.
function startMap(all, flow, folded) {
  chart.all = all;
  chart.folded = new Set(folded);
  setFlow(flow);
  $("map-flow").addEventListener("click", () => { setFlow(!chart.flow); save(); });
  for (const button of $("map-modes").children) {
    button.addEventListener("click", () => { chart.all = button.dataset.mode === "all"; save(); if (chart.data) renderMap(); });
  }
  $("map-stack").addEventListener("change", (e) => viewStack(e.target.value));
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && zoomed() && !$("page-map").hidden && !$("detail").open) zoom(""); });
  new ResizeObserver(drawLines).observe($("map-columns"));
  calm.addEventListener("change", runFlow);
}
