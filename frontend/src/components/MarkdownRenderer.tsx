import React, { createContext, useContext, useState } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import rehypeHighlight from 'rehype-highlight';
import { Check, ChevronDown, ChevronUp, Copy, Eye } from 'lucide-react';
import { copyTextToClipboard } from '@flint-way/utils';
import { useUIStore } from '@/store/useFlintwayStore';
import { PreviewCard, previewKindForLang } from '@/components/PreviewCard';
import { cn } from '@/lib/utils';

const COLLAPSE_LINE_THRESHOLD = 24;

/**
 * 内嵌预览卡片的触发门槛：小片段保持普通代码块（顶栏仍可点「预览」
 * 打开右侧面板），避免长对话里塞满 iframe；达到「大代码块」才出卡片。
 */
function isLargePreviewable(kind: string, lineCount: number, charCount: number): boolean {
  return kind === 'markdown'
    ? lineCount >= 5 || charCount >= 200
    : lineCount >= 3 || charCount >= 120;
}

const MarkdownOptionsContext = createContext({
  streaming: false,
  disableCollapse: false,
  disablePreviewCards: false,
});

function extractNodeText(node: React.ReactNode): string {
  if (typeof node === 'string') return node;
  if (Array.isArray(node)) return node.map(extractNodeText).join('');
  if (React.isValidElement(node)) {
    const p = node.props as { children?: React.ReactNode };
    return extractNodeText(p.children);
  }
  return '';
}

function CodeBlock({
  className,
  children,
  ...props
}: React.HTMLAttributes<HTMLElement> & { children?: React.ReactNode }) {
  const { previewArtifactCode } = useUIStore();
  const { streaming: isStreaming, disableCollapse, disablePreviewCards } =
    useContext(MarkdownOptionsContext);
  const [copied, setCopied] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const match = /language-([\w-]+)/.exec(className || '');
  const lang = (match?.[1] || '').toLowerCase();
  const isInline = !match && !String(children).includes('\n');

  if (isInline) {
    return (
      <code className={className} {...props}>
        {children}
      </code>
    );
  }

  const rawCode = extractNodeText(children).replace(/\n$/, '');
  const lineCount = rawCode ? rawCode.split('\n').length : 0;
  const previewKind = previewKindForLang(lang);

  // 大型 html/svg/mermaid/markdown 代码块 → 对话流内嵌预览卡片。
  // Markdown 预览走 react-markdown 且不启用 rehype-raw：内嵌的原始
  // HTML 标签只会以文本呈现，不会执行，天然防 XSS（链接协议亦由
  // react-markdown 默认清洗，如 javascript: 会被剥离）。
  if (
    previewKind &&
    !disablePreviewCards &&
    isLargePreviewable(previewKind, lineCount, rawCode.length)
  ) {
    return (
      <PreviewCard
        kind={previewKind}
        lang={lang}
        code={rawCode}
        lineCount={lineCount}
        streaming={isStreaming}
        sourceNode={
          <pre className="overflow-x-auto p-3.5 text-[13px] leading-relaxed">
            <code className={className} {...props}>
              {children}
            </code>
          </pre>
        }
        markdownNode={
          previewKind === 'markdown' ? (
            <MarkdownRenderer content={rawCode} disablePreviewCards />
          ) : undefined
        }
      />
    );
  }

  const isLong = !disableCollapse && lineCount > COLLAPSE_LINE_THRESHOLD;
  const collapsed = isLong && !expanded && !isStreaming;
  // 小型可预览块 / 已禁用卡片的场景（ArtifactPane 源码视图等）：
  // 前者保留顶栏「预览」入口，后者不重复提供（已在面板内）。
  const canPreview = Boolean(previewKind) && !disablePreviewCards;

  const handleCopy = async () => {
    if (await copyTextToClipboard(rawCode)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    }
  };

  return (
    <div className="group/code relative my-3.5 overflow-hidden rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-code)] shadow-[var(--shadow-card)]">
      <div className="flex items-center justify-between border-b border-[var(--border-subtle)] bg-[var(--bg-code-header)] px-3.5 py-1.5 text-[11px] text-[var(--text-muted)]">
        <div className="flex items-center gap-2">
          <span className="font-mono text-[10px] uppercase tracking-wider">{lang || 'code'}</span>
          {lineCount > 1 && (
            <span className="font-mono text-[10px] opacity-70">{lineCount} 行</span>
          )}
        </div>
        <div className="flex items-center gap-1">
          {isLong && expanded && !isStreaming && (
            <button
              type="button"
              onClick={() => setExpanded(false)}
              className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <ChevronUp className="h-3 w-3" /> 收起
            </button>
          )}
          {canPreview && (
            <button
              type="button"
              onClick={() => previewArtifactCode(rawCode)}
              title="在右侧 Artifact 面板实时预览"
              className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] text-[var(--accent-hover)] transition-colors hover:bg-[var(--accent-soft)] cursor-pointer"
            >
              <Eye className="h-3 w-3" /> 预览
            </button>
          )}
          <button
            type="button"
            onClick={() => void handleCopy()}
            aria-label="复制代码"
            className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            {copied ? (
              <>
                <Check className="h-3 w-3 text-[var(--success)]" /> 已复制
              </>
            ) : (
              <>
                <Copy className="h-3 w-3" /> 复制
              </>
            )}
          </button>
        </div>
      </div>
      <div className="relative">
        <pre
          className={cn(
            'overflow-x-auto p-3.5 text-[13px] leading-relaxed',
            collapsed && 'max-h-[340px] overflow-hidden'
          )}
        >
          <code className={className} {...props}>
            {children}
          </code>
        </pre>
        {collapsed && (
          <div className="absolute inset-x-0 bottom-0 flex items-end justify-center bg-gradient-to-t from-[var(--bg-code)] via-[var(--bg-code)]/90 to-transparent pb-2.5 pt-12">
            <button
              type="button"
              onClick={() => setExpanded(true)}
              className="inline-flex items-center gap-1 rounded-full border border-[var(--border-strong)] bg-[var(--bg-surface)] px-3 py-1 text-[11px] font-medium text-[var(--text-primary)] shadow-sm transition-colors hover:border-[var(--accent)]/60 hover:text-[var(--accent-hover)] cursor-pointer"
            >
              <ChevronDown className="h-3 w-3" />
              <span>展开全部 {lineCount} 行</span>
            </button>
          </div>
        )}
      </div>
    </div>
  );
}

export const MarkdownRenderer = React.memo(function MarkdownRenderer({
  content,
  streaming,
  disableCollapse,
  disablePreviewCards,
}: {
  content: string;
  streaming?: boolean;
  disableCollapse?: boolean;
  /** ArtifactPane 源码/文档预览、卡片内嵌 Markdown 预览时禁用，避免卡片套卡片 */
  disablePreviewCards?: boolean;
}) {
  return (
    <MarkdownOptionsContext.Provider
      value={{
        streaming: Boolean(streaming),
        disableCollapse: Boolean(disableCollapse),
        disablePreviewCards: Boolean(disablePreviewCards),
      }}
    >
      <div className={cn('markdown-body text-[13.5px] leading-[1.72]', streaming && 'markdown-streaming')}>
        <ReactMarkdown
          remarkPlugins={[remarkGfm]}
          // 刻意不启用 rehype-raw：原始 HTML 不渲染，防 XSS
          rehypePlugins={[rehypeHighlight]}
          components={{
            // CodeBlock 自带 <pre> 与容器，去掉 react-markdown 的外层 <pre>
            // 以免出现 <pre><div> 的非法嵌套
            pre: ({ children }) => <>{children}</>,
            code: CodeBlock,
            // 外链新窗口打开且不传 referrer / opener；锚点链接保持原行为
            a: ({ href, children, ...props }) => {
              const external = Boolean(href && /^https?:\/\//i.test(href));
              return (
                <a
                  href={href}
                  {...(external ? { target: '_blank', rel: 'noopener noreferrer' } : {})}
                  {...props}
                >
                  {children}
                </a>
              );
            },
            // 图片懒加载 + 不泄露主站 URL 给图床（防跟踪）
            img: ({ ...props }) => <img loading="lazy" referrerPolicy="no-referrer" {...props} />,
            table: ({ children, ...props }) => (
              <div className="my-3 overflow-x-auto rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-surface)] shadow-[var(--shadow-card)]">
                <table className="w-full border-collapse text-left text-[13px]" {...props}>
                  {children}
                </table>
              </div>
            ),
          }}
        >
          {content}
        </ReactMarkdown>
      </div>
    </MarkdownOptionsContext.Provider>
  );
});
