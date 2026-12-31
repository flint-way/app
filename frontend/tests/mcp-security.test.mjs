// E2 四防线 UI 纯逻辑：decision → 标签/动作映射。
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-mcpsec-test-')), 'mcpSecurity.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [join(frontendDir, 'src/lib/mcpSecurity.ts'), '--bundle', '--format=esm', '--platform=browser', `--outfile=${out}`],
  { stdio: 'inherit' }
);
const { connectorSecurityView, bannerVisible } = await import(pathToFileURL(out).href);

const base = { id: 'x', name: 'X', transport: 'stdio', origin: 'custom', decision: { allowed: false } };
let n = 0;
const check = (name, fn) => { fn(); n += 1; };

check('开发者模式未开→开启动作', () => {
  const v = connectorSecurityView({ ...base, decision: { allowed: false, requires: 'enable_developer_mode' } });
  assert.equal(v.gated, true);
  assert.equal(v.action, 'enable_developer_mode');
});
check('未授权→逐连接器授权', () => {
  const v = connectorSecurityView({ ...base, decision: { allowed: false, requires: 'authorize_connector' } });
  assert.equal(v.action, 'authorize_connector');
});
check('待首次确认→二次确认', () => {
  const v = connectorSecurityView({ ...base, decision: { allowed: false, requires: 'confirm_first_launch' }, grant: { authorized: true } });
  assert.equal(v.action, 'confirm_first_launch');
  assert.equal(v.canRevoke, true);
});
check('已放行→高风险标签可撤销', () => {
  const v = connectorSecurityView({ ...base, decision: { allowed: true }, grant: { authorized: true, first_launch_confirmed: true } });
  assert.equal(v.tone, 'danger');
  assert.equal(v.canRevoke, true);
});
check('内置预设不受四防线', () => {
  const v = connectorSecurityView({ ...base, origin: 'builtin_preset', decision: { allowed: true } });
  assert.equal(v.gated, false);
  assert.equal(v.action, 'none');
});
check('远程待写 scope→授权写权限', () => {
  const v = connectorSecurityView({ ...base, transport: 'http', origin: 'remote_vendor', decision: { allowed: true }, pending_write_scopes: ['write'] });
  assert.equal(v.action, 'authorize_write_scope');
});
check('banner 以后端为准', () => {
  assert.equal(bannerVisible({ visible: true }), true);
  assert.equal(bannerVisible({ visible: false }), false);
  assert.equal(bannerVisible(undefined), false);
});
console.log(`mcp-security: ${n} passed`);
