// 回归测试 阶段3 api 拆分：
//  - lib/api 按域拆文件后，index 合并的 api 方法集与拆分前一致（174 个）
//  - request(method, path, body) 收口：method/path/body 序列化与旧 apiJSON 一致
//    （无 body 不发送、{} 照常发送、DELETE 带 body、动态 method）
// 运行：node --test tests/api-split.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const tmp = mkdtempSync(join(tmpdir(), 'fw-api-split-test-'));
// stub @wailsio/runtime：记录 CallAPI 入参，返回空 JSON 对象
const stub = join(tmp, 'wails-runtime-stub.mjs');
writeFileSync(
  stub,
  `export const Call = { ByName: async (name, ...args) => {
     (globalThis.__fwCalls ||= []).push([name, ...args]);
     return '{}';
   } };
   export const Events = { On: () => () => {} };
  `
);
const out = join(tmp, 'api.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [
    join(frontendDir, 'src/lib/api/index.ts'),
    '--bundle',
    '--format=esm',
    '--platform=browser',
    `--alias:@=${join(frontendDir, 'src')}`,
    `--alias:@wailsio/runtime=${stub}`,
    `--outfile=${out}`,
  ],
  { stdio: 'inherit' }
);
const mod = await import(pathToFileURL(out).href);
const { api } = mod;

let passed = 0;
const check = async (name, fn) => {
  await fn();
  passed += 1;
  console.log('ok -', name);
};
const lastCall = () => globalThis.__fwCalls.at(-1).slice(1); // [method, path, body]

await check('api 方法集完整且域对象无重叠', () => {
  const domains = [
    mod.systemApi, mod.mcpApi, mod.personalApi, mod.automationApi, mod.knowledgeApi,
    mod.modelsApi, mod.sessionsApi, mod.chatApi, mod.opsApi, mod.voiceApi,
  ];
  const names = domains.flatMap((d) => Object.keys(d));
  assert.equal(names.length, new Set(names).size, '域之间不应有重名方法');
  assert.equal(Object.keys(api).length, 187); // 含 getPresenterView + E2 四防线 6 方法 + screenAttachment 等
  assert.deepEqual(new Set(Object.keys(api)), new Set(names));
});

await check('GET 无 body', async () => {
  await api.getMeta();
  assert.deepEqual(lastCall(), ['GET', '/api/meta', '']);
});

await check('PATCH 带 JSON body', async () => {
  await api.patchSettings({ theme: 'dark' });
  assert.deepEqual(lastCall(), ['PATCH', '/api/settings', '{"theme":"dark"}']);
});

await check('DELETE 带 body（旧行为保留）', async () => {
  await api.deleteSession('s1');
  assert.deepEqual(lastCall(), ['DELETE', '/api/sessions', '{"id":"s1"}']);
});

await check('无参 toggle 发送 {} 而非空 body', async () => {
  await api.toggleClipboardWatcher();
  assert.deepEqual(lastCall(), ['POST', '/api/automation/clipboard/toggle', '{}']);
});

await check('动态 method：upsertAutomationTask 有 id 走 PUT、无 id 走 POST', async () => {
  await api.upsertAutomationTask({ id: 'a1', name: 'x' });
  assert.equal(lastCall()[0], 'PUT');
  assert.equal(lastCall()[1], '/api/automation/tasks/a1');
  await api.upsertAutomationTask({ name: 'x' });
  assert.equal(lastCall()[0], 'POST');
  assert.equal(lastCall()[1], '/api/automation/tasks');
});

await check('路径参数 encodeURIComponent 保留', async () => {
  await api.deletePersonalMemory('a/b');
  assert.deepEqual(lastCall(), ['DELETE', '/api/personal/memories/a%2Fb', '']);
});

console.log(`\n${passed} passed`);
