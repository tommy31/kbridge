#!/usr/bin/env node
// Renders the kbridge diagrams to PNG files 1600 pixels wide in docs/images, cropped to the drawing, with headless Chrome.
// Usage: node render.mjs [name ...]   (no name: every diagram of diagrams.js)

import { spawnSync } from 'node:child_process';
import { accessSync, constants, mkdirSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
const OUT_DIR = resolve(HERE, '../../../docs/images');
const CHROME = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
const PROFILE_DIR = join(tmpdir(), 'kbridge-diagrams-chrome');
const FONT_FILE = join(HERE, 'fonts/Excalifont-Regular-a88b72a24fb54c9f94e3b5fdaa7481c9.woff2');
const WIDTH = 1600;
const HEIGHT = 900;
const TIMEOUT_MS = 60000;

/** Logs one line with its severity. */
function log(level, message) {
  console.log(`${level} ${message}`);
}

/** Stops the run when a file that the render needs is missing or has the wrong permissions. */
function requireAccess(path, mode, what) {
  try {
    accessSync(path, mode);
  } catch (error) {
    throw new Error(`${what} is not accessible: ${path} (${error.code})`);
  }
}

/** Returns the diagram names declared in diagrams.js. */
function declaredNames() {
  const source = readFileSync(join(HERE, 'diagrams.js'), 'utf8');
  return [...source.matchAll(/^  '([a-z0-9-]+)': \(\) => \{$/gm)].map((match) => match[1]);
}

/** Runs headless Chrome on the page of one diagram, and returns its standard output. */
function chrome(name, extraArgs, height = HEIGHT) {
  const url = `${pathToFileURL(join(HERE, 'render.html')).href}?d=${name}`;
  const result = spawnSync(CHROME, [
    '--headless=new',
    '--disable-gpu',
    '--hide-scrollbars',
    '--allow-file-access-from-files',
    '--force-device-scale-factor=1',
    `--window-size=${WIDTH},${height}`,
    '--virtual-time-budget=5000',
    `--user-data-dir=${PROFILE_DIR}`,
    ...extraArgs,
    url,
  ], { encoding: 'utf8', timeout: TIMEOUT_MS, maxBuffer: 64 * 1024 * 1024 });
  if (result.error) {
    throw new Error(`Chrome did not finish for ${name}: ${result.error.message}`);
  }
  if (result.status !== 0) {
    throw new Error(`Chrome exited with status ${result.status} for ${name}: ${result.stderr.slice(-400)}`);
  }
  return result.stdout;
}

/** Returns what the page reports for one diagram: its layout warnings, and the height of the image once cropped. */
function layout(name) {
  const dom = chrome(name, ['--dump-dom']);
  const status = dom.match(/data-status="(ok|warn)"/);
  const height = dom.match(/data-height="(\d+)"/);
  if (!status || !height) {
    throw new Error(`the page of ${name} did not finish rendering`);
  }
  const warnings = status[1] === 'ok' ? '' : dom.match(/data-warnings="([^"]*)"/)[1];
  return { warnings, height: Number(height[1]) };
}

/** Checks that a PNG file has the expected size, from its header. */
function checkSize(path, expectedHeight) {
  const header = readFileSync(path).subarray(16, 24);
  const width = header.readUInt32BE(0);
  const height = header.readUInt32BE(4);
  if (width !== WIDTH || height !== expectedHeight) {
    throw new Error(`${path} is ${width}x${height}, expected ${WIDTH}x${expectedHeight}`);
  }
}

/** Renders the requested diagrams, and returns how many have layout warnings. */
function main() {
  requireAccess(CHROME, constants.X_OK, 'Chrome');
  requireAccess(FONT_FILE, constants.R_OK, 'the Excalifont file');
  requireAccess(OUT_DIR, constants.W_OK, 'the output directory');
  mkdirSync(PROFILE_DIR, { recursive: true });

  const known = declaredNames();
  const requested = process.argv.slice(2);
  const unknown = requested.filter((name) => !known.includes(name));
  if (unknown.length) {
    throw new Error(`unknown diagram: ${unknown.join(', ')}. Known: ${known.join(', ')}`);
  }
  const names = requested.length ? requested : known;

  let withWarnings = 0;
  names.forEach((name, index) => {
    const out = join(OUT_DIR, `${name}.png`);
    const { warnings, height } = layout(name);
    chrome(name, [`--screenshot=${out}`], height);
    checkSize(out, height);
    if (warnings) {
      withWarnings += 1;
      log('WARNING', `[${index + 1}/${names.length}] ${name}: ${warnings}`);
    } else {
      log('INFO', `[${index + 1}/${names.length}] ${name}: ${out}`);
    }
  });
  return withWarnings;
}

try {
  const withWarnings = main();
  if (withWarnings) {
    log('ERROR', `${withWarnings} diagram(s) have layout warnings: fix their layout in diagrams.js`);
    process.exit(1);
  }
} catch (error) {
  log('ERROR', error.message);
  process.exit(2);
}
