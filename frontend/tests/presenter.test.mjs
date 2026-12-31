// 回归测试：presenter 投影归约与派生（审批四结局/排队打断/
// 步骤树/错误卡/revision 对账/乐观收口）。
// 运行：node tests/presenter.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-presenter-test-')), 'presenter.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [
    join(frontendDir, 'src/lib/presenter.ts'),
    '--bundle',
    '--format=esm',
    '--platform=browser',
    `--alias:@=${join(frontendDir, 'src')}`,
    `--outfile=${out}`,
  ],
  { stdio: 'inherit' }
);
const P = await import(pathToFileURL(out).href);

let passed = 0;
const check = (name, fn) => {
  fn();
  passed += 1;
  console.log(`ok - ${name}`);
};

const approval = (id, status, extra = {}) => ({
  id,
  kind: 'tool',
  tool_name: 'write_file',
  title: 'write_file',
  status,
  requested_at: '2026-12-31T00:00:00Z',
  ...extra,
});
const patch = (revision, entity, item) => ({
  view_id: 'chat',
  patches: [{ revision, op: 'upsert', entity, id: item.id, [entity]: item }],
});

check('approval queue derives head + four outcomes remove from pending', () => {
  let st = P.emptyPresenterState;
  st = P.applyPresenterEnvelope(st, patch(1, 'approval', approval('cfm_1', 'pending'))).state;
  st = P.applyPresenterEnvelope(st, {
    view_id: 'background',
    patches: [{ revision: 1, op: 'upsert', entity: 'approval', id: 'cfm_2', approval: approval('cfm_2', 'pending', { requested_at: '2026-12-31T00:01:00Z' }) }],
  }).state;
  assert.deepEqual(P.pendingApprovals(st).map((a) => a.id), ['cfm_1', 'cfm_2']);
  for (const [rev, status] of [[2, 'approved'], [3, 'rejected']]) {
    st = P.applyPresenterEnvelope(st, patch(rev, 'approval', approval('cfm_1', status))).state;
    assert.equal(P.pendingApprovals(st).some((a) => a.id === 'cfm_1'), false);
  }
  st = P.applyPresenterEnvelope(st, {
    view_id: 'background',
    patches: [{ revision: 2, op: 'upsert', entity: 'approval', id: 'cfm_2', approval: approval('cfm_2', 'timed_out') }],
  }).state;
  assert.equal(P.pendingApprovals(st).length, 0);
});

check('stale patch ignored, gap reported', () => {
  let st = P.applyPresenterEnvelope(P.emptyPresenterState, patch(5, 'approval', approval('a', 'pending'))).state;
  const stale = P.applyPresenterEnvelope(st, patch(5, 'approval', approval('a', 'approved')));
  assert.equal(stale.state, st);
  assert.equal(P.pendingApprovals(stale.state).length, 1);
  const gap = P.applyPresenterEnvelope(st, patch(8, 'approval', approval('a', 'approved')));
  assert.equal(gap.gap, true);
});

check('queue state: waiting/deferred/steered from projection', () => {
  let st = P.emptyPresenterState;
  const q = (id, mode, status) => ({ id, mode, status });
  st = P.applyPresenterEnvelope(st, patch(1, 'queued', q('q1', 'followup', 'queued'))).state;
  st = P.applyPresenterEnvelope(st, patch(2, 'queued', q('q2', 'preempt', 'queued'))).state;
  assert.deepEqual(P.queueState(st), { queuedCount: 2, queuedDeferred: 0, steered: true });
  st = P.applyPresenterEnvelope(st, patch(3, 'queued', q('q2', 'preempt', 'consumed'))).state;
  st = P.applyPresenterEnvelope(st, patch(4, 'queued', q('q1', 'followup', 'deferred'))).state;
  assert.deepEqual(P.queueState(st), { queuedCount: 1, queuedDeferred: 1, steered: false });
});

check('steps + error card + contents sidecar payload mapping', () => {
  let st = P.emptyPresenterState;
  st = P.applyPresenterEnvelope(st, {
    view_id: 'chat',
    patches: [
      { revision: 1, op: 'upsert', entity: 'step', id: 'step-0', step: { id: 'step-0', title: '调研', status: 'done' } },
      { revision: 1, op: 'upsert', entity: 'step', id: 'step-1', step: { id: 'step-1', title: '实现', status: 'in_progress' } },
    ],
  }).state;
  assert.deepEqual(P.liveSteps(st), [
    { title: '调研', status: 'done' },
    { title: '实现', status: 'in_progress' },
  ]);
  st = P.applyPresenterEnvelope(st, {
    ...patch(2, 'error', {
      id: 'err_chat_1', category: 'connection', title: '连不上模型服务',
      suggestion: '检查网络后重试', retryable: true, status: 'active',
    }),
    contents: { err_chat_1: { detail: 'dial tcp refused' } },
  }).state;
  assert.equal(P.activeError(st).title, '连不上模型服务');
  assert.equal(st.contents.err_chat_1.detail, 'dial tcp refused');

  const payload = P.toConfirmPayload(
    approval('cfm_9', 'pending', { risk_tier: 'L2_CRITICAL', expires_at: '2026-12-31T00:02:00Z' }),
    { arguments: '{"path":"x"}', background: true }
  );
  assert.equal(payload.confirm_id, 'cfm_9');
  assert.equal(payload.arguments, '{"path":"x"}');
  assert.equal(payload.background, true);
  assert.equal(typeof payload.expires_at, 'number');
});

check('optimistic approval patch resolves then restores', () => {
  let st = P.applyPresenterEnvelope(P.emptyPresenterState, patch(1, 'approval', approval('cfm_1', 'pending'))).state;
  const head = P.pendingApprovals(st)[0];
  st = P.applyPresenterEnvelope(st, P.optimisticApprovalPatch(st, head, 'approved')).state;
  assert.equal(P.pendingApprovals(st).length, 0);
  st = P.applyPresenterEnvelope(st, P.optimisticApprovalPatch(st, head, 'pending')).state;
  assert.equal(P.pendingApprovals(st).length, 1);
});

console.log(`\n${passed} presenter checks passed`);
