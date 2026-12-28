import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  ChevronDown,
  ChevronUp,
  Code2,
  Copy,
  Eye,
  FileText,
  GitBranch,
  Globe,
  PanelRightOpen,
  Shapes,
} from 'lucide-react';
import { copyTextToClipboard } from '@flint-way/utils';
import { useUIStore } from '@/store/useFlintwayStore';
import { cn } from '@/lib/utils';

/**
 * 对话流内嵌预览卡片 + 沙箱 iframe 的统一安全封装。
 *
 * 安全模型（HTML / SVG / Mermaid 共用，ArtifactPane 与内嵌卡片一致）：
 * - iframe sandbox 仅 "allow-scripts"，绝不加 allow-same-origin：
 *   预览文档处于不透明源，无法读取主站 Cookie / localStorage / DOM，
 *   也无法以主站身份发请求；同时无 allow-forms / allow-popups /
 *   allow-top-navigation，表单提交、弹窗与顶层跳转均被拦截。
 * - srcDoc 注入 CSP meta（见下方常量）：默认全禁，仅放行内联脚本/样式
 *   与 data:/https: 图片，阻断 fetch/XHR/WebSocket 外联与跟踪像素式的
 *   脚本外联（connect-src 由 default-src 'none' 兜底为全禁）。
 *   取舍：依赖外部 CDN 脚本/样式、eval/new Function 的页面在预览中
 *   无法运行——这是防外联的必然代价，源码模式与下载不受影响。
 * - referrerPolicy="no-referrer"：即使图片走 https 加载，也不向第三方
 *   泄露主站 URL；loading="lazy" 避免长对话中大量 iframe 抢占首屏资源。
 */

export type PreviewKind = 'html' | 'svg' | 'mermaid' | 'markdown';

export const PREVIEW_KIND_LABEL: Record<PreviewKind, string> = {
  html: 'HTML 网页',
  svg: 'SVG 图形',
  mermaid: 'Mermaid 图表',
  markdown: 'Markdown 文档',
};

export function previewKindForLang(lang: string): PreviewKind | null {
  switch (lang.toLowerCase()) {
    case 'html':
    case 'htm':
      return 'html';
    case 'svg':
      return 'svg';
    case 'mermaid':
      return 'mermaid';
    case 'md':
    case 'markdown':
      return 'markdown';
    default:
      return null;
  }
}

export function PreviewKindIcon({ kind, className }: { kind: PreviewKind; className?: string }) {
  const cls = className || 'h-3.5 w-3.5';
  switch (kind) {
    case 'html':
      return <Globe className={cls} />;
    case 'svg':
      return <Shapes className={cls} />;
    case 'mermaid':
      return <GitBranch className={cls} />;
    case 'markdown':
      return <FileText className={cls} />;
  }
}

/**
 * 预览文档 CSP。base-uri / form-action 显式 'none' 是纯加固：
 * srcDoc 的相对 URL 本会按主站 base 解析，禁掉 <base> 改写与表单外发。
 */
const PREVIEW_CSP =
  "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
  "img-src data: https:; base-uri 'none'; form-action 'none'";

/**
 * Mermaid 例外：渲染库本身需从 CDN 以 ES module 形式加载，与上面的
 * script-src 'unsafe-inline' 冲突。取舍是仅为 Mermaid 文档单独放行
 * jsDelivr 上 mermaid@11 的路径前缀（CSP 路径匹配），其余指令与
 * 通用策略一致；Mermaid 代码本身仍以 securityLevel:'strict' 渲染，
 * 图表内标签的 HTML/点击事件会被转义。代价：离线时图表无法渲染
 * （已有错误提示引导看源码）；若将来把 mermaid 打包进前端依赖，
 * 应移除这一放行、回归 PREVIEW_CSP。
 */
const MERMAID_CSP =
  "default-src 'none'; script-src 'unsafe-inline' https://cdn.jsdelivr.net/npm/mermaid@11/; " +
  "style-src 'unsafe-inline'; img-src data: https:; base-uri 'none'; form-action 'none'";

function cspMeta(csp: string): string {
  return `<meta charset="utf-8" /><meta http-equiv="Content-Security-Policy" content="${csp}" />`;
}

/**
 * 把 CSP meta 注入到文档最前面（须在任何脚本/样式之前才生效）。
 * 若原文档自带 CSP meta，两者取交集（更严格者胜），故无需剥离。
 */
function injectCsp(html: string, csp: string): string {
  const meta = cspMeta(csp);
  if (/<head[^>]*>/i.test(html)) {
    return html.replace(/<head[^>]*>/i, (m) => `${m}${meta}`);
  }
  if (/<html[^>]*>/i.test(html)) {
    return html.replace(/<html[^>]*>/i, (m) => `${m}<head>${meta}</head>`);
  }
  // 片段（无 html/head）：包一层完整文档，确保 meta 落在 head 内生效
  return `<!doctype html><html><head>${meta}</head><body style="margin:0;">${html}</body></html>`;
}

function buildMermaidSrcDoc(code: string, dark: boolean): string {
  const safeCode = JSON.stringify(code);
  const bg = dark ? '#111115' : '#fafafa';
  const fg = dark ? '#f4f4f5' : '#18181b';
  const theme = dark ? 'dark' : 'default';
  return `<!doctype html>
<html>
<head>
${cspMeta(MERMAID_CSP)}
<style>
  body { margin: 0; padding: 16px; background: ${bg}; color: ${fg}; font-family: system-ui, sans-serif; display: flex; align-items: center; justify-content: center; min-height: calc(100vh - 32px); }
  #err { font-size: 12px; color: #ef4444; white-space: pre-wrap; max-width: 100%; }
  svg { max-width: 100%; height: auto; }
</style>
</head>
<body>
  <div id="graph"></div>
  <div id="err"></div>
  <script type="module">
    const code = ${safeCode};
    try {
      const mermaid = (await import('https://cdn.jsdelivr.net/npm/mermaid@11/dist/mermaid.esm.min.mjs')).default;
      mermaid.initialize({ startOnLoad: false, theme: '${theme}', securityLevel: 'strict' });
      const { svg } = await mermaid.render('mmd-svg', code);
      document.getElementById('graph').innerHTML = svg;
    } catch (e) {
      document.getElementById('err').textContent = 'Mermaid 渲染失败（可能处于离线环境或语法有误），可切换「源码」查看：\\n' + (e?.message || e);
    }
  </script>
</body>
</html>`;
}

/** 为 html/svg/mermaid 生成带 CSP 的 srcDoc；markdown 不走 iframe。 */
export function buildPreviewSrcDoc(kind: Exclude<PreviewKind, 'markdown'>, code: string, dark: boolean): string {
  if (kind === 'mermaid') return buildMermaidSrcDoc(code, dark);
  if (kind === 'svg') {
    const bg = dark ? '#111115' : '#fafafa';
    return `<!doctype html><html><head>${cspMeta(PREVIEW_CSP)}</head><body style="margin:0;display:flex;align-items:center;justify-content:center;min-height:100vh;background:${bg};">${code}</body></html>`;
  }
  return injectCsp(code, PREVIEW_CSP);
}

/**
 * 沙箱预览 iframe：内嵌卡片与 ArtifactPane 共用同一安全属性，
 * 避免两处策略漂移。sandbox 严格仅 allow-scripts。
 */
export function SandboxedPreviewFrame({
  kind,
  code,
  title,
  className,
}: {
  kind: Exclude<PreviewKind, 'markdown'>;
  code: string;
  title: string;
  className?: string;
}) {
  const { theme } = useUIStore();
  const srcDoc = useMemo(() => buildPreviewSrcDoc(kind, code, theme === 'dark'), [kind, code, theme]);
  return (
    <iframe
      title={title}
      // 严格仅允许 allow-scripts，不包含 allow-same-origin，隔离主站 Cookie 与 API 权限
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      loading="lazy"
      srcDoc={srcDoc}
      className={className}
    />
  );
}

function deriveTitle(kind: PreviewKind, code: string): string {
  if (kind === 'html' || kind === 'svg') {
    const m = /<title[^>]*>([^<]+)<\/title>/i.exec(code);
    if (m?.[1]?.trim()) return m[1].trim().slice(0, 60);
  }
  if (kind === 'markdown') {
    const m = /^#{1,3}\s+(.+)$/m.exec(code);
    if (m?.[1]?.trim()) return m[1].trim().replace(/[*_`[\]]/g, '').slice(0, 60);
  }
  return PREVIEW_KIND_LABEL[kind];
}

const SOURCE_FOLD_LINES = 24;
const MARKDOWN_FOLD_LINES = 40;

export function PreviewCard({
  kind,
  lang,
  code,
  lineCount,
  streaming,
  sourceNode,
  markdownNode,
}: {
  kind: PreviewKind;
  lang: string;
  code: string;
  lineCount: number;
  /** 流式生成中：先展示源码，结束后自动切到预览（避免 iframe 逐 token 重载/脚本反复执行） */
  streaming?: boolean;
  /** 高亮后的源码节点（由 MarkdownRenderer 提供，避免循环依赖） */
  sourceNode: React.ReactNode;
  /** kind==='markdown' 时的渲染节点（react-markdown，无 rehype-raw） */
  markdownNode?: React.ReactNode;
}) {
  const { previewArtifactCode } = useUIStore();
  const [mode, setMode] = useState<'preview' | 'code'>(streaming ? 'code' : 'preview');
  const [copied, setCopied] = useState(false);
  const [expanded, setExpanded] = useState<Record<'preview' | 'code', boolean>>({
    preview: false,
    code: false,
  });
  const userChoseMode = useRef(false);

  useEffect(() => {
    if (!streaming && !userChoseMode.current) setMode('preview');
  }, [streaming]);

  const title = useMemo(() => deriveTitle(kind, code), [kind, code]);
  const foldable =
    mode === 'code' ? lineCount > SOURCE_FOLD_LINES : kind === 'markdown' && lineCount > MARKDOWN_FOLD_LINES;
  const folded = foldable && !expanded[mode] && !streaming;

  const switchMode = (next: 'preview' | 'code') => {
    userChoseMode.current = true;
    setMode(next);
  };

  const handleCopy = async () => {
    if (await copyTextToClipboard(code)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    }
  };

  const modeButton = (value: 'preview' | 'code', label: string, icon: React.ReactNode) => {
    const disabled = value === 'preview' && Boolean(streaming);
    return (
      <button
        type="button"
        aria-pressed={mode === value}
        disabled={disabled}
        title={disabled ? '生成完成后可预览' : label}
        onClick={() => switchMode(value)}
        className={cn(
          'inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] transition-colors',
          disabled
            ? 'cursor-not-allowed opacity-40'
            : 'cursor-pointer',
          mode === value
            ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent-hover)]'
            : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
        )}
      >
        {icon}
        <span>{label}</span>
      </button>
    );
  };

  return (
    <div className="my-3.5 overflow-hidden rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] shadow-[var(--shadow-card)]">
      {/* 卡片头：类型图标 + 标题 + 语言/行数 + 预览/源码切换 + 复制 + 展开到右侧面板 */}
      <div className="flex items-center justify-between gap-2 border-b border-[var(--border-subtle)] bg-[var(--bg-code-header)] px-3 py-1.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-[var(--accent-soft)] text-[var(--accent)]">
            <PreviewKindIcon kind={kind} />
          </span>
          <span className="truncate text-[12.5px] font-medium text-[var(--text-primary)]" title={title}>
            {title}
          </span>
          <span className="shrink-0 rounded bg-[var(--bg-hover)] px-1 py-px font-mono text-[9.5px] uppercase tracking-wider text-[var(--text-muted)]">
            {lang}
          </span>
          <span className="hidden shrink-0 font-mono text-[10px] text-[var(--text-muted)] opacity-70 sm:inline">
            {lineCount} 行
          </span>
          {streaming && (
            <span className="shrink-0 text-[10.5px] text-[var(--accent-hover)]">生成中…</span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <div className="flex rounded-md border border-[var(--border-subtle)] bg-[var(--bg-base)] p-0.5">
            {modeButton('preview', '预览', <Eye className="h-3 w-3" />)}
            {modeButton('code', '源码', <Code2 className="h-3 w-3" />)}
          </div>
          <button
            type="button"
            onClick={() => void handleCopy()}
            title="复制源码"
            aria-label="复制源码"
            className="inline-flex items-center justify-center rounded-md p-1 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            {copied ? <Check className="h-3.5 w-3.5 text-[var(--success)]" /> : <Copy className="h-3.5 w-3.5" />}
          </button>
          <button
            type="button"
            onClick={() => previewArtifactCode(code)}
            title="在右侧 Artifact 面板打开"
            aria-label="在右侧 Artifact 面板打开"
            className="inline-flex items-center justify-center rounded-md p-1 text-[var(--text-muted)] transition-colors hover:bg-[var(--accent-soft)] hover:text-[var(--accent-hover)] cursor-pointer"
          >
            <PanelRightOpen className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {/* 卡片体 */}
      <div className="relative">
        <div className={cn(folded && 'max-h-[340px] overflow-hidden')}>
          {mode === 'preview' ? (
            kind === 'markdown' ? (
              <div className="p-4 text-sm">{markdownNode}</div>
            ) : (
              <SandboxedPreviewFrame
                kind={kind}
                code={code}
                title={title}
                className={cn(
                  'h-[360px] w-full border-0',
                  kind === 'html' ? 'bg-white' : 'bg-[var(--bg-base)]'
                )}
              />
            )
          ) : (
            <div className="bg-[var(--bg-code)]">{sourceNode}</div>
          )}
        </div>
        {folded && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-16 bg-gradient-to-t from-[var(--bg-surface)] to-transparent" />
        )}
      </div>

      {foldable && !streaming && (
        <button
          type="button"
          onClick={() => setExpanded((prev) => ({ ...prev, [mode]: !prev[mode] }))}
          className="flex w-full items-center justify-center gap-1 border-t border-[var(--border-subtle)] py-1.5 text-[11px] font-medium text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--accent-hover)] cursor-pointer"
        >
          {expanded[mode] ? (
            <>
              <ChevronUp className="h-3 w-3" /> 收起
            </>
          ) : (
            <>
              <ChevronDown className="h-3 w-3" /> 展开全部 {lineCount} 行
            </>
          )}
        </button>
      )}
    </div>
  );
}
