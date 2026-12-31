export interface ProjectOrderCandidate {
  id: string;
  name?: string;
  path?: string;
  lastActivityAt?: string;
  attentionCount?: number;
  runningCount?: number;
}

export interface FuzzyMatchResult {
  matched: boolean;
  score: number;
  indices: number[];
}

export interface ProjectSearchMatch {
  matched: boolean;
  score: number;
  nameIndices: number[];
  pathIndices: number[];
}

export interface GroupedProjects<T> {
  pinned: T[];
  recent: T[];
  others: T[];
}

export function pushRecentProject(ids: string[], id: string, max = 20): string[] {
  return [...new Set([id, ...ids])].slice(0, max);
}

export function togglePinnedProject(ids: readonly string[], id: string, max = 50): string[] {
  if (ids.includes(id)) {
    return ids.filter((item) => item !== id);
  }
  return [...new Set([id, ...ids])].slice(0, max);
}

export function orderProjectsByRecent<T extends { id: string }>(projects: T[], recentIDs: string[]): T[] {
  const ranks = new Map<string, number>();
  recentIDs.forEach((id, index) => { if (!ranks.has(id)) ranks.set(id, index); });
  return [...projects].sort((a, b) => (ranks.get(a.id) ?? Infinity) - (ranks.get(b.id) ?? Infinity));
}

// 宿主端已按活跃度（待处理 > 运行中 > 最近聊天时间）下发顺序时保持宿主序；旧宿主缺省活跃字段时退回本地最近序。
export function orderProjectsByHostAndRecent<T extends ProjectOrderCandidate>(
  projects: T[],
  recentIDs: string[]
): T[] {
  const hasHostSignals = projects.some(
    (project) => Boolean(project.lastActivityAt) || (project.attentionCount ?? 0) > 0 || (project.runningCount ?? 0) > 0
  );
  if (!hasHostSignals) {
    return orderProjectsByRecent(projects, recentIDs);
  }
  return [...projects];
}

// 提取末尾两级目录便于区分同名项目，兼容 POSIX 与 Windows 路径分隔符。
export function shortProjectPath(path: string): string {
  const trimmed = path.trim().replace(/[\\/]+$/, '');
  if (!trimmed) return '';
  const parts = trimmed.split(/[\\/]+/).filter(Boolean);
  if (parts.length <= 2) return parts.join('/');
  return parts.slice(-2).join('/');
}

function isWordBoundary(text: string, index: number): boolean {
  if (index === 0) return true;
  const prev = text[index - 1];
  if (prev === '/' || prev === '\\' || prev === '-' || prev === '_' || prev === '.' || prev === ' ') {
    return true;
  }
  const curr = text[index];
  return prev >= 'a' && prev <= 'z' && curr >= 'A' && curr <= 'Z';
}

// 支持连续子串、路径分段及首字母/驼峰缩写匹配（如 mc -> mcode, pg -> payment-gateway）。
export function fuzzyMatchText(text: string, query: string): FuzzyMatchResult {
  const q = query.trim().toLowerCase();
  if (!q) return { matched: true, score: 0, indices: [] };
  const lower = text.toLowerCase();
  const directIdx = lower.indexOf(q);
  if (directIdx !== -1) {
    const indices: number[] = [];
    for (let i = 0; i < q.length; i += 1) indices.push(directIdx + i);
    const bonus = directIdx === 0 ? 120 : (isWordBoundary(text, directIdx) ? 95 : 70);
    return { matched: true, score: bonus - directIdx, indices };
  }

  let qi = 0;
  let score = 30;
  let lastIdx = -2;
  const indices: number[] = [];
  for (let ti = 0; ti < lower.length && qi < q.length; ti += 1) {
    if (lower[ti] === q[qi]) {
      indices.push(ti);
      if (isWordBoundary(text, ti)) score += 18;
      if (ti === lastIdx + 1) score += 10;
      lastIdx = ti;
      qi += 1;
    }
  }
  if (qi === q.length) {
    return { matched: true, score, indices };
  }
  return { matched: false, score: -1, indices: [] };
}

export function matchProjectQuery(
  project: { name: string; path: string },
  query: string
): ProjectSearchMatch {
  const q = query.trim();
  if (!q) return { matched: true, score: 0, nameIndices: [], pathIndices: [] };
  const displayPath = shortProjectPath(project.path);
  const byName = fuzzyMatchText(project.name, q);
  const byDisplayPath = fuzzyMatchText(displayPath, q);
  const byFullPath = byDisplayPath.matched ? byDisplayPath : fuzzyMatchText(project.path, q);
  if (!byName.matched && !byFullPath.matched) {
    return { matched: false, score: -1, nameIndices: [], pathIndices: [] };
  }
  return {
    matched: true,
    score: Math.max(byName.matched ? byName.score + 20 : -1, byFullPath.matched ? byFullPath.score : -1),
    nameIndices: byName.matched ? byName.indices : [],
    pathIndices: byDisplayPath.matched ? byDisplayPath.indices : []
  };
}

export function groupProjectsForPicker<T extends ProjectOrderCandidate & { name: string }>(
  projects: readonly T[],
  pinnedIDs: readonly string[],
  recentIDs: readonly string[],
  recentLimit = 4
): GroupedProjects<T> {
  const pinnedSet = new Set(pinnedIDs);
  const pinned = projects.filter((project) => pinnedSet.has(project.id));
  const unpinned = projects.filter((project) => !pinnedSet.has(project.id));

  // 未置顶项目少于 6 个时不拆「最近活跃」与「全部」，减少视觉分段噪音。
  if (unpinned.length <= 5) {
    return { pinned, recent: [], others: unpinned };
  }

  const recentIDSet = new Set(recentIDs);
  const recentCandidates = unpinned.filter(
    (project) =>
      (project.attentionCount ?? 0) > 0 ||
      (project.runningCount ?? 0) > 0 ||
      Boolean(project.lastActivityAt) ||
      recentIDSet.has(project.id)
  );
  const recent = recentCandidates.slice(0, recentLimit);
  const recentChosen = new Set(recent.map((project) => project.id));
  const others = unpinned
    .filter((project) => !recentChosen.has(project.id))
    .sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));

  return { pinned, recent, others };
}
