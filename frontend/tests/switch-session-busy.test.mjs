// 回归测试：busy 时切换对话不能静默无反应（左栏点击 / 铃铛跳转共用 switchSession）。
// 前端无测试框架，这里用 esbuild 把 workbenchStore 打包后直接测导出的
// stopGenerationBeforeSwitch 纯逻辑。运行：node tests/switch-session-busy.test.mjs
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-switch-test-')), 'workbenchStore.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [
    join(frontendDir, 'src/store/workbenchStore.tsx'),
    '--bundle',
    '--format=esm',
    '--platform=browser',
    `--alias:@=${join(frontendDir, 'src')}`,
    `--outfile=${out}`,
  ],
  { stdio: 'inherit' }
);
const { stopGenerationBeforeSwitch } = await import(pathToFileURL(out).href);
assert.equal(typeof stopGenerationBeforeSwitch, 'function');

let passed = 0;
const check = async (name, fn) => {
  await fn();
  passed += 1;
  console.log(`ok - ${name}`);
};

// 1) 没在生成：直接放行，不调 stop
await check('idle: no stop call', async () => {
  let stops = 0;
  const outcome = await stopGenerationBeforeSwitch({
    isBusy: () => false,
    stopStream: async () => { stops += 1; },
  });
  assert.equal(outcome, 'idle');
  assert.equal(stops, 0);
});

// 2) 生成中，stop 后 busy 清除（chat:done 到达）：stopped
await check('busy -> stop clears busy: stopped', async () => {
  let busy = true;
  const outcome = await stopGenerationBeforeSwitch({
    isBusy: () => busy,
    stopStream: async () => { busy = false; },
    hasBackendChatRun: async () => true,
  });
  assert.equal(outcome, 'stopped');
});

// 3) busy 卡死（chat:done 丢失），后端铃铛已无 chat 运行：立即 forced 放行，不等超时
await check('busy stuck + no backend chat run: forced immediately', async () => {
  const t0 = Date.now();
  const outcome = await stopGenerationBeforeSwitch({
    isBusy: () => true,
    stopStream: async () => {},
    hasBackendChatRun: async () => false,
    timeoutMs: 5000,
  });
  assert.equal(outcome, 'forced');
  assert.ok(Date.now() - t0 < 1000, 'should not wait for timeout');
});

// 4) busy 卡死且后端状态查不到：超时后 forced 放行（点击永不被吞）
await check('busy stuck + backend unknown: forced after timeout', async () => {
  const outcome = await stopGenerationBeforeSwitch({
    isBusy: () => true,
    stopStream: async () => {},
    hasBackendChatRun: async () => null,
    timeoutMs: 120,
    pollMs: 20,
  });
  assert.equal(outcome, 'forced');
});

// 5) 后端还有 chat 运行，busy 在等待期间清除：stopped
await check('busy clears while polling: stopped', async () => {
  let busy = true;
  setTimeout(() => { busy = false; }, 60);
  const outcome = await stopGenerationBeforeSwitch({
    isBusy: () => busy,
    stopStream: async () => {},
    hasBackendChatRun: async () => true,
    timeoutMs: 2000,
    pollMs: 20,
  });
  assert.equal(outcome, 'stopped');
});

// 6) stop 接口抛错也不能吞点击：继续自愈判定
await check('stop throws + stuck busy: still forced', async () => {
  const outcome = await stopGenerationBeforeSwitch({
    isBusy: () => true,
    stopStream: async () => { throw new Error('bridge down'); },
    hasBackendChatRun: async () => false,
  });
  assert.equal(outcome, 'forced');
});

console.log(`\n${passed} passed`);
