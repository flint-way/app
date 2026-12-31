// 回归测试：自动反问后台静默评估——明确直发、模糊出卡、
// 超时/失败自动直发、迟到结果作废、多条串行保序。
// 运行：node tests/interview-assess.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-assess-test-')), 'interviewAssess.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [
    join(frontendDir, 'src/lib/interviewAssess.ts'),
    '--bundle',
    '--format=esm',
    '--platform=browser',
    `--alias:@=${join(frontendDir, 'src')}`,
    `--outfile=${out}`,
  ],
  { stdio: 'inherit' }
);
const A = await import(pathToFileURL(out).href);

let passed = 0;
const check = async (name, fn) => {
  await fn();
  passed += 1;
  console.log(`ok - ${name}`);
};
const delay = (ms, value) => new Promise((r) => setTimeout(() => r(value), ms));

await check('timeout budget is 3s, assess never blocks send long', () => {
  assert.equal(A.ASSESS_TIMEOUT_MS, 3_000);
});

await check('clear task -> direct', async () => {
  const outcome = await A.runAssess(async () => ({ decision: 'direct' }), 50);
  assert.deepEqual(outcome, { kind: 'direct' });
});

await check('vague task -> interview card', async () => {
  const outcome = await A.runAssess(
    async () => ({ decision: 'interview', interview_id: 'iv_1' }),
    50
  );
  assert.equal(outcome.kind, 'interview');
  assert.equal(outcome.response.interview_id, 'iv_1');
});

await check('interview without id -> direct (no empty card)', async () => {
  const outcome = await A.runAssess(async () => ({ decision: 'interview' }), 50);
  assert.deepEqual(outcome, { kind: 'direct' });
});

await check('timeout -> auto direct, late interview ignored', async () => {
  const outcome = await A.runAssess(
    () => delay(60, { decision: 'interview', interview_id: 'iv_late' }),
    10
  );
  assert.deepEqual(outcome, { kind: 'direct' });
});

await check('assess failure -> auto direct, never throws', async () => {
  const outcome = await A.runAssess(async () => {
    throw new Error('model down');
  }, 50);
  assert.deepEqual(outcome, { kind: 'direct' });
});

await check('serial queue preserves send order, failure does not jam', async () => {
  const q = A.createSerialQueue();
  const order = [];
  const first = q.enqueue(async () => {
    await delay(30);
    order.push('first');
  });
  const bad = q.enqueue(async () => {
    order.push('bad');
    throw new Error('boom');
  });
  const third = q.enqueue(async () => {
    order.push('third');
  });
  await first;
  await assert.rejects(bad);
  await third;
  assert.deepEqual(order, ['first', 'bad', 'third']);
});

console.log(`interview-assess: ${passed} passed`);

await check('needsAssess: clear tasks send immediately, no assess', () => {
  for (const s of [
    '你好', '杭州明天天气怎么样？', '把 report.md 里的标题改成周报',
    '帮我查一下 C:\\Users\\me\\a.txt 的内容', '总结 https://example.com/a 这篇文章',
    '写一个贪吃蛇游戏，用方向键控制，分数显示在右上角，撞墙结束并可重开，画面用深色主题',
    '提醒我明天下午3点开会', '这段代码为什么报错？',
  ]) assert.equal(A.needsAssess(s), false, s);
});

await check('needsAssess: vague or high-risk tasks assess first', () => {
  for (const s of ['帮我做个应用', '优化一下', '随便弄一下吧', '删除所有旧文件', '把钱转账给张三']) {
    assert.equal(A.needsAssess(s), true, s);
  }
});
