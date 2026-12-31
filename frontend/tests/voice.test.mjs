// 回归测试：语音纯逻辑（朗读文本清洗/分段/错误人话化）。
// 运行：node tests/voice.test.mjs（需先 npm install）
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const frontendDir = join(dirname(fileURLToPath(import.meta.url)), '..');
const out = join(mkdtempSync(join(tmpdir(), 'fw-voice-test-')), 'voiceText.mjs');
execFileSync(
  join(frontendDir, 'node_modules/.bin/esbuild'),
  [
    join(frontendDir, 'src/lib/voiceText.ts'),
    '--bundle',
    '--format=esm',
    '--platform=browser',
    `--outfile=${out}`,
  ],
  { stdio: 'inherit' }
);
const V = await import(pathToFileURL(out).href);

let passed = 0;
const check = (name, fn) => {
  fn();
  passed += 1;
  console.log(`ok - ${name}`);
};

check('stripMarkdownForSpeech removes code/links/markers', () => {
  const text = V.stripMarkdownForSpeech(
    '# 标题\n\n这是**重点**，看[文档](https://example.com)里的 `config`。\n\n```go\nfmt.Println(1)\n```\n\n- 第一项\n- 第二项'
  );
  assert.ok(text.includes('标题'));
  assert.ok(text.includes('重点'));
  assert.ok(text.includes('文档'));
  assert.ok(!text.includes('example.com'));
  assert.ok(!text.includes('Println'));
  assert.ok(text.includes('代码块略'));
  assert.ok(!text.includes('**'));
});

check('chunkTextForSpeech splits long text within limit', () => {
  const long = '这是一句话。'.repeat(300);
  const chunks = V.chunkTextForSpeech(long, 200);
  assert.ok(chunks.length > 1);
  for (const c of chunks) assert.ok(c.length <= 200, `chunk too long: ${c.length}`);
  assert.equal(chunks.join(''), long);
  assert.deepEqual(V.chunkTextForSpeech('  '), []);
  assert.deepEqual(V.chunkTextForSpeech('短句。', 200), ['短句。']);
});

check('voiceInputErrorText humanizes permission errors', () => {
  const err = new Error('denied');
  err.name = 'NotAllowedError';
  const text = V.voiceInputErrorText(err);
  assert.ok(text.includes('麦克风权限'));
  assert.ok(text.includes('Win+H'));
});

console.log(`voice: ${passed} passed`);
