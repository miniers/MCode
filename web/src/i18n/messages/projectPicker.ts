import { defineMessages } from '../index';

export const projectPickerMessages = defineMessages({
  'zh-Hans': {
    title: '选择项目',
    close: '关闭项目选择',
    searchPlaceholder: '搜项目名、缩写或路径…',
    searchAria: '搜索项目名称或路径',
    clearSearch: '清空搜索',
    allProjects: '全部项目',
    allProjectsMeta: (projectCount: number, threadCount: number) =>
      `${projectCount} 个项目 · ${threadCount} 个会话`,
    sectionPinned: '置顶',
    sectionRecent: '最近活跃',
    sectionAll: '全部项目',
    sectionMatches: '匹配结果',
    noMatchingProjects: (query: string) => `没有匹配「${query}」的项目`,
    noProjects: '暂无可选项目',
    attentionCount: (n: number) => `待处理 ${n}`,
    runningCount: (n: number) => `运行 ${n}`,
    pinProject: (name: string) => `置顶 ${name}`,
    unpinProject: (name: string) => `取消置顶 ${name}`
  },
  en: {
    title: 'Select Project',
    close: 'Close project picker',
    searchPlaceholder: 'Search name, initials, or path…',
    searchAria: 'Search project name or path',
    clearSearch: 'Clear search',
    allProjects: 'All Projects',
    allProjectsMeta: (projectCount: number, threadCount: number) =>
      `${projectCount} projects · ${threadCount === 1 ? '1 chat' : `${threadCount} chats`}`,
    sectionPinned: 'Pinned',
    sectionRecent: 'Recent',
    sectionAll: 'All Projects',
    sectionMatches: 'Matches',
    noMatchingProjects: (query: string) => `No projects matching "${query}"`,
    noProjects: 'No projects available',
    attentionCount: (n: number) => `Waiting ${n}`,
    runningCount: (n: number) => `Running ${n}`,
    pinProject: (name: string) => `Pin ${name}`,
    unpinProject: (name: string) => `Unpin ${name}`
  }
});
