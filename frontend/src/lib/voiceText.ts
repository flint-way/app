/** 语音纯逻辑（无浏览器/Wails 依赖，可单测）：朗读文本清洗、分段、错误人话化。 */

/** markdown → 朗读文本：代码块只报一句占位，链接留文字，标记全剥。 */
export function stripMarkdownForSpeech(md: string): string {
  let s = md || '';
  s = s.replace(/```[\s\S]*?```/g, '（代码块略）');
  s = s.replace(/`([^`]+)`/g, '$1');
  s = s.replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1');
  s = s.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1');
  s = s.replace(/^\s{0,3}#{1,6}\s+/gm, '');
  s = s.replace(/^\s*>\s?/gm, '');
  s = s.replace(/^\s*[-*+]\s+/gm, '');
  s = s.replace(/^\s*\d+[.、)]\s+/gm, '');
  s = s.replace(/(\*\*|__)(.*?)\1/g, '$2');
  s = s.replace(/(\*|_)(.*?)\1/g, '$2');
  s = s.replace(/~~(.*?)~~/g, '$1');
  s = s.replace(/^\s*\|?[\s:|-]+\|?\s*$/gm, ''); // 表格分隔行
  s = s.replace(/\|/g, '，');
  s = s.replace(/<[^>]+>/g, '');
  s = s.replace(/\n{2,}/g, '\n');
  return s.trim();
}

/** 按句分段：每段 ≤ maxChars，尽量在句号/换行处断；超长单句硬切。 */
export function chunkTextForSpeech(text: string, maxChars = 900): string[] {
  const clean = (text || '').trim();
  if (!clean) return [];
  if (clean.length <= maxChars) return [clean];
  const sentences = clean.split(/(?<=[。！？!?；;\n])/);
  const chunks: string[] = [];
  let cur = '';
  const push = () => {
    if (cur.trim()) chunks.push(cur.trim());
    cur = '';
  };
  for (const sentence of sentences) {
    let rest = sentence;
    while (rest.length > maxChars) {
      if (cur) push();
      chunks.push(rest.slice(0, maxChars));
      rest = rest.slice(maxChars);
    }
    if ((cur + rest).length > maxChars) push();
    cur += rest;
  }
  push();
  return chunks;
}


/** 录音/听写错误 → 人话（权限、无设备、不支持、没听清分开说）。 */
export function voiceInputErrorText(err: unknown): string {
  const name = err instanceof Error ? err.name : '';
  const msg = err instanceof Error ? err.message : String(err ?? '');
  if (name === 'NotAllowedError' || /not-allowed|permission/i.test(msg)) {
    return '麦克风权限被拒绝了。到系统设置里允许 Flintway 用麦克风后重试；也可以用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）直接把话打进输入框。';
  }
  if (name === 'NotFoundError' || /no-speech|not-found/i.test(msg)) {
    return '没找到可用的麦克风，或没听清。检查麦克风连接后重试，或用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）。';
  }
  if (name === 'NotSupportedError' || /not supported|service-not-allowed/i.test(msg)) {
    return '当前环境不支持录音/听写。可以用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）把话打进输入框。';
  }
  return msg || '语音输入失败，请重试，或用系统听写（Windows 按 Win+H，Mac 连按两次 Fn）。';
}
