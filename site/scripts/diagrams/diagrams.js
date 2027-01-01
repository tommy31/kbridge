'use strict';

// One function per diagram of the kbridge documentation, keyed by the output file name without ".png".

const K8S = ROLE.k8s;
const KBRIDGE = ROLE.kbridge;
const DESCRIPTOR = ROLE.descriptor;
const API = ROLE.api;
const OUTSIDE = ROLE.outside;
const OK = ROLE.ok;
const ATTENTION = ROLE.attention;
const BAD = ROLE.bad;
const QUESTION = { c: HUE.deep };

const DIAGRAMS = {
  'overview': () => {
    sizes(22, 19);
    zone(60, 150, 290, 330, 'YAML descriptors', { c: HUE.deep, solid: true });
    box(95, 225, 220, 90, 'Provider', { ...DESCRIPTOR, icon: iconFile, iconAt: 'left', is: 0.8 });
    box(95, 345, 220, 90, 'Resource', { ...DESCRIPTOR, icon: iconFile, iconAt: 'left', is: 0.8 });
    box(95, 620, 220, 90, 'CRDs + RBAC', K8S);
    arrow([[205, 488], [205, 612]], { label: 'kbridge gen' });
    const kbridge = box(720, 250, 260, 170, 'kbridge', { ...KBRIDGE, icon: iconGear });
    loop(kbridge.cx, 212, 26, 120, 60);
    txt(kbridge.cx + 40, 205, 'reconcile', { size: 19, anchor: 'start' });
    const record = box(470, 360, 140, 80, 'Record', K8S);
    arrow([[358, 290], [kbridge.x - 8, 290]]);
    arrow([[record.x + record.w + 8, record.cy], [kbridge.x - 8, record.cy]]);
    [['UniFi', iconSwitch], ['Cloudflare', iconCloud], ['Proxmox VE', iconProxmox], ['AWS', iconCloud]].forEach(([label, icon], i) => {
      const api = box(1280, 130 + i * 105, 260, 80, label, { ...API, icon, iconAt: 'left', is: 0.7 });
      const call = i === 0 ? { label: 'HTTP calls', ldx: -45, ldy: -12 } : {};
      arrow([[kbridge.x + kbridge.w + 8, kbridge.cy + (i - 1.5) * 24], [api.x - 8, api.cy]], call);
    });
    const drift = diamond(760, 510, 180, 130, 'drift?', QUESTION);
    link(kbridge, drift);
    [['Reapply', OK], ['Alert', ATTENTION], ['Ignore', OUTSIDE]].forEach(([label, role], i) => {
      const policy = box(625 + i * 160, 740, 130, 60, label, role);
      arrow([[drift.cx + (i - 1) * 20, drift.y + drift.h + 6], [policy.cx, policy.y - 8]]);
    });
  },

  'how-it-works': () => {
    sizes(26, 21);
    const descriptor = box(80, 110, 340, 150, 'Resource descriptor', { ...DESCRIPTOR, icon: iconFile });
    const crd = box(650, 125, 300, 120, 'CRD', K8S);
    const record = box(80, 520, 300, 130, 'Record nas', K8S);
    const kbridge = box(650, 340, 300, 430, 'kbridge', KBRIDGE);
    const api = box(1220, 520, 300, 130, 'UniFi API', { ...API, icon: iconCloud });
    link(descriptor, crd, { label: 'kbridge gen' });
    arrow([[descriptor.cx, descriptor.y + descriptor.h + 8], [descriptor.cx, 420], [kbridge.x - 8, 420]]);
    arrow([[record.x + record.w + 8, 560], [kbridge.x - 8, 560]]);
    arrow([[kbridge.x - 8, 615], [record.x + record.w + 8, 615]], { dashed: true, label: 'Ready, Synced', lbelow: true });
    link(kbridge, api, { fa: 0.57, label: 'HTTPS' });
  },

  'sync-cycle': () => {
    sizes(24, 20);
    const row = 300;
    const resource = box(60, row - 55, 250, 110, 'custom resource', K8S);
    const read = box(400, row - 50, 150, 100, 'read', DESCRIPTOR);
    const exists = diamond(640, row - 100, 220, 200, 'exists?', QUESTION);
    const differs = diamond(960, row - 100, 220, 200, 'differs?', QUESTION);
    const status = box(1320, row - 55, 200, 110, 'status', K8S);
    const api = box(355, 50, 240, 120, 'external API', { ...API, icon: iconCloud, is: 0.8 });
    const create = box(675, 620, 150, 90, 'create', DESCRIPTOR);
    const update = box(995, 490, 150, 90, 'update', DESCRIPTOR);
    link(resource, read);
    link(read, exists);
    link(exists, differs, { label: 'yes' });
    link(differs, status, { label: 'no' });
    link(exists, create, { label: 'no' });
    link(differs, update, { label: 'yes' });
    arrow([[read.cx, read.y - 8], [api.cx, api.y + api.h + 8]], { dashed: true, head: 'both' });
    arrow([[update.x + update.w + 8, update.cy], [status.cx - 30, update.cy], [status.cx - 30, status.y + status.h + 8]]);
    arrow([[create.x + create.w + 8, create.cy], [status.cx + 30, create.cy], [status.cx + 30, status.y + status.h + 8]]);
    tag(800, 810, 'every 10 minutes, and at each change', OUTSIDE);
  },

  'drift-policies': () => {
    sizes(24, 20);
    const row = 450;
    const object = box(50, row - 60, 240, 120, 'external object', API);
    tag(object.cx, row + 100, 'changed by hand', ATTENTION);
    const kbridge = box(380, row - 75, 200, 150, 'kbridge', KBRIDGE);
    const drift = diamond(720, row - 100, 200, 200, 'drift?', QUESTION);
    link(object, kbridge);
    link(kbridge, drift, { label: 'next sync' });
    const outcomes = [['Reapply', OK, 'reported, then reverted', 220], ['Alert', ATTENTION, 'reported, left as it is', row], ['Ignore', OUTSIDE, 'not reported', 680]].map(([label, role, note, cy]) => {
      const n = box(1020, cy - 50, 170, 100, label, role);
      tag(n.x + n.w + 24 + (textW(note, 20) + 34) / 2, cy, note, role);
      return n;
    });
    arrow([[drift.cx, drift.y - 8], [drift.cx, outcomes[0].cy], [outcomes[0].x - 8, outcomes[0].cy]]);
    link(drift, outcomes[1]);
    arrow([[drift.cx, drift.y + drift.h + 8], [drift.cx, outcomes[2].cy], [outcomes[2].x - 8, outcomes[2].cy]]);
  },

  'credentials': () => {
    sizes(24, 20);
    zone(40, 180, 280, 240, 'namespace web', { size: 22 });
    const www = box(65, 255, 230, 110, 'Record www', K8S);
    zone(40, 500, 280, 240, 'namespace other', { c: HUE.ink, size: 22 });
    const test = box(65, 575, 230, 110, 'Record test', OUTSIDE);
    const config = box(580, 255, 240, 110, 'ProviderConfig', K8S);
    tag(config.cx, 205, 'allowedNamespaces: web', OK);
    zone(980, 160, 260, 580, 'namespace kbridge', { size: 21 });
    const secret = box(1010, 240, 200, 140, 'Secret', { ...OUTSIDE, icon: iconKey, is: 0.8 });
    const kbridge = box(1010, 540, 200, 150, 'kbridge', KBRIDGE);
    const api = box(1350, 540, 210, 150, 'Cloudflare API', { ...API, icon: iconCloud, is: 0.8, size: 22 });
    link(www, config, { label: 'providerConfigRef' });
    arrow([[test.x + test.w + 8, test.cy], [config.cx, test.cy], [config.cx, config.y + config.h + 14]], { blocked: true });
    link(config, secret, { label: 'secretRef' });
    link(secret, kbridge);
    link(kbridge, api, { label: 'HTTPS', lt: 0.64 });
  },

  'discovery': () => {
    sizes(24, 20);
    const rows = [240, 400, 560];
    zone(60, 120, 360, 530, 'cluster');
    const records = ['Record nas', 'Record tv', 'Record printer'].map((label, i) => box(100, rows[i] - 50, 280, 100, label, { ...K8S, dashed: i > 0 }));
    const account = zone(1180, 120, 360, 530, 'provider account', { c: HUE.cyan });
    ['nas', 'tv', 'printer'].forEach((label, i) => box(1220, rows[i] - 50, 280, 100, label, API));
    const kbridge = box(650, 310, 300, 180, 'kbridge discover', { ...KBRIDGE, icon: iconSearch });
    arrow([[account.x - 8, rows[1]], [kbridge.x + kbridge.w + 8, rows[1]]], { dashed: true, label: 'reads only' });
    link(kbridge, records[1], { label: 'creates' });
    arrow([[kbridge.cx - 80, kbridge.y + kbridge.h + 8], [kbridge.cx - 80, rows[2]], [records[2].x + records[2].w + 8, rows[2]]]);
    tag(190, 715, 'deletionPolicy: Orphan', { ...OUTSIDE, size: 18 });
    tag(450, 715, 'driftPolicy: Alert', { ...OUTSIDE, size: 18 });
  },

  'one-controller': () => {
    sizes(22, 19);
    const apis = ['UniFi', 'Cloudflare', 'Proxmox VE'];
    zone(40, 110, 740, 680, 'one program per provider', { c: HUE.ink });
    ['program A', 'program B', 'program C'].forEach((label, i) => {
      const program = box(70 + i * 240, 320, 200, 150, label, { ...OUTSIDE, icon: iconContainers, is: 0.8 });
      link(program, box(70 + i * 240, 650, 200, 90, apis[i], API));
    });
    zone(820, 110, 740, 680, 'one controller');
    const kbridge = box(850, 410, 680, 120, 'kbridge', KBRIDGE);
    ['unifi/', 'cloudflare/', 'proxmox/'].forEach((label, i) => {
      const folder = box(850 + i * 240, 180, 200, 140, label, { ...DESCRIPTOR, icon: iconFolder, is: 0.8 });
      const api = box(850 + i * 240, 650, 200, 90, apis[i], API);
      arrow([[folder.cx, folder.y + folder.h + 8], [folder.cx, kbridge.y - 8]]);
      arrow([[api.cx, kbridge.y + kbridge.h + 8], [api.cx, api.y - 8]]);
    });
  },

  'without-kubernetes': () => {
    sizes(24, 20);
    const manifests = box(40, 335, 210, 140, 'manifests/', { ...OUTSIDE, icon: iconFolder, is: 0.8 });
    zone(430, 110, 750, 680, 'Docker Compose', { c: HUE.ink });
    const k3s = box(500, 320, 250, 170, 'k3s', { ...K8S, icon: iconKubernetes, is: 0.8, sub: 'API + SQLite' });
    tag(k3s.cx, 255, 'no node, no pod', K8S);
    const kbridge = box(880, 330, 240, 150, 'kbridge', KBRIDGE);
    const data = box(520, 600, 210, 130, 'k3s-data', { ...OUTSIDE, icon: iconDisk, is: 0.8 });
    tag(840, data.cy, 'back this up', ATTENTION);
    const apis = ['gateway', 'NAS', 'DNS zone'].map((label, i) => box(1340, 165 + i * 190, 210, 100, label, API));
    link(manifests, k3s, { label: 'applied at each change', lmaxW: 150, lt: 0.36 });
    link(k3s, kbridge, { head: 'both' });
    link(k3s, data);
    arrow([[kbridge.cx + 40, kbridge.y - 8], [kbridge.cx + 40, apis[0].cy], [apis[0].x - 8, apis[0].cy]]);
    link(kbridge, apis[1], { label: 'HTTPS', lt: 0.65 });
    arrow([[kbridge.cx + 40, kbridge.y + kbridge.h + 8], [kbridge.cx + 40, apis[2].cy], [apis[2].x - 8, apis[2].cy]]);
  },

  'kro-composition': () => {
    sizes(24, 20);
    const rows = [270, 450, 630];
    const instance = box(40, 385, 260, 130, 'HomeNetwork home', OUTSIDE);
    const kro = zone(390, 130, 300, 640, 'kro');
    const resources = ['Zone', 'Network', 'Policy'].map((label, i) => box(430, rows[i] - 50, 220, 100, label, K8S));
    const kbridge = box(810, 365, 220, 170, 'kbridge', KBRIDGE);
    zone(1170, 130, 380, 640, 'UniFi gateway', { c: HUE.cyan });
    const objects = ['zone', 'VLAN', 'firewall policy'].map((label, i) => box(1230, rows[i] - 50, 260, 100, label, API));
    arrow([[instance.x + instance.w + 8, rows[1]], [kro.x - 8, rows[1]]]);
    link(resources[0], resources[1], { dashed: true, label: 'in order' });
    link(resources[1], resources[2], { dashed: true });
    const into = kbridge.cx - 40;
    const out = kbridge.cx + 40;
    arrow([[resources[0].x + resources[0].w + 8, rows[0]], [into, rows[0]], [into, kbridge.y - 8]]);
    link(resources[1], kbridge);
    arrow([[resources[2].x + resources[2].w + 8, rows[2]], [into, rows[2]], [into, kbridge.y + kbridge.h + 8]]);
    arrow([[out, kbridge.y - 8], [out, rows[0]], [objects[0].x - 8, rows[0]]]);
    link(kbridge, objects[1]);
    arrow([[out, kbridge.y + kbridge.h + 8], [out, rows[2]], [objects[2].x - 8, rows[2]]]);
  },

  'resource-test': () => {
    sizes(24, 20);
    const rows = [270, 450, 630];
    zone(60, 120, 380, 640, '', { c: HUE.deep, solid: true });
    drawIcon(iconFile, 104, 168, HUE.deep, 0.7);
    txt(134, 168, 'ResourceTest', { anchor: 'start', color: HUE.deep.line });
    const parts = ['spec', 'scripted calls', 'expected result'].map((label, i) => box(100, rows[i] - 50, 300, 100, label, OUTSIDE));
    const engine = box(660, 210, 240, 300, 'engine', KBRIDGE);
    tag(engine.cx, 155, 'no cluster, no account', OUTSIDE);
    const verdict = diamond(990, 235, 300, 250, 'as expected?', QUESTION);
    const ok = box(1400, 200, 150, 100, 'ok', OK);
    const fail = box(1400, 420, 150, 100, 'FAIL', BAD);
    arrow([[parts[0].x + parts[0].w + 8, rows[0]], [engine.x - 8, rows[0]]]);
    arrow([[parts[1].x + parts[1].w + 8, rows[1]], [engine.x - 8, rows[1]]], { head: 'both' });
    link(engine, verdict);
    arrow([[parts[2].x + parts[2].w + 8, rows[2]], [verdict.cx, rows[2]], [verdict.cx, verdict.y + verdict.h + 8]], { dashed: true });
    arrow([[verdict.x + verdict.w + 8, verdict.cy - 10], [ok.x - 8, ok.cy]]);
    arrow([[verdict.x + verdict.w + 8, verdict.cy + 10], [fail.x - 8, fail.cy]]);
  },
};
