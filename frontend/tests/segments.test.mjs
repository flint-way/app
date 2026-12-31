import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';
const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-seg-test-')), 'segments.mjs');
execFileSync(join(frontendDir, 'node_modules/.bin/esbuild'),
  [join(frontendDir, 'src/lib/segments.ts'), '--bundle', '--format=esm', '--platform=browser',
   `--alias:@=${join(frontendDir, 'src')}`, `--outfile=${out}`], { stdio: 'inherit' });
const S = await import(pathToFileURL(out).href);
let passed = 0;
const check = (n, fn) => { fn(); passed += 1; console.log(`ok - ${n}`); };

check('reasoning/text/tool interleave in arrival order', () => {
  let segs;
  segs = S.appendTextSegment(segs, 'reasoning', '先想');
  segs = S.appendTextSegment(segs, 'reasoning', '一下');
  segs = S.appendTextSegment(segs, 'text', '我先查一下。');
  segs = S.appendToolSegment(segs, 'g1');
  segs = S.appendTextSegment(segs, 'reasoning', '查到了，再想');
  segs = S.appendTextSegment(segs, 'text', '结论是…');
  assert.deepEqual(segs.map((s) => s.kind), ['reasoning', 'text', 'tool', 'reasoning', 'text']);
  assert.equal(segs[0].text, '先想一下');
});

check('same tool group occupies one segment, position fixed', () => {
  let segs = S.appendToolSegment(undefined, 'g1');
  segs = S.appendTextSegment(segs, 'text', 'x');
  segs = S.appendToolSegment(segs, 'g1');
  assert.equal(segs.length, 2);
  assert.equal(segs[0].groupKey, 'g1');
});

check('empty text is no-op', () => {
  assert.deepEqual(S.appendTextSegment(undefined, 'text', ''), []);
});
check('groupProcessSegments merges reasoning+tool, text separates', () => {
  const blocks = S.groupProcessSegments([
    {kind:'reasoning',text:'a'},{kind:'tool',groupKey:'g1'},{kind:'reasoning',text:'b'},
    {kind:'text',text:'回复'},{kind:'tool',groupKey:'g2'},{kind:'text',text:'结论'}]);
  assert.deepEqual(blocks.map(b=>b.kind), ['process','text','process','text']);
  assert.equal(blocks[0].reasoningCount,2); assert.equal(blocks[0].toolCount,1);
});
console.log(`segments: ${passed} passed`);
