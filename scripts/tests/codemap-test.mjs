#!/usr/bin/env node
// codemap-test.mjs — .slim/codemap.json хранит относительный корень:
// генерация из двух разных каталогов даёт одинаковый metadata.root и не
// публикует абсолютный путь рабочей копии.
import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { cmdInit, cmdUpdate } from '../codemap.mjs';

const work = mkdtempSync(path.join(tmpdir(), 'mcprig-codemap-test-'));
try {
  const roots = [];
  for (const name of ['one', 'two']) {
    const dir = path.join(work, name);
    mkdirSync(dir);
    writeFileSync(path.join(dir, 'sample.txt'), 'x\n');
    const rc = cmdInit({ root: dir, include: ['*.txt'] });
    assert.equal(rc, 0, `cmdInit в ${dir}`);
    const state = JSON.parse(readFileSync(path.join(dir, '.slim', 'codemap.json'), 'utf8'));
    assert.equal(state.metadata.root, '.', `root в ${dir}`);
    const raw = readFileSync(path.join(dir, '.slim', 'codemap.json'), 'utf8');
    assert.ok(!raw.includes(dir) && !raw.includes(work), 'state содержит абсолютный путь');
    roots.push(state.metadata.root);
  }
  assert.equal(roots[0], roots[1], 'root зависит от каталога генерации');

  const one = path.join(work, 'one');
  writeFileSync(path.join(one, 'other.txt'), 'y\n');
  assert.equal(cmdUpdate({ root: one }), 0, 'cmdUpdate');
  const updated = JSON.parse(readFileSync(path.join(one, '.slim', 'codemap.json'), 'utf8'));
  assert.equal(updated.metadata.root, '.', 'cmdUpdate потерял относительный root');
  assert.ok(!readFileSync(path.join(one, '.slim', 'codemap.json'), 'utf8').includes(one), 'update записал абсолютный путь');
  console.log('codemap-test: PASS');
} finally {
  rmSync(work, { recursive: true, force: true });
}
