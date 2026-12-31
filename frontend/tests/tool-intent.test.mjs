// 回归测试：P0 补齐工具（clipboard/open_target/pc_file_batch/notify）
// 在对话步骤里的人话摘要，不得退回原始工具名。
// 运行：node tests/tool-intent.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-tool-intent-test-')), 'toolIntent.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [join(frontendDir, 'src/lib/toolIntent.ts'), '--bundle', '--format=esm', `--outfile=${out}`],
  { stdio: 'inherit' }
);
const { formatToolIntent } = await import(pathToFileURL(out).href);

let passed = 0;
const check = (name, fn) => {
  fn();
  passed += 1;
  console.log(`ok - ${name}`);
};

check('clipboard read/write 人话摘要', () => {
  assert.equal(formatToolIntent('clipboard', '{"action":"read"}').verb, '读取剪贴板');
  const w = formatToolIntent('clipboard', '{"action":"write","text":"你好"}');
  assert.equal(w.verb, '写入剪贴板');
  assert.equal(w.target, '你好');
});

check('open_target 人话摘要', () => {
  const r = formatToolIntent('open_target', '{"target":"https://example.com"}');
  assert.equal(r.verb, '打开文件/链接');
  assert.equal(r.target, 'https://example.com');
});

check('pc_file_batch 三阶段人话摘要', () => {
  assert.match(formatToolIntent('pc_file_batch', '{"phase":"preview","dir":"D:/Downloads"}').summary, /预览/);
  assert.match(formatToolIntent('pc_file_batch', '{"phase":"apply","op_id":"batch_1"}').summary, /执行/);
  assert.match(formatToolIntent('pc_file_batch', '{"phase":"undo","op_id":"batch_1"}').summary, /撤回/);
});

check('notify 人话摘要', () => {
  const r = formatToolIntent('notify', '{"title":"构建完成"}');
  assert.equal(r.verb, '发送通知');
  assert.equal(r.target, '构建完成');
});

console.log(`\n${passed} passed`);
