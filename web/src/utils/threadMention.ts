/**
 * @ 会话引用：候选、链接格式与展示。
 * 发送时只写引用链接，被引用会话的资料块由宿主拼接（internal/remote 的 mentionedThreadsLocked）。
 */
import type { RemoteMentionThreadItem, RemoteThreadSummary } from '../types/generated';
import { msg } from '../i18n';
import { logicUtilsMessages } from '../i18n/messages/logicUtils';
import { formatThreadActivityTime } from './threadRowStatus';

/** 会话引用链接的协议前缀，与宿主 ThreadMentionScheme 一致。 */
export const THREAD_MENTION_SCHEME = 'mcode://thread/';

/** 旧消息正文里资料块的起止标记，只用于显示时剥离。 */
const MENTIONED_THREADS_END_MARKER = '\n===== REFERENCED CHATS: END =====';
const MENTIONED_THREADS_START_MARKER = '===== REFERENCED CHATS: START =====';

/** 补全面板默认条数。 */
const THREAD_MENTION_CANDIDATE_LIMIT = 5;
/** 草稿胶囊里标题的最大显示码点数。 */
const DRAFT_THREAD_MENTION_LABEL_MAX = 24;

/** 链接文本里不能出现 `]`（会截断 Markdown 链接），换行也不能留在链接里。 */
function escapeMentionTitle(title: string): string {
  return title.replace(/]/g, ' ').replace(/\r/g, ' ').replace(/\n/g, ' ');
}

/**
 * 格式化会话引用链接：`[@标题](mcode://thread/<会话ID>)`。
 */
export function formatThreadMentionLink(title: string, threadID: string): string {
  return `[@${escapeMentionTitle(title)}](${THREAD_MENTION_SCHEME}${threadID})`;
}

/**
 * 是否为本端认识的会话引用链接。
 * 返回 boolean 而不是类型守卫：markdown.ts 的 isSafeHref 先用它判断、失败分支再按 string 继续处理，
 * 写成 `href is string` 会让失败分支的 href 被收窄成 never。
 */
export function isThreadMentionHref(href: string | null | undefined): boolean {
  return typeof href === 'string' && href.startsWith(THREAD_MENTION_SCHEME);
}

/** 从会话引用链接里取出会话 ID；不是引用链接时返回空串。 */
export function threadMentionIDFromHref(href: string | null | undefined): string {
  if (typeof href !== 'string' || !isThreadMentionHref(href)) return '';
  return href.slice(THREAD_MENTION_SCHEME.length).trim();
}

/**
 * 跳转到被引用的会话：沿用 Web 端其它入口的 hash 路由约定 `#/t/<会话ID>`，
 * 由 App 的 hash 监听统一处理（见 web/src/App.tsx 的 route 解析）。
 */
export function navigateToThreadMention(threadID: string): void {
  if (!threadID) return;
  window.location.hash = `#/t/${encodeURIComponent(threadID)}`;
}

/** 可选中的会话候选（补全面板条目），对应桌面端 completionItem 里会话项用到的字段。 */
export interface ThreadMentionCandidate {
  threadID: string;
  /** 会话标题；空标题回退成「未命名会话」。 */
  title: string;
  /** 插入草稿的触发文本，形如 `@标题`（空白替换为 `_`）。 */
  insert: string;
  /** 面板右侧的更新时间描述（跨项目时带项目名）。 */
  detail: string;
  /** 所属项目名（跨项目时用于展示）。 */
  projectName?: string;
  /** 是否属于当前项目。 */
  isCurrentProject?: boolean;
}

/** 将宿主返回的跨项目会话候选转为补全面板条目，跨项目时附带项目名与相对时间。 */
export function remoteMentionThreadToCandidate(
  item: RemoteMentionThreadItem,
  now: number = Date.now()
): ThreadMentionCandidate {
  const title = item.title.length > 0 ? item.title : msg(logicUtilsMessages).unnamedChat;
  const relTime = item.updatedAt ? formatThreadActivityTime(item.updatedAt, now) : '';
  const detail = !item.isCurrentProject && item.projectName
    ? (relTime ? `${item.projectName} · ${relTime}` : item.projectName)
    : relTime;
  return {
    threadID: item.id,
    title,
    insert: `@${Array.from(title).map(mentionTitleRune).join('')}`,
    detail,
    projectName: item.projectName,
    isCurrentProject: item.isCurrentProject
  };
}

/** 标题里的空白会被替换成 `_`，保证触发文本可以被单独选中。 */
function mentionTitleRune(value: string): string {
  return /\s/.test(value) ? '_' : value;
}

/**
 * 补全候选：同项目、排除当前会话、按查询匹配、更新时间倒序、数量上限。
 * 对应桌面端 recentThreadMentionItems（internal/ui/thread_mention.go）。
 */
export function recentThreadMentionItems(
  threads: ReadonlyArray<RemoteThreadSummary>,
  projectID: string,
  excludeID: string,
  query: string,
  now: number = Date.now(),
  limit: number = THREAD_MENTION_CANDIDATE_LIMIT
): ThreadMentionCandidate[] {
  const capped = limit > 0 ? limit : THREAD_MENTION_CANDIDATE_LIMIT;
  const needle = query.trim().toLowerCase();
  const matched = threads.filter((thread) => {
    if (thread.id === excludeID) return false;
    if (thread.projectID !== projectID) return false;
    if (thread.isArchived || thread.isProvisional || thread.isHelper || thread.isSteward || thread.parentThreadID) {
      return false;
    }
    if (needle === '') return true;
    return thread.title.toLowerCase().includes(needle);
  });

  // Array.prototype.sort 在现代引擎里是稳定排序，排序键与桌面端一致（UpdatedAt 倒序）。
  const sorted = [...matched].sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt));
  return sorted.slice(0, capped).map((thread) => {
    const title = thread.title.length > 0 ? thread.title : msg(logicUtilsMessages).unnamedChat;
    return {
      threadID: thread.id,
      title,
      insert: `@${Array.from(title).map(mentionTitleRune).join('')}`,
      detail: formatThreadActivityTime(thread.updatedAt, now)
    };
  });
}

/** 草稿上方的一颗会话引用胶囊。 */
export interface DraftThreadMention {
  threadID: string;
  title: string;
}

/** 把引用胶囊写成链接接在正文末尾：选中候选时草稿里的 `@查询` 已删掉，胶囊不会同时出现在正文里。 */
export function linkDraftThreadMentions(text: string, mentions: ReadonlyArray<DraftThreadMention>): string {
  const links = mentions.map((mention) =>
    formatThreadMentionLink(mention.title || msg(logicUtilsMessages).unnamedChat, mention.threadID)
  );
  return [text.trimEnd(), ...links].filter(Boolean).join(' ');
}

/** 草稿胶囊里的标题：超过 24 个码点就截断加省略号，对应桌面端 draftThreadMentionLabel。 */
export function draftThreadMentionLabel(title: string): string {
  const chars = Array.from(title);
  if (chars.length > DRAFT_THREAD_MENTION_LABEL_MAX) {
    return `@${chars.slice(0, DRAFT_THREAD_MENTION_LABEL_MAX).join('')}…`;
  }
  return `@${title}`;
}

/** 剥掉旧消息前面的资料块，只留用户正文；早期客户端把资料块写进了消息正文。 */
export function stripReferencedThreadBlock(text: string): string {
  const end = text.indexOf(MENTIONED_THREADS_END_MARKER);
  if (end < 0) return text;
  const start = text.indexOf(MENTIONED_THREADS_START_MARKER);
  if (start < 0 || start > end) return text;
  return text.slice(end + MENTIONED_THREADS_END_MARKER.length).replace(/^[\r\n]+/, '');
}
