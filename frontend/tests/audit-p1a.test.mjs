// 回归测试 P1 组1 前端纯逻辑：
//  - busySync：busy 看门狗（事件丢失自愈）+ 跨窗口同步判定
//  - noticeRouting：提醒点击路由（源已删除降级新建，不死路）
// 运行：node tests/audit-p1a.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
async function loadModule(rel, name) {
  const out = join(mkdtempSync(join(tmpdir(), 'fw-p1a-test-')), name);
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

const busy = await loadModule('src/store/busySync.ts', 'busySync.mjs');
const routing = await loadModule('src/store/noticeRouting.ts', 'noticeRouting.mjs');

let passed = 0;
const check = (name, fn) => {
  fn();
  passed += 1;
  console.log(`ok - ${name}`);
};

// --- busy 看门狗 ---
check('busy stuck: backend no chat run after grace -> clear-stuck', () => {
  assert.equal(
    busy.decideBusySync({ localBusy: true, remoteBusy: false, backendChatRunning: false, busyAgeMs: 10_000 }),
    'clear-stuck'
  );
});
check('busy grace: just sent, bell not registered yet -> keep', () => {
  assert.equal(
    busy.decideBusySync({ localBusy: true, remoteBusy: false, backendChatRunning: false, busyAgeMs: 500 }),
    'keep'
  );
});
check('busy over max: clear-stuck even if backend claims running', () => {
  assert.equal(
    busy.decideBusySync({
      localBusy: true,
      remoteBusy: false,
      backendChatRunning: true,
      busyAgeMs: busy.BUSY_MAX_MS + 1,
    }),
    'clear-stuck'
  );
});
check('busy normal running -> keep', () => {
  assert.equal(
    busy.decideBusySync({ localBusy: true, remoteBusy: false, backendChatRunning: true, busyAgeMs: 60_000 }),
    'keep'
  );
});
check('backend unknown -> keep (no guessing)', () => {
  assert.equal(
    busy.decideBusySync({ localBusy: true, remoteBusy: false, backendChatRunning: null, busyAgeMs: 60_000 }),
    'keep'
  );
});

// --- 跨窗口同步 ---
check('idle locally but other window generating -> set-remote', () => {
  assert.equal(
    busy.decideBusySync({ localBusy: false, remoteBusy: false, backendChatRunning: true, busyAgeMs: 0 }),
    'set-remote'
  );
});
check('remote busy finished -> clear-remote', () => {
  assert.equal(
    busy.decideBusySync({ localBusy: true, remoteBusy: true, backendChatRunning: false, busyAgeMs: 30_000 }),
    'clear-remote'
  );
});
check('idle everywhere -> keep', () => {
  assert.equal(
    busy.decideBusySync({ localBusy: false, remoteBusy: false, backendChatRunning: false, busyAgeMs: 0 }),
    'keep'
  );
});
check('hasBackendChatRun picks kind=chat only', () => {
  assert.equal(busy.hasBackendChatRun([{ kind: 'schedule' }, { kind: 'chat' }]), true);
  assert.equal(busy.hasBackendChatRun([{ kind: 'schedule' }]), false);
  assert.equal(busy.hasBackendChatRun([]), false);
  assert.equal(busy.hasBackendChatRun(undefined), false);
});

// --- 提醒路由 ---
check('no source -> create (dedup new analysis chat)', () => {
  assert.equal(
    routing.decideNoticeRoute({ sourceId: '', currentSessionId: 's1', knownSessionIds: new Set(['s1']) }),
    'create'
  );
});
check('source is current -> current', () => {
  assert.equal(
    routing.decideNoticeRoute({ sourceId: 's1', currentSessionId: 's1', knownSessionIds: new Set(['s1']) }),
    'current'
  );
});
check('source exists -> switch', () => {
  assert.equal(
    routing.decideNoticeRoute({
      sourceId: 's2',
      currentSessionId: 's1',
      knownSessionIds: new Set(['s1', 's2']),
    }),
    'switch'
  );
});
check('source deleted -> create-source-deleted (no dead end)', () => {
  assert.equal(
    routing.decideNoticeRoute({
      sourceId: 'gone',
      currentSessionId: 's1',
      knownSessionIds: new Set(['s1']),
    }),
    'create-source-deleted'
  );
});
check('session list unknown -> switch (do not misjudge deletion)', () => {
  assert.equal(
    routing.decideNoticeRoute({ sourceId: 's2', currentSessionId: 's1', knownSessionIds: null }),
    'switch'
  );
});

console.log(`\n${passed} passed`);
