// 回归测试：审批队列（ask 单槽改队列、中间态过滤、提交失败恢复/404 不恢复）。
// 运行：node tests/approval-queue.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-approval-test-')), 'approvalQueue.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [
    join(frontendDir, 'src/store/approvalQueue.ts'),
    '--bundle',
    '--format=esm',
    '--platform=browser',
    `--alias:@=${join(frontendDir, 'src')}`,
    `--outfile=${out}`,
  ],
  { stdio: 'inherit' }
);
const q = await import(pathToFileURL(out).href);

let passed = 0;
const check = (name, fn) => {
  fn();
  passed += 1;
  console.log(`ok - ${name}`);
};
const idOf = (x) => x.ask_id;

// ask 队列：后来的提问排队不覆盖先前的，队首处理完露出下一条
check('ask queue keeps order, no overwrite', () => {
  let queue = [];
  queue = q.enqueueApproval(queue, { ask_id: 'ask_1', questions: [{ question: '一' }] }, idOf);
  queue = q.enqueueApproval(queue, { ask_id: 'ask_2', questions: [{ question: '二' }] }, idOf);
  assert.deepEqual(queue.map(idOf), ['ask_1', 'ask_2']);
  queue = q.removeApproval(queue, 'ask_1', idOf);
  assert.equal(queue[0].ask_id, 'ask_2');
});

// 双投去重（stream + 后台广播同一审批只出一张卡）
check('enqueue dedups same id', () => {
  const a = { ask_id: 'ask_1' };
  const queue = q.enqueueApproval([a], { ask_id: 'ask_1' }, idOf);
  assert.equal(queue.length, 1);
});

// 过滤无 ask_id 的中间态事件 / 空问题
check('invalid ask payloads filtered', () => {
  assert.equal(q.isValidAskPayload({ questions: [{ question: 'x' }] }), false);
  assert.equal(q.isValidAskPayload({ ask_id: '', questions: [{ question: 'x' }] }), false);
  assert.equal(q.isValidAskPayload({ ask_id: 'ask_1', questions: [] }), false);
  assert.equal(q.isValidAskPayload(null), false);
  assert.equal(q.isValidAskPayload({ ask_id: 'ask_1', questions: [{ question: 'x' }] }), true);
  assert.equal(q.isValidConfirmPayload({}), false);
  assert.equal(q.isValidConfirmPayload({ confirm_id: 'cfm_1' }), true);
});

// 提交失败恢复到队首；404/已过期不恢复
check('restore front on submit failure, not on 404/expired', () => {
  const a = { ask_id: 'ask_1' };
  const b = { ask_id: 'ask_2' };
  assert.deepEqual(q.restoreApprovalFront([b], a, idOf).map(idOf), ['ask_1', 'ask_2']);
  assert.deepEqual(q.restoreApprovalFront([a, b], a, idOf).map(idOf), ['ask_1', 'ask_2']);

  const now = 1_000_000;
  assert.equal(q.shouldRestoreApproval(new Error('网络错误'), now + 60_000, now), true);
  const notFound = Object.assign(new Error('审批请求已过期或不存在'), { status: 404 });
  assert.equal(q.shouldRestoreApproval(notFound, now + 60_000, now), false);
  assert.equal(q.shouldRestoreApproval(new Error('审批请求已过期或不存在'), undefined, now), false);
  assert.equal(q.shouldRestoreApproval(new Error('网络错误'), now - 1, now), false);
  assert.equal(q.shouldRestoreApproval(new Error('网络错误'), undefined, now), true);
});

// 过期摘卡：remove 不存在 id 返回原引用（不误报已摘）
check('removeApproval identity when absent', () => {
  const queue = [{ ask_id: 'ask_1' }];
  assert.equal(q.removeApproval(queue, 'ask_x', idOf), queue);
  assert.deepEqual(q.removeApproval(queue, 'ask_1', idOf), []);
});

console.log(`\n${passed} passed`);
