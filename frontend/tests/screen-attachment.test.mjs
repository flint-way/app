// 回归测试：pc_screen_inspect 截屏结果 → 对话附件解析（截屏直接问）。
// 运行：node tests/screen-attachment.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-screen-att-')), 'screenAttachment.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [join(frontendDir, 'src/lib/screenAttachment.ts'), '--bundle', '--format=esm', `--outfile=${out}`],
  { stdio: 'inherit' }
);
const { parseScreenAttachment } = await import(pathToFileURL(out).href);

let passed = 0;
const check = (name, fn) => {
  fn();
  passed += 1;
  console.log(`ok - ${name}`);
};

check('attachment 字段优先', () => {
  const detail = JSON.stringify({
    path: 'C:\\Temp\\flintway-screen-1.png',
    mime: 'image/png',
    attachment: { path: 'C:\\Temp\\flintway-screen-1.png', name: 'flintway-screen-1.png', mime: 'image/png', type: 'image' },
  });
  assert.deepEqual(parseScreenAttachment(detail), {
    path: 'C:\\Temp\\flintway-screen-1.png',
    name: 'flintway-screen-1.png',
  });
});

check('旧结果 path+mime 兜底', () => {
  const detail = JSON.stringify({ path: '/tmp/flintway-screen-2.png', mime: 'image/png', width: 1920 });
  assert.deepEqual(parseScreenAttachment(detail), {
    path: '/tmp/flintway-screen-2.png',
    name: 'flintway-screen-2.png',
  });
});

check('非截屏结果返回 null', () => {
  assert.equal(parseScreenAttachment(JSON.stringify({ title: '微信', process: 'WeChat' })), null);
  assert.equal(parseScreenAttachment('not json'), null);
  assert.equal(parseScreenAttachment(''), null);
  assert.equal(parseScreenAttachment(undefined), null);
  assert.equal(parseScreenAttachment(JSON.stringify({ path: '/tmp/x.txt', mime: 'text/plain' })), null);
});

console.log(`screen-attachment: ${passed} passed`);
