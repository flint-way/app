// 回归测试：乐观气泡立即上屏、确认对账不重复、反问不双气泡、
// 排队事件逐条匹配、历史加载不冲掉 pending。
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-opt-test-')), 'optimistic.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [join(frontendDir, 'src/lib/optimistic.ts'), '--bundle', '--format=esm',
   '--platform=browser', `--alias:@=${join(frontendDir, 'src')}`, `--outfile=${out}`],
  { stdio: 'inherit' }
);
const O = await import(pathToFileURL(out).href);
let passed = 0;
const check = (name, fn) => { fn(); passed += 1; console.log(`ok - ${name}`); };
const users = (es) => es.filter((e) => e.kind === 'user');

check('optimistic entry is pending user bubble', () => {
  const e = O.makeOptimisticEntry('u1', '你好', [], 1);
  assert.equal(e.data.pending, true);
  assert.equal(e.data.content, '你好');
});

check('direct confirm turns pending off, no duplicate', () => {
  let es = [O.makeOptimisticEntry('u1', '做个表', [], 1)];
  es = O.confirmOptimistic(es, 'u1');
  assert.equal(users(es).length, 1);
  assert.equal(es[0].data.pending, false);
  assert.equal(es[0].data.reconciled, true);
});

check('interview card confirm keeps bubble matchable for abandon-queue', () => {
  let es = [O.makeOptimisticEntry('u1', '帮我规划旅行', [], 1)];
  es = O.confirmOptimistic(es, 'u1', { reconciled: false });
  assert.equal(es[0].data.pending, false);
  const rec = O.reconcilePendingByContent(es, '帮我规划旅行');
  assert.equal(rec.matched, true);
  assert.equal(users(rec.entries).length, 1);
});

check('queued same-content twice reconciles one by one', () => {
  let es = [
    O.makeOptimisticEntry('u1', '继续', [], 1),
    O.makeOptimisticEntry('u2', '继续', [], 2),
  ];
  let rec = O.reconcilePendingByContent(es, '继续');
  assert.equal(rec.matched, true);
  es = rec.entries;
  assert.equal(es[0].data.reconciled, true);
  assert.equal(es[1].data.pending, true);
  rec = O.reconcilePendingByContent(es, '继续');
  assert.equal(rec.matched, true);
  assert.equal(users(rec.entries).length, 2);
  rec = O.reconcilePendingByContent(rec.entries, '继续');
  assert.equal(rec.matched, false);
});

check('remove optimistic on failure/dismiss, history untouched', () => {
  const hist = [{ kind: 'user', data: { id: 'h1', content: '旧', attachments: [], turnIndex: 1 } }];
  let es = [...hist, O.makeOptimisticEntry('u1', '新', [], 2)];
  es = O.removeOptimistic(es, 'u1');
  assert.deepEqual(es, hist);
  assert.equal(O.removeOptimistic(hist, 'h1').length, 1);
});

check('history merge keeps pending not yet recorded', () => {
  const hist = [{ kind: 'user', data: { id: 'h1', content: '旧', attachments: [], turnIndex: 1 } }];
  const cur = [...hist, O.makeOptimisticEntry('u1', '评估中', [], 2)];
  const merged = O.mergePendingIntoHistory(hist, cur);
  assert.equal(users(merged).length, 2);
  assert.equal(merged[1].data.pending, true);
});

check('history merge drops pending already recorded', () => {
  const hist = [{ kind: 'user', data: { id: 'h1', content: '你好', attachments: [], turnIndex: 1 } }];
  const cur = [O.makeOptimisticEntry('u1', '你好', [], 1)];
  assert.equal(users(O.mergePendingIntoHistory(hist, cur)).length, 1);
});

console.log(`optimistic: ${passed} passed`);

check('retry resets same assistant entry, no new user bubble', () => {
  const es = [
    O.makeOptimisticEntry('u1', 'retry', [], 1),
    { kind: 'assistant', data: { id: 'a1', promptForRetry: 'retry', reasoning: 'x', content: '', toolGroups: [{}], retries: [], status: 'error', error: '已有对话正在生成中', startedAt: 1, finishedAt: 2 } },
  ];
  const { entries, found } = O.resetAssistantForRetry(es, 'a1', 'retry', 99);
  assert.equal(found, true);
  assert.equal(entries.length, 2);
  assert.equal(users(entries).length, 1);
  assert.equal(entries[1].data.status, 'streaming');
  assert.equal(entries[1].data.error, undefined);
  assert.equal(entries[1].data.startedAt, 99);
});

check('retry unknown entry is no-op, never falls back to new turn', () => {
  const es = [O.makeOptimisticEntry('u1', 'hi', [], 1)];
  const { entries, found } = O.resetAssistantForRetry(es, 'missing', 'hi', 99);
  assert.equal(found, false);
  assert.equal(entries, es);
});

const asst = (id, over = {}) => ({
  kind: 'assistant',
  data: { id, reasoning: '', content: '', toolGroups: [], retries: [], status: 'streaming', startedAt: 1000, ...over },
});

check('new turn finalizes prior streaming thinking, no residual spinner', () => {
  const es = [asst('a1'), { kind: 'user', data: { id: 'u2', content: '下一条', attachments: [], turnIndex: 2 } }, asst('a2')];
  const out = O.finalizeStreamingTurns(es, { exceptId: 'a2', outcome: 'superseded', now: 5000 });
  assert.equal(out[0].data.status, 'aborted'); // 空回合不记 done，避免误报空响应错误卡
  assert.equal(out[0].data.finishedAt, 5000);
  assert.equal(out[2].data.status, 'streaming');
});

check('superseded turn with content/tool closes as done and tool spinner stops', () => {
  const es = [asst('a1', { content: '已回复一半', toolGroups: [{ key: 'k', name: 'search', calls: [{ id: 'c1', name: 'search', arguments: '{}', phase: 'start', brief: '', startedAt: 2000 }] }] })];
  const out = O.finalizeStreamingTurns(es, { outcome: 'superseded', now: 5000 });
  assert.equal(out[0].data.status, 'done');
  assert.equal(out[0].data.toolGroups[0].calls[0].phase, 'done');
  assert.equal(out[0].data.toolGroups[0].calls[0].durationMs, 3000);
});

check('preempt finalizes all prior streaming as interrupted, terminal untouched', () => {
  const es = [asst('a0', { status: 'done', content: '旧' }), asst('a1', { content: 'x' }), asst('a2')];
  const out = O.finalizeStreamingTurns(es, { outcome: 'aborted', interrupted: true, now: 9000 });
  assert.equal(out[0].data.status, 'done');
  assert.equal(out[1].data.status, 'aborted');
  assert.equal(out[1].data.interrupted, true);
  assert.equal(out[2].data.status, 'aborted');
  assert.equal(out.filter((e) => e.data.status === 'streaming').length, 0);
});
