// 回归测试 P2 前端/设置组纯逻辑：
//  - apiError：非 2xx 错误体透传（status/code/hint）、异常响应体抛错不伪装空数据
//  - interviewGuard：已放弃/结束的访谈迟到结果作废，不复活卡片
//  - pickFolder：原生取消不回退工作区弹窗，仅无原生桥才回退
//  - runGuard：「立即运行」同任务防重复触发
// 运行：node tests/audit-p2a.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
async function loadModule(rel, name) {
  const out = join(mkdtempSync(join(tmpdir(), 'fw-p2a-test-')), name);
  execFileSync(
    join(frontendDir, 'node_modules/.bin/esbuild'),
    [
      join(frontendDir, rel),
      '--bundle',
      '--format=esm',
      '--platform=browser',
      `--alias:@=${join(frontendDir, 'src')}`,
      `--outfile=${out}`,
    ],
    { stdio: 'inherit' }
  );
  return import(pathToFileURL(out).href);
}

const apiError = await loadModule('src/lib/apiError.ts', 'apiError.mjs');
const guard = await loadModule('src/store/interviewGuard.ts', 'interviewGuard.mjs');
const pick = await loadModule('src/lib/pickFolder.ts', 'pickFolder.mjs');
const run = await loadModule('src/lib/runGuard.ts', 'runGuard.mjs');

let passed = 0;
const check = (name, fn) => {
  fn();
  passed += 1;
  console.log(`ok - ${name}`);
};

// --- api 错误透传 ---
check('non-2xx body passthrough: status/code/hint/detail', () => {
  const err = apiError.parseApiError(
    new Error(
      'HTTP 502: 上游失败\n{"error":"上游失败","error_code":"upstream_down","error_hint":"检查网络","error_detail":"dial timeout"}'
    )
  );
  assert.equal(err.status, 502);
  assert.equal(err.message, '上游失败');
  assert.equal(err.code, 'upstream_down');
  assert.equal(err.hint, '检查网络');
  assert.equal(err.detail, 'dial timeout');
  assert.match(apiError.apiErrorText(err), /上游失败.*检查网络/);
});
check('plain HTTP error without body still parses status (404 approval expiry)', () => {
  const err = apiError.parseApiError(new Error('HTTP 404: 审批已过期'));
  assert.equal(err.status, 404);
  assert.equal(err.message, '审批已过期');
});
check('malformed 2xx body throws instead of fake empty data', () => {
  assert.throws(() => apiError.parseApiBody('<html>proxy error</html>'), /无法解析/);
  assert.deepEqual(apiError.parseApiBody(''), {});
  assert.deepEqual(apiError.parseApiBody('{"a":1}'), { a: 1 });
});

// --- 访谈迟到结果 ---
check('late interview result after dismiss is void', () => {
  const g = new guard.InterviewGuard();
  g.begin('iv1');
  const token = g.capture('iv1');
  g.end(); // 用户放弃
  assert.equal(g.isCurrent(token, 'iv1'), false);
});
check('new interview invalidates old in-flight token', () => {
  const g = new guard.InterviewGuard();
  g.begin('iv1');
  const old = g.capture('iv1');
  g.begin('iv2');
  assert.equal(g.isCurrent(old, 'iv1'), false);
  assert.equal(g.isCurrent(g.capture('iv2'), 'iv2'), true);
  assert.equal(g.capture('iv1'), null);
});

// --- pickFolder 取消 ---
check('native cancel does not fall back to workspace modal', () => {
  assert.deepEqual(pick.decidePickFolder(true, { ok: true, path: '', cancelled: true }), {
    kind: 'cancelled',
  });
  assert.deepEqual(pick.decidePickFolder(true, { ok: false, error: 'boom' }), {
    kind: 'cancelled',
  });
  assert.deepEqual(pick.decidePickFolder(true, null), { kind: 'cancelled' });
});
check('only missing native bridge falls back; picked path wins', () => {
  assert.deepEqual(pick.decidePickFolder(false, null), { kind: 'fallback' });
  assert.deepEqual(pick.decidePickFolder(true, { ok: true, path: '/tmp/x' }), {
    kind: 'path',
    path: '/tmp/x',
  });
});

// --- 立即运行防重 ---
check('run guard rejects concurrent same task, allows others and after release', () => {
  const r = new run.RunGuard();
  assert.equal(r.tryAcquire('a'), true);
  assert.equal(r.tryAcquire('a'), false);
  assert.equal(r.tryAcquire('b'), true);
  r.release('a');
  assert.equal(r.tryAcquire('a'), true);
});

console.log(`\n${passed} checks passed`);
