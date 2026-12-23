import React from 'react';
import { createPortal } from 'react-dom';
import ReactMarkdown, { defaultUrlTransform, type Components } from 'react-markdown';
import { useSafeMessages } from './useSafeMessages';
import { commonMessages } from '../i18n/messages/common';
import { filesMessages } from '../i18n/messages/files';
import { CheckCircleIcon, LayoutIcon, XMarkIcon } from './Icons';
import { MarkdownImage } from './MarkdownImage';
import { MermaidBlock, readIsDarkTheme, useIsDarkTheme } from './MermaidBlock';
import { parsePRReview, PRReviewCard } from './PRReviewCard';
import { SheetFrame } from './sheet/SheetFrame';
import remarkGfm from 'remark-gfm';
import remarkBreaks from 'remark-breaks';
import type { Element, Root, RootContent } from 'hast';
import type {
  Image as MdastImage,
  Paragraph as MdastParagraph,
  PhrasingContent,
  Root as MdastRoot,
  RootContent as MdastRootContent
} from 'mdast';
import type { Pluggable, PluggableList } from 'unified';
import {
  getLoadedMathPlugins,
  loadMathPlugins,
  shouldUseMath,
  type MathPlugins
} from '../utils/lazyMath';
import { isMermaidLanguage } from '../utils/lazyMermaid';
import {
  getHighlightLanguagesVersion,
  highlightCode,
  subscribeHighlightLanguages
} from '../utils/highlight';
import { parseSwarmEntries, type SwarmEntryParsed } from '../utils/markdown';
import { useOverflowFade } from '../hooks/useOverflowFade';
import { useSeenOnce } from '../hooks/useSeenOnce';
import '../styles/overflow-fade.css';
import { highlightRangesFrom, type OccurrenceRange } from '../utils/findHighlight';
import {
  isThreadMentionHref,
  navigateToThreadMention,
  stripReferencedThreadBlock,
  threadMentionIDFromHref
} from '../utils/threadMention';
import { planTaskText } from '../utils/planDetails';

// 派单块解析放在 utils/markdown.ts（时间线也要用它拆分正文），这里保持原有导出入口。
export { parseSwarmEntries };
export type { SwarmEntryParsed };

export const HEADING_SIZE: Record<1 | 2 | 3 | 4, string> = {
  1: 'text-mc-title',
  2: 'text-mc-prose',
  3: 'text-mc-body',
  4: 'text-mc-body'
};

/**
 * mcode:// 会话引用不是 http(s) 链接，默认 urlTransform 会把它清成空串；其余 URL 仍走默认清洗。
 * file:// 仅在图片（img src）上下文保留以便 MarkdownImage 读取本地图片，链接 href 仍走默认清洗。
 */
export function mentionSafeUrlTransform(url: string, key: string, node: Readonly<Element>): string {
  if (key === 'href' && isThreadMentionHref(url)) return url;
  if (key === 'src' && node.tagName === 'img' && /^file:/i.test(url)) return url;
  return defaultUrlTransform(url);
}

export const CodeBlock = React.memo(function CodeBlock({ content, language, children }: { content: string; language: string; children?: React.ReactNode }) {
  const t = useSafeMessages(filesMessages);
  const tc = useSafeMessages(commonMessages);
  // 冷门语言的语法包是首次遇到才下载的：注册完成会推进版本号，这里据此重新高亮
  const languageVersion = React.useSyncExternalStore(subscribeHighlightLanguages, getHighlightLanguagesVersion, getHighlightLanguagesVersion);
  // 横向溢出时给滚动容器写 --fade-left/--fade-right，窄屏由 overflow-fade.css 做边缘遮罩。
  const scrollerRef = React.useRef<HTMLPreElement>(null);
  const seen = useSeenOnce(scrollerRef);
  const html = React.useMemo(() => seen ? highlightCode(content, language) : null, [content, language, languageVersion, seen]);
  useOverflowFade(scrollerRef);
  const [copied, setCopied] = React.useState(false);
  const copyTimerRef = React.useRef<number | null>(null);
  const copyAttemptRef = React.useRef(0);

  React.useEffect(() => () => {
    copyAttemptRef.current += 1;
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
  }, []);

  const handleCopy = async () => {
    const attempt = ++copyAttemptRef.current;
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    setCopied(false);
    if (!navigator.clipboard?.writeText) return;
    try {
      await navigator.clipboard.writeText(content);
      if (copyAttemptRef.current !== attempt) return;
      setCopied(true);
      copyTimerRef.current = window.setTimeout(() => {
        copyTimerRef.current = null;
        setCopied(false);
      }, 1500);
    } catch {
      // 复制失败时保持复制图标。
    }
  };

  return (
    <div className="group relative min-w-0 max-w-full rounded-xl">
      <pre
        ref={scrollerRef}
        className="overflow-fade p-3 pr-14 rounded-xl bg-[var(--user-bubble)] border border-[var(--border)] text-[var(--foreground)] text-mc-footnote leading-relaxed font-mono overflow-x-auto whitespace-pre select-text"
      >
        {children ?? (html !== null ? (
          // highlight.js escapes the source text, so the HTML only contains its own span tags.
          <code className="hljs-code" dangerouslySetInnerHTML={{ __html: html }} />
        ) : (
          content
        ))}
      </pre>
      <button
        type="button"
        onClick={() => void handleCopy()}
        aria-label={copied ? tc.copied : t.copyCodeAria}
        className="absolute right-1.5 top-1.5 inline-flex h-8 w-8 items-center justify-center rounded-lg border border-[var(--border)] bg-[var(--card)] text-[var(--foreground-muted)] opacity-60 transition-opacity duration-mc-fast motion-reduce:transition-none [@media(hover:hover)_and_(pointer:fine)]:opacity-0 [@media(hover:hover)_and_(pointer:fine)]:group-hover:opacity-100 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-[var(--primary)]"
      >
        {copied ? <CheckCircleIcon className="h-4 w-4" /> : (
          <svg className="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
            <rect x="8" y="8" width="11" height="11" rx="2" />
            <path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" />
          </svg>
        )}
      </button>
    </div>
  );
});

export function SwarmBlock({ content }: { content: string; language: string }) {
  const t = useSafeMessages(filesMessages);
  const entries = parseSwarmEntries(content);
  if (entries && entries.length > 0) {
    return (
      <div className="my-2 min-w-0 max-w-full overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--card-alt,var(--card))] p-3 space-y-2 select-text">
        <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--primary)]">
          <span className="w-2 h-2 rounded-full bg-[var(--primary)] animate-pulse shrink-0" />
          <span>{t.dispatchingBeesCount(entries.length)}</span>
        </div>
        <div className="space-y-1.5 pt-0.5">
          {entries.map((entry, idx) => (
            <div
              key={`bee-${idx}`}
              className="flex items-start gap-2 text-xs text-[var(--foreground)] bg-[var(--card)] rounded-xl p-2 border border-[var(--border)]"
            >
              {entry.name && (
                <span className="shrink-0 font-medium text-[var(--primary)] bg-[var(--user-bubble)] px-1.5 py-0.5 rounded text-mc-caption">
                  {entry.name}
                </span>
              )}
              <span className="min-w-0 flex-1 truncate font-medium">
                {entry.task}
              </span>
            </div>
          ))}
        </div>
      </div>
    );
  }
  return (
    <div className="my-2 flex items-center gap-2 px-3 py-2 rounded-xl bg-[var(--user-bubble)] text-xs text-[var(--foreground-muted)] italic select-none">
      <span className="w-3.5 h-3.5 border-2 border-[var(--foreground-muted)] border-t-transparent rounded-full animate-spin shrink-0" />
      <span>{t.dispatchingBees}</span>
    </div>
  );
}

type TableElementProps = React.ClassAttributes<HTMLTableElement> & React.TableHTMLAttributes<HTMLTableElement>;

const TABLE_CLASS = 'w-full border-collapse text-mc-prose leading-[20px] text-[var(--foreground)] select-text';

/**
 * 清洗 GFM 表格的单个单元格：单元格里不能有换行，折成空格；竖线是列分隔符，必须转义成 `\|`。
 * 逐字对应桌面端 tableCellMarkdown（internal/ui/table_popup.go:195）。
 */
export function tableCellMarkdown(source: string): string {
  const flattened = source
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n')
    .replace(/\n/g, ' ')
    .trim();
  return flattened.replace(/\|/g, '\\|');
}

/**
 * 把单元格重建为 GFM 表格文本：第一行是表头，第二行是分隔行，每行按最宽行补齐列数（GFM 要求每行列数一致）。
 * 对齐信息不参与复制，分隔行统一用无对齐的 `---`；rows 为空时返回空串。
 * 逐字对应桌面端 tableCellsMarkdown（internal/ui/table_popup.go:204）。
 */
export function tableCellsMarkdown(rows: ReadonlyArray<ReadonlyArray<string>>): string {
  let cols = 0;
  for (const row of rows) {
    if (row.length > cols) cols = row.length;
  }
  if (cols === 0) return '';

  const separator = `|${' --- |'.repeat(cols)}`;
  const lines: string[] = [];
  rows.forEach((row, index) => {
    const cells: string[] = [];
    for (let column = 0; column < cols; column += 1) {
      cells.push(` ${column < row.length ? tableCellMarkdown(row[column]) : ''} `);
    }
    lines.push(`|${cells.join('|')}|`);
    if (index === 0) lines.push(separator);
  });
  return lines.map((line) => `${line}\n`).join('');
}

/**
 * 从已渲染的表格 DOM 读出各行单元格的文本：thead 在前，tfoot 在最后，tbody 按顺序居中。
 * 单元格文本取 textContent，等价于桌面端从解析树取出的单元格原文（tableCellSource）。
 */
export function tableCellsFromElement(table: HTMLTableElement): string[][] {
  const rows: string[][] = [];
  const collect = (section: HTMLTableSectionElement | null) => {
    if (!section) return;
    for (const row of Array.from(section.rows)) {
      rows.push(Array.from(row.cells).map((cell) => cell.textContent ?? ''));
    }
  };
  collect(table.tHead);
  for (const body of Array.from(table.tBodies)) collect(body);
  collect(table.tFoot);
  return rows;
}

// 表格放大：滚动容器右上角一个小按钮，点开全屏弹层看同一张表（对应桌面端 table_popup.go）。
function TableBlock({ tableProps, children }: { tableProps: TableElementProps; children?: React.ReactNode }) {
  const t = useSafeMessages(filesMessages);
  const tc = useSafeMessages(commonMessages);
  const [expanded, setExpanded] = React.useState(false);
  const [copyStatus, setCopyStatus] = React.useState<'idle' | 'copied' | 'error'>('idle');
  const closeRef = React.useRef<HTMLButtonElement | null>(null);
  const popupTableRef = React.useRef<HTMLTableElement | null>(null);
  const copyTimerRef = React.useRef<number | null>(null);

  const flashCopyStatus = React.useCallback((status: 'copied' | 'error') => {
    setCopyStatus(status);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => {
      copyTimerRef.current = null;
      setCopyStatus('idle');
    }, status === 'copied' ? 1500 : 2500);
  }, []);

  React.useEffect(
    () => () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    },
    []
  );

  // 复制按钮：把弹层里这张表重建为 GFM 表格写进剪贴板，单元格里的竖线已转义
  // （对应桌面端 table_popup.go:255 的 renderTableExpandButton 标题栏复制按钮）。
  const handleCopyMarkdown = React.useCallback(async () => {
    const table = popupTableRef.current;
    if (!table) return;
    const markdown = tableCellsMarkdown(tableCellsFromElement(table));
    if (markdown === '') return;
    if (!navigator.clipboard?.writeText) {
      flashCopyStatus('error');
      return;
    }
    try {
      await navigator.clipboard.writeText(markdown);
      flashCopyStatus('copied');
    } catch {
      flashCopyStatus('error');
    }
  }, [flashCopyStatus]);

  React.useEffect(() => {
    if (!expanded) return;
    closeRef.current?.focus();
  }, [expanded]);

  return (
    <div className="relative min-w-0 max-w-full">
      <div className="min-w-0 max-w-full overflow-x-auto rounded-xl border border-[var(--border)] pr-14">
        <table className={TABLE_CLASS} {...tableProps}>
          {children}
        </table>
      </div>
      <button
        type="button"
        onClick={() => setExpanded(true)}
        aria-label={t.expandTableAria}
        title={t.expandTableAria}
        className="absolute right-1.5 top-1.5 inline-flex h-7 items-center gap-1 rounded-lg border border-[var(--border)] bg-[var(--card)] px-2 text-mc-caption font-medium text-[var(--foreground-muted)] shadow-sm transition active:scale-95"
      >
        <LayoutIcon className="h-3.5 w-3.5" />
        <span>{t.expandTableLabel}</span>
      </button>
      {expanded &&
        createPortal(
          <SheetFrame
            onRequestClose={() => setExpanded(false)}
            size="bare"
            ariaLabel={t.tableFullscreenAria}
            layerStyle={{ zIndex: 80, padding: 0, background: 'transparent', animation: 'none' }}
            cardClassName="flex h-full w-full flex-col bg-[var(--screen)] outline-none"
            cardStyle={{
              paddingTop: 'env(safe-area-inset-top, 0px)',
              paddingBottom: 'env(safe-area-inset-bottom, 0px)'
            }}
          >
            <header className="flex shrink-0 items-center justify-between gap-3 border-b border-[var(--border)] px-3 py-2">
              <span className="truncate text-mc-prose font-semibold text-[var(--foreground)]">{t.tableHeading}</span>
              <div className="flex shrink-0 items-center gap-2">
                <button
                  type="button"
                  onClick={() => void handleCopyMarkdown()}
                  aria-label={t.copyAsMarkdown}
                  title={t.copyAsMarkdown}
                  className="inline-flex h-9 items-center rounded-full border border-[var(--border)] bg-[var(--card)] px-3 text-mc-footnote font-medium text-[var(--foreground)] transition active:scale-95"
                >
                  {copyStatus === 'copied' ? tc.copied : copyStatus === 'error' ? t.copyFailed : t.copyAsMarkdown}
                </button>
                <button
                  ref={closeRef}
                  type="button"
                  onClick={() => setExpanded(false)}
                  aria-label={t.closeTableAria}
                  className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full border border-[var(--border)] bg-[var(--card)] text-[var(--foreground)] transition active:scale-95"
                >
                  <XMarkIcon className="h-4 w-4" />
                </button>
              </div>
            </header>
            <div className="min-h-0 flex-1 overflow-auto overscroll-contain px-3 py-3 [&_thead]:sticky [&_thead]:top-0 [&_thead]:z-10">
              <div className="w-max min-w-full rounded-xl border border-[var(--border)]">
                <table ref={popupTableRef} className={TABLE_CLASS}>
                  {children}
                </table>
              </div>
            </div>
          </SheetFrame>,
          document.body
        )}
    </div>
  );
}

function ThreadMentionLink({ mentionThreadID, children }: { mentionThreadID: string; children?: React.ReactNode }) {
  const t = useSafeMessages(filesMessages);
  return (
    <button
      type="button"
      title={t.openReferencedChatTitle}
      onClick={() => navigateToThreadMention(mentionThreadID)}
      className="mx-0.5 inline-block max-w-full truncate align-bottom rounded-md bg-[color-mix(in_srgb,var(--primary)_16%,transparent)] px-1.5 py-0.5 font-medium text-[var(--primary)] transition hover:bg-[color-mix(in_srgb,var(--primary)_28%,transparent)] focus-visible:ring-2 focus-visible:ring-[var(--primary)]"
    >
      {children}
    </button>
  );
}

function EmptyMarkdownNotice() {
  const t = useSafeMessages(filesMessages);
  return <p className="text-[var(--foreground-muted)]">{t.noContent}</p>;
}

const components: Components = {
  h1: ({ node, ...props }) => (
    <p
      className={`${HEADING_SIZE[1]} font-semibold text-[var(--foreground)] leading-relaxed select-text min-w-0 break-words [overflow-wrap:anywhere]`}
      {...props}
    />
  ),
  h2: ({ node, ...props }) => (
    <p
      className={`${HEADING_SIZE[2]} font-semibold text-[var(--foreground)] leading-relaxed select-text min-w-0 break-words [overflow-wrap:anywhere]`}
      {...props}
    />
  ),
  h3: ({ node, ...props }) => (
    <p
      className={`${HEADING_SIZE[3]} font-semibold text-[var(--foreground)] leading-relaxed select-text min-w-0 break-words [overflow-wrap:anywhere]`}
      {...props}
    />
  ),
  h4: ({ node, ...props }) => (
    <p
      className={`${HEADING_SIZE[4]} font-semibold text-[var(--foreground)] leading-relaxed select-text min-w-0 break-words [overflow-wrap:anywhere]`}
      {...props}
    />
  ),
  h5: ({ node, ...props }) => (
    <p
      className={`${HEADING_SIZE[4]} font-semibold text-[var(--foreground)] leading-relaxed select-text min-w-0 break-words [overflow-wrap:anywhere]`}
      {...props}
    />
  ),
  h6: ({ node, ...props }) => (
    <p
      className={`${HEADING_SIZE[4]} font-semibold text-[var(--foreground)] leading-relaxed select-text min-w-0 break-words [overflow-wrap:anywhere]`}
      {...props}
    />
  ),
  p: ({ node, ...props }) => (
    <p
      className="text-[16px] leading-[23px] text-[var(--foreground)] font-sans select-text min-w-0 break-words [overflow-wrap:anywhere]"
      {...props}
    />
  ),
  ul: ({ node, ...props }) => (
    <ul className="list-disc pl-5 space-y-1 min-w-0 max-w-full" {...props} />
  ),
  ol: ({ node, start, ...props }) => (
    <ol start={start} className="list-decimal pl-5 space-y-1 min-w-0 max-w-full" {...props} />
  ),
  li: ({ node, ...props }) => (
    <li
      className="text-[16px] leading-[23px] text-[var(--foreground)] select-text min-w-0 break-words [overflow-wrap:anywhere]"
      {...props}
    />
  ),
  blockquote: ({ node, ...props }) => (
    <blockquote
      className="border-l-2 border-[var(--border)] pl-3 space-y-1.5 text-[var(--foreground-muted)] min-w-0 max-w-full"
      {...props}
    />
  ),
  hr: ({ node, ...props }) => (
    <hr className="border-[var(--border)]" {...props} />
  ),
  table: ({ node, children, ...props }) => (
    <TableBlock tableProps={props}>{children}</TableBlock>
  ),
  thead: ({ node, ...props }) => (
    <thead className="bg-[var(--user-bubble)]" {...props} />
  ),
  th: ({ node, style, ...props }) => (
    <th
      style={style}
      className="px-3 py-1.5 font-semibold border-b border-[var(--border)] whitespace-nowrap"
      {...props}
    />
  ),
  tr: ({ node, ...props }) => (
    <tr className="border-t border-[var(--border)] first:border-t-0" {...props} />
  ),
  td: ({ node, style, ...props }) => (
    <td style={style} className="px-3 py-1.5 align-top" {...props} />
  ),
  strong: ({ node, ...props }) => (
    <strong className="font-semibold text-[var(--foreground)]" {...props} />
  ),
  em: ({ node, ...props }) => (
    <em className="italic text-[var(--foreground)]" {...props} />
  ),
  del: ({ node, ...props }) => (
    <del className="line-through text-[var(--foreground-muted)]" {...props} />
  ),
  a: ({ node, href, ...props }) => {
    // 会话引用链接显示成胶囊，点击跳到被引用的会话（与桌面端时间线的显示一致）。
    const mentionThreadID = threadMentionIDFromHref(href);
    if (mentionThreadID !== '') {
      return (
        <ThreadMentionLink mentionThreadID={mentionThreadID}>
          {props.children}
        </ThreadMentionLink>
      );
    }
    return (
      <a
        target="_blank"
        rel="noreferrer noopener"
        className="text-[var(--primary)] underline underline-offset-2 break-words [overflow-wrap:anywhere] rounded focus-visible:ring-2 focus-visible:ring-[var(--primary)]"
        {...props}
        href={href}
      />
    );
  },
  code: ({ node, ...props }) => (
    <code
      className="px-1 py-0.5 rounded bg-[var(--user-bubble)] font-mono text-mc-footnote text-[var(--foreground)] break-words [overflow-wrap:anywhere]"
      {...props}
    />
  ),
  pre: ({ node, children }) => {
    const firstChild = node?.children?.[0];
    const codeNode = firstChild && firstChild.type === 'element' ? firstChild : undefined;

    let language = '';
    if (codeNode?.properties?.className) {
      const className = codeNode.properties.className;
      if (Array.isArray(className)) {
        const entry = className.find((cls) => typeof cls === 'string' && cls.startsWith('language-'));
        if (entry && typeof entry === 'string') {
          language = entry.slice('language-'.length);
        }
      }
    }

    let text = '';
    if (codeNode?.children) {
      // 查找高亮会在代码块里插入 mark，这里按递归取文本，避免命中处的字符被丢掉
      text = codeNode.children.map(hastText).join('');
    }
    if (text.endsWith('\n')) {
      text = text.slice(0, -1);
    }

    const langLower = language.toLowerCase().trim();
    if (langLower.startsWith('swarm') || langLower.startsWith('hydra')) {
      return <SwarmBlock content={text} language={language} />;
    }
    if (isMermaidLanguage(langLower)) {
      return <MermaidBlock content={text} />;
    }
    if (langLower === 'pr-review') {
      const parsedReview = parsePRReview(text);
      if (parsedReview) {
        return <PRReviewCard review={parsedReview} />;
      }
    }
    // 代码块命中：CodeBlock 走 highlight.js 的 innerHTML，mark 塞不进去，这里退回纯文本渲染让高亮看得见；
    // 没有命中时仍走原来的语法着色，行为不变。
    if (codeNode && hasMarkDescendant(codeNode)) {
      return <CodeBlock content={text} language={language}>{children}</CodeBlock>;
    }
    return <CodeBlock content={text} language={language} />;
  },
  // 图片交给 MarkdownImage：远程图直接显示，工作区内本地图经 files.read 读成 data URL，其余回退成链接
  img: ({ src, alt }) => <MarkdownImage src={src} alt={alt} />
};

// remark-gfm 的邮箱自动链接在运行时构造带后行断言的正则，iOS 16.4 之前的 Safari 会抛错并让整页空白；
// 不支持时退回不带 GFM 的解析（表格、删除线按纯文本显示）。
const supportsLookbehind = (() => {
  try {
    new RegExp('(?<=a)b');
    return true;
  } catch {
    return false;
  }
})();

export interface ExtractedHtmlImage {
  url: string;
  alt: string;
}

export interface RemarkHtmlImagesOptions {
  isDark?: boolean;
}

function decodeBasicHtmlEntities(value: string): string {
  return value
    .replace(/&quot;/gi, '"')
    .replace(/&#39;|&apos;/gi, "'")
    .replace(/&lt;/gi, '<')
    .replace(/&gt;/gi, '>')
    .replace(/&amp;/gi, '&');
}

function readHtmlAttr(attrs: string, name: string): string | undefined {
  const pattern = new RegExp(
    `(?:^|\\s)${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s"'=<>\`]+))`,
    'i'
  );
  const match = pattern.exec(attrs);
  if (!match) return undefined;
  const raw = match[1] ?? match[2] ?? match[3] ?? '';
  return decodeBasicHtmlEntities(raw).trim();
}

function firstSrcsetUrl(srcset: string): string {
  const firstCandidate = srcset.split(',')[0]?.trim() ?? '';
  if (!firstCandidate) return '';
  return firstCandidate.split(/\s+/)[0] ?? '';
}

function extractPictureImage(pictureHtml: string, isDark: boolean): ExtractedHtmlImage | null {
  const scheme = isDark ? 'dark' : 'light';
  const mediaSchemePattern = new RegExp(`prefers-color-scheme\\s*:\\s*${scheme}`, 'i');
  let matchedSourceUrl = '';
  const sourcePattern = /<source(?=\s|\/?>)((?:[^>"']|"[^"]*"|'[^']*')*)>/gi;
  let sourceMatch: RegExpExecArray | null;
  while ((sourceMatch = sourcePattern.exec(pictureHtml)) !== null) {
    const attrs = sourceMatch[1] ?? '';
    const media = readHtmlAttr(attrs, 'media') ?? '';
    if (!mediaSchemePattern.test(media)) continue;
    const srcset = readHtmlAttr(attrs, 'srcset') ?? '';
    const url = firstSrcsetUrl(srcset);
    if (url) {
      matchedSourceUrl = url;
      break;
    }
  }

  const imgMatch = /<img(?=\s|\/?>)((?:[^>"']|"[^"]*"|'[^']*')*)>/i.exec(pictureHtml);
  const imgAttrs = imgMatch?.[1] ?? '';
  const fallbackUrl = imgMatch ? (readHtmlAttr(imgAttrs, 'src') ?? '') : '';
  const alt = imgMatch ? (readHtmlAttr(imgAttrs, 'alt') ?? '') : '';
  const url = matchedSourceUrl || fallbackUrl;
  if (!url) return null;
  return { url, alt };
}

/**
 * 从 HTML 片段中按文档顺序提取 <picture> 与 <img> 对应的图片地址及 alt（纯正则，不引入 HTML 解析与渲染）。
 * <picture> 优先取匹配当前深浅色的 <source media=...dark/light> 的 srcset 首地址，否则回退到内部 <img src>。
 */
export function extractImagesFromHtml(html: string, isDark: boolean): ExtractedHtmlImage[] {
  if (!html || (!/<img(?=\s|\/?>)/i.test(html) && !/<picture(?=\s|>)/i.test(html))) {
    return [];
  }
  const cleaned = html.replace(/<!--[\s\S]*?-->/g, '');
  const images: ExtractedHtmlImage[] = [];
  const tokenPattern = /<picture(?=\s|>)[\s\S]*?<\/picture>|<img(?=\s|\/?>)((?:[^>"']|"[^"]*"|'[^']*')*)>/gi;
  let match: RegExpExecArray | null;
  while ((match = tokenPattern.exec(cleaned)) !== null) {
    const full = match[0];
    if (/^<picture/i.test(full)) {
      const pic = extractPictureImage(full, isDark);
      if (pic) images.push(pic);
    } else {
      const attrs = match[1] ?? '';
      const url = readHtmlAttr(attrs, 'src') ?? '';
      if (!url) continue;
      const alt = readHtmlAttr(attrs, 'alt') ?? '';
      images.push({ url, alt });
    }
  }
  return images;
}

const INLINE_PARENT_TYPES = new Set([
  'paragraph',
  'heading',
  'tableCell',
  'emphasis',
  'strong',
  'delete',
  'link',
  'linkReference'
]);

function toMdastImage(img: ExtractedHtmlImage): MdastImage {
  return { type: 'image', url: img.url, alt: img.alt };
}

/**
 * remark 插件：把 mdast 中含图片（<img> / <picture>）的块级或行内 html 节点替换成安全图片节点，
 * 不含图片的 html 节点原样保留（react-markdown 未开启 rehype-raw，会自动丢弃）。
 */
export function remarkHtmlImages(options?: RemarkHtmlImagesOptions) {
  const isDark = options?.isDark ?? readIsDarkTheme();
  return (tree: MdastRoot): void => {
    const visit = (parent: { type: string; children: MdastRootContent[] }): void => {
      const isInlineParent = INLINE_PARENT_TYPES.has(parent.type);
      const next: MdastRootContent[] = [];

      for (let i = 0; i < parent.children.length; i += 1) {
        const child = parent.children[i];
        if (child.type === 'html') {
          // CommonMark 行内 HTML 每个标签拆成独立 html 节点；把跨节点的行内 <picture>...</picture> 合并提取。
          if (isInlineParent && /<picture(?=\s|>)/i.test(child.value) && !/<\/picture>/i.test(child.value)) {
            let combined = child.value;
            let endIdx = -1;
            for (let j = i + 1; j < parent.children.length; j += 1) {
              const peer = parent.children[j];
              if (peer.type === 'html') {
                combined += peer.value;
                if (/<\/picture>/i.test(peer.value)) {
                  endIdx = j;
                  break;
                }
              } else if (peer.type === 'text' && !peer.value.trim()) {
                combined += peer.value;
              } else {
                break;
              }
            }
            if (endIdx !== -1) {
              const images = extractImagesFromHtml(combined, isDark);
              if (images.length > 0) {
                next.push(...images.map(toMdastImage));
                i = endIdx;
                continue;
              }
            }
          }

          const images = extractImagesFromHtml(child.value, isDark);
          if (images.length === 0) {
            next.push(child);
          } else if (isInlineParent) {
            next.push(...images.map(toMdastImage));
          } else {
            const paragraph: MdastParagraph = {
              type: 'paragraph',
              children: images.map(toMdastImage) as PhrasingContent[]
            };
            next.push(paragraph);
          }
          continue;
        }

        if ('children' in child && Array.isArray(child.children)) {
          visit(child as { type: string; children: MdastRootContent[] });
        }
        next.push(child);
      }

      parent.children = next;
    };

    visit(tree);
  };
}

const REMARK_PLUGINS_LEAD: PluggableList = supportsLookbehind ? [remarkGfm] : [];
const REMARK_HTML_IMAGES_LIGHT: Pluggable = () => remarkHtmlImages({ isDark: false });
const REMARK_HTML_IMAGES_DARK: Pluggable = () => remarkHtmlImages({ isDark: true });
const REMARK_PLUGINS_TAIL: PluggableList = [remarkBreaks];
// 不含公式时用这组模块级常量：引用稳定，Markdown 不会因为插件数组变化重新解析。
const REMARK_PLUGINS_LIGHT: PluggableList = [...REMARK_PLUGINS_LEAD, REMARK_HTML_IMAGES_LIGHT, ...REMARK_PLUGINS_TAIL];
const REMARK_PLUGINS_DARK: PluggableList = [...REMARK_PLUGINS_LEAD, REMARK_HTML_IMAGES_DARK, ...REMARK_PLUGINS_TAIL];
const REHYPE_PLUGINS: PluggableList = [];

// 数学公式（remark-math 只认成对的 $…$ 与 $$…$$，代码块里的美元符号不会被当作公式；
// rehype-katex 把 math 节点转成 KaTeX HTML，样式随插件一起按需加载）体积最大，因此懒加载：
// 插件按需加载，加载完成后按同一份插件对象缓存数组，保证引用稳定。
let cachedRemarkMath: MathPlugins | null = null;
let cachedRemarkPluginsLight: PluggableList = REMARK_PLUGINS_LIGHT;
let cachedRemarkPluginsDark: PluggableList = REMARK_PLUGINS_DARK;
let cachedRehypeMath: MathPlugins | null = null;
let cachedRehypePlugins: PluggableList = REHYPE_PLUGINS;

function remarkPluginsFor(math: MathPlugins | null, isDark: boolean): PluggableList {
  if (!math) return isDark ? REMARK_PLUGINS_DARK : REMARK_PLUGINS_LIGHT;
  if (cachedRemarkMath !== math) {
    cachedRemarkMath = math;
    cachedRemarkPluginsLight = [...REMARK_PLUGINS_LEAD, REMARK_HTML_IMAGES_LIGHT, ...math.remark, ...REMARK_PLUGINS_TAIL];
    cachedRemarkPluginsDark = [...REMARK_PLUGINS_LEAD, REMARK_HTML_IMAGES_DARK, ...math.remark, ...REMARK_PLUGINS_TAIL];
  }
  return isDark ? cachedRemarkPluginsDark : cachedRemarkPluginsLight;
}

function rehypePluginsFor(math: MathPlugins | null): PluggableList {
  if (!math) return REHYPE_PLUGINS;
  if (cachedRehypeMath !== math) {
    cachedRehypeMath = math;
    cachedRehypePlugins = [...math.rehype];
  }
  return cachedRehypePlugins;
}

/** 查找高亮参数：query 与 ThreadTimeline 的 findQuery 同源，activeOccurrence 是「本条消息内第几处」（从 0 开始）。 */
export interface MarkdownHighlight {
  query: string;
  caseSensitive?: boolean;
  activeOccurrence?: number | null;
}

// 查找高亮的底色：普通命中用柔和黄底，当前命中用醒目黄底并带 data-find-active 供滚动定位；
// 类名写字面量，Tailwind 才能扫到（index.css 里没有 mark 的全局样式）。
const FIND_MARK_CLASS = [
  'find-mark',
  'rounded-mc-xs',
  'bg-amber-200/70',
  'text-inherit',
  'dark:bg-amber-300/30'
];
const FIND_MARK_ACTIVE_CLASS = [
  'find-mark',
  'find-mark-active',
  'rounded-mc-xs',
  'bg-amber-400',
  'text-black',
  'dark:bg-amber-300',
  'dark:text-black'
];

// 这些元素里的文本不可能也不该被高亮（公式由 katex 重新渲染，脚本类元素更不碰）。
const HIGHLIGHT_SKIP_TAGS = new Set(['script', 'style', 'textarea', 'noscript']);

function isMathElement(node: Element): boolean {
  const className = node.properties?.className;
  if (!Array.isArray(className)) return false;
  return className.some((entry) => typeof entry === 'string' && entry.startsWith('math'));
}

// 把一段文本按命中切成 text / mark 节点；properties 里的 dataFindActive 会被 hast 工具渲染成 data-find-active 属性。
function buildMarkedNodes(value: string, ranges: OccurrenceRange[], activeOccurrence: number | null): RootContent[] {
  const nodes: RootContent[] = [];
  let cursor = 0;
  for (const range of ranges) {
    if (range.start > cursor) {
      nodes.push({ type: 'text', value: value.slice(cursor, range.start) });
    }
    const active = activeOccurrence !== null && range.occurrence === activeOccurrence;
    const mark: Element = {
      type: 'element',
      tagName: 'mark',
      properties: {
        className: active ? FIND_MARK_ACTIVE_CLASS : FIND_MARK_CLASS,
        ...(active ? { dataFindActive: 'true' } : {})
      },
      children: [{ type: 'text', value: value.slice(range.start, range.end) }]
    };
    nodes.push(mark);
    cursor = range.end;
  }
  if (cursor < value.length) {
    nodes.push({ type: 'text', value: value.slice(cursor) });
  }
  return nodes;
}

// 把 hast 子树里的文本拼回来（跳过内部的 mark 包装），代码块的语言/正文提取靠它
function hastText(node: RootContent): string {
  if (node.type === 'text') return node.value;
  if (node.type === 'element') return node.children.map(hastText).join('');
  return '';
}

function hasMarkDescendant(node: RootContent): boolean {
  if (node.type !== 'element') return false;
  if (node.tagName === 'mark') return true;
  return node.children.some(hasMarkDescendant);
}

/**
 * 查找高亮的 rehype 插件：按「渲染后文本节点的文档顺序」累计 occurrence，与 findHighlight 的
 * highlightRangesFrom 共用同一套计数。代码块与行内代码同样包 mark（文本未变），链接文字照常包，
 * href/src 等属性一律不动。
 */
function rehypeFindHighlight(query: string, caseSensitive: boolean, activeOccurrence: number | null) {
  return (tree: Root): void => {
    let occurrence = 0;
    const visit = (parent: { children: RootContent[] }): void => {
      const next: RootContent[] = [];
      for (const child of parent.children) {
        if (child.type === 'text') {
          const result = highlightRangesFrom(child.value, query, caseSensitive, occurrence);
          occurrence = result.nextOccurrence;
          if (result.ranges.length === 0) {
            next.push(child);
          } else {
            next.push(...buildMarkedNodes(child.value, result.ranges, activeOccurrence));
          }
          continue;
        }
        if (child.type === 'element' && !HIGHLIGHT_SKIP_TAGS.has(child.tagName) && !isMathElement(child)) {
          visit(child);
        }
        next.push(child);
      }
      parent.children = next;
    };
    visit(tree);
  };
}

export interface MarkdownViewProps {
  text: string;
  /** 会话内查找高亮；不传（或不给 query）时行为与旧版完全一致 */
  highlight?: MarkdownHighlight;
  math?: boolean;
  /** Markdown 文件所在目录，供相对路径图片解析为工作区本地图片 */
  baseDir?: string;
  contextHeadings?: boolean;
  /** 传入后任务列表的勾选框可以点击；line 是该项在 text 里的行号，从 1 开始 */
  onTask?: (line: number, checked: boolean) => void;
}

const ContextHeading: NonNullable<Components['h2']> = ({ node, ...props }) => (
  <h2 {...props} data-context-heading="" tabIndex={-1} />
);

interface TaskList {
  text: string;
  onTask: (line: number, checked: boolean) => void;
}

const TaskListContext = React.createContext<TaskList | null>(null);
// 列表项把自己的行号交给里面的勾选框：remark-gfm 生成的 input 没有源码位置。
const TaskLineContext = React.createContext(0);

// 组件引用保持不变，勾选后不会重建勾选框，键盘焦点留在原处。
const TASK_COMPONENTS: Components = {
  li: (props) => {
    const Item = components.li as React.ElementType;
    return (
      <TaskLineContext.Provider value={props.node?.position?.start.line ?? 0}>
        <Item {...props} />
      </TaskLineContext.Provider>
    );
  },
  input: function TaskCheckbox({ node, checked, ...props }) {
    const list = React.useContext(TaskListContext);
    const line = React.useContext(TaskLineContext);
    return (
      <input
        {...props}
        checked={checked ?? false}
        disabled={!list}
        aria-label={planTaskText(list?.text.split('\n')[line - 1] ?? '')}
        onChange={(event) => list?.onTask(line, event.target.checked)}
        className="mr-1.5 h-5 w-5 align-text-bottom accent-[var(--primary)]"
      />
    );
  }
};

type RehypePlugins = React.ComponentProps<typeof ReactMarkdown>['rehypePlugins'];

export const MarkdownView = React.memo(function MarkdownView({
  text,
  highlight,
  math: mathEnabled = true,
  baseDir,
  contextHeadings = false,
  onTask
}: MarkdownViewProps) {
  const query = (highlight?.query ?? '').trim();
  const caseSensitive = Boolean(highlight?.caseSensitive);
  const activeOccurrence = highlight?.activeOccurrence ?? null;
  const isDark = useIsDarkTheme();

  // 发送时会把被引用会话的背景资料块拼在正文前面：时间线里只显示正文和引用胶囊，
  // 因此按 START/END 标记整段剥离（桌面端不做剥离，Web 端按设计不铺开资料块）。
  const displayText = React.useMemo(() => stripReferencedThreadBlock(text), [text]);

  // 公式插件懒加载：文本里可能有公式时才启用 KaTeX，未加载就先用无公式插件渲染一遍，
  // 加载完成后由 state 触发重渲染，带上 remark-math / rehype-katex 再解析一次。
  const mayHaveMath = React.useMemo(() => shouldUseMath(displayText, mathEnabled), [displayText, mathEnabled]);
  const [math, setMath] = React.useState<MathPlugins | null>(() => getLoadedMathPlugins());

  React.useEffect(() => {
    if (!mayHaveMath || math) return;
    let cancelled = false;
    loadMathPlugins()
      .then((plugins) => {
        if (!cancelled) setMath(plugins);
      })
      .catch(() => {
        // 公式插件加载失败时保持无公式渲染，正文照常显示
      });
    return () => {
      cancelled = true;
    };
  }, [mayHaveMath, math]);

  // 不含公式的文本即使插件已加载也不启用，保持插件数组引用稳定
  const activeMath = mayHaveMath ? math : null;
  const remarkPlugins = remarkPluginsFor(activeMath, isDark);
  // 只有查找生效时才换插件数组，其余时候沿用模块级常量，Markdown 解析结果不受影响。
  const rehypePlugins = React.useMemo<RehypePlugins>(() => {
    const base = rehypePluginsFor(activeMath);
    return query === ''
      ? base
      : [() => rehypeFindHighlight(query, caseSensitive, activeOccurrence), ...base];
  }, [query, caseSensitive, activeOccurrence, activeMath]);

  const interactive = onTask !== undefined;
  const taskList = React.useMemo(() => (onTask ? { text: displayText, onTask } : null), [displayText, onTask]);
  const markdownComponents = React.useMemo<Components>(
    () =>
      baseDir === undefined && !contextHeadings && !interactive
        ? components
        : {
            ...components,
            ...(baseDir === undefined ? {} : { img: ({ src, alt }) => <MarkdownImage src={src} alt={alt} baseDir={baseDir} /> }),
            ...(contextHeadings ? { h2: ContextHeading } : {}),
            ...(interactive ? TASK_COMPONENTS : {})
          },
    [baseDir, contextHeadings, interactive]
  );

  if (!displayText.trim()) {
    return <EmptyMarkdownNotice />;
  }

  return (
    <div className="min-w-0 max-w-full space-y-2">
      <TaskListContext.Provider value={taskList}>
        <ReactMarkdown
          remarkPlugins={remarkPlugins}
          rehypePlugins={rehypePlugins}
          components={markdownComponents}
          urlTransform={mentionSafeUrlTransform}
        >
          {displayText}
        </ReactMarkdown>
      </TaskListContext.Provider>
    </div>
  );
});

export default MarkdownView;
