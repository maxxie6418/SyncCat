// Compile the existing vector logo into the Windows executable resource.
// Run after installing frontend dependencies. No browser needed at app runtime.
import { readFile, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import assert from 'node:assert/strict';

const require = createRequire(new URL('../frontend/package.json', import.meta.url));
const { chromium } = require('playwright-core');
const source = await readFile(new URL('../frontend/src/assets/synccat-logo.svg', import.meta.url), 'utf8');
const sizes = [16, 20, 24, 28, 32, 36, 40, 44, 48, 56, 60, 64, 72, 80, 96, 128, 256];
const browser = await chromium.launch({ channel: 'chrome' });
try {
  const page = await browser.newPage();
  const directory = Buffer.alloc(6 + 16 * sizes.length);
  directory.writeUInt16LE(1, 2);
  directory.writeUInt16LE(sizes.length, 4);
  const parts = [directory];
  let offset = directory.length;
  for (const [index, size] of sizes.entries()) {
    const url = await page.evaluate(async ({ source, size }) => {
      const svg = new DOMParser().parseFromString(source, 'image/svg+xml').documentElement;
      // Fill the taskbar slot. Leave a little more breathing room at folder sizes.
      const compact = size <= 40;
      svg.setAttribute('viewBox', compact ? '9.375 9.375 45.25 45.25' : '8 8 48 48');
      svg.setAttribute('stroke-width', compact ? '5.3' : '4.5');
      // Preserve visible gaps at the forehead and jaw after thickening.
      const left = svg.querySelector('path');
      left.setAttribute('d', left.getAttribute('d').replace('M24 21', 'M22.8 20.07').replace('H35.5', 'H35'));
      const image = new Image();
      svg.setAttribute('width', size);
      svg.setAttribute('height', size);
      image.src = 'data:image/svg+xml,' + encodeURIComponent(new XMLSerializer().serializeToString(svg));
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = size;
      const ctx = canvas.getContext('2d');
      ctx.drawImage(image, 0, 0);
      return canvas.toDataURL();
    }, { source, size });
    const png = Buffer.from(url.split(',')[1], 'base64');
    assert.equal(png.readUInt32BE(16), size);
    assert.equal(png.readUInt32BE(20), size);
    const entry = 6 + index * 16;
    directory[entry] = directory[entry + 1] = size % 256;
    directory.writeUInt16LE(1, entry + 4);
    directory.writeUInt16LE(32, entry + 6);
    directory.writeUInt32LE(png.length, entry + 8);
    directory.writeUInt32LE(offset, entry + 12);
    parts.push(png);
    offset += png.length;
  }
  await writeFile(new URL('../desktop/src-tauri/icons/icon.ico', import.meta.url), Buffer.concat(parts));
} finally {
  await browser.close();
}
