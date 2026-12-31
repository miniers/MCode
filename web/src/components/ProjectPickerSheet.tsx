import React, { useEffect, useMemo, useRef, useState } from 'react';
import { RemoteProjectSummary } from '../types/contract';
import { useMessages } from '../i18n/LanguageProvider';
import { projectPickerMessages } from '../i18n/messages/projectPicker';
import { SheetFrame } from './sheet/SheetFrame';
import { useSheetDrag } from '../hooks/useSheetDrag';
import {
  CheckCircleIcon,
  ExclamationTriangleIcon,
  SearchIcon,
  StarIcon,
  XMarkIcon
} from './Icons';
import {
  groupProjectsForPicker,
  matchProjectQuery,
  shortProjectPath
} from '../utils/projectOrder';
import { formatRelativeTime } from '../utils/date';

export interface ProjectActivityCounts {
  attention: number;
  running: number;
}

export interface ProjectPickerSheetProps {
  open: boolean;
  onClose: () => void;
  projects: readonly RemoteProjectSummary[];
  selectedProjectID: string | null;
  onSelect: (projectID: string | null) => void;
  pinnedProjectIDs: readonly string[];
  recentProjectIDs: readonly string[];
  onTogglePin: (projectID: string) => void;
  title?: string;
  allowAll?: boolean;
  allThreadCount?: number;
  fallbackCounts?: ReadonlyMap<string, ProjectActivityCounts>;
  disabled?: boolean;
}

function renderHighlighted(text: string, indices: readonly number[]): React.ReactNode {
  if (!indices.length) return text;
  const hitSet = new Set(indices);
  const parts: React.ReactNode[] = [];
  let buf = '';
  let isHit = false;
  for (let i = 0; i < text.length; i += 1) {
    const curHit = hitSet.has(i);
    if (i > 0 && curHit !== isHit) {
      parts.push(
        isHit ? (
          <mark key={i} className="project-picker__hl">
            {buf}
          </mark>
        ) : (
          buf
        )
      );
      buf = '';
    }
    buf += text[i];
    isHit = curHit;
  }
  if (buf) {
    parts.push(
      isHit ? (
        <mark key="end" className="project-picker__hl">
          {buf}
        </mark>
      ) : (
        buf
      )
    );
  }
  return parts;
}

export const ProjectPickerSheet: React.FC<ProjectPickerSheetProps> = ({
  open,
  onClose,
  projects,
  selectedProjectID,
  onSelect,
  pinnedProjectIDs,
  recentProjectIDs,
  onTogglePin,
  title,
  allowAll = false,
  allThreadCount = 0,
  fallbackCounts,
  disabled = false
}) => {
  const t = useMessages(projectPickerMessages);
  const [query, setQuery] = useState('');
  const sheetRef = useRef<HTMLElement | null>(null);
  const handleRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  useSheetDrag(sheetRef, handleRef, onClose, open);

  useEffect(() => {
    if (!open) {
      setQuery('');
      return;
    }
    if (typeof window !== 'undefined' && window.matchMedia('(hover: hover)').matches) {
      searchInputRef.current?.focus();
    }
  }, [open]);

  const pinnedSet = useMemo(() => new Set(pinnedProjectIDs), [pinnedProjectIDs]);
  const trimmedQuery = query.trim();

  const searchHits = useMemo(() => {
    if (!trimmedQuery) return [];
    return projects
      .map((project, order) => ({ project, order, match: matchProjectQuery(project, trimmedQuery) }))
      .filter((entry) => entry.match.matched)
      .sort((a, b) => b.match.score - a.match.score || a.order - b.order);
  }, [projects, trimmedQuery]);

  const grouped = useMemo(
    () => groupProjectsForPicker(projects, pinnedProjectIDs, recentProjectIDs),
    [projects, pinnedProjectIDs, recentProjectIDs]
  );

  if (!open) return null;

  const pickProject = (projectID: string | null) => {
    if (disabled) return;
    onSelect(projectID);
    onClose();
  };

  const renderProjectRow = (
    project: RemoteProjectSummary,
    nameIndices: readonly number[] = [],
    pathIndices: readonly number[] = []
  ) => {
    const isActive = selectedProjectID === project.id;
    const isPinned = pinnedSet.has(project.id);
    const displayPath = shortProjectPath(project.path);
    const fallback = fallbackCounts?.get(project.id);
    const attention = project.attentionCount ?? fallback?.attention ?? 0;
    const running = project.runningCount ?? fallback?.running ?? 0;
    const relativeTime = project.lastActivityAt ? formatRelativeTime(project.lastActivityAt) : '';

    return (
      <div
        key={project.id}
        className={`project-picker__row ${isActive ? 'project-picker__row--active' : ''}`}
      >
        <button
          type="button"
          className="project-picker__row-main"
          disabled={disabled}
          aria-pressed={isActive}
          onClick={() => pickProject(project.id)}
        >
          <span className="project-picker__row-top">
            <span className="project-picker__name">
              {renderHighlighted(project.name, nameIndices)}
            </span>
            {attention > 0 && (
              <span className="project-picker__pill project-picker__pill--attention">
                <ExclamationTriangleIcon className="h-3 w-3 shrink-0" />
                <span>{t.attentionCount(attention)}</span>
              </span>
            )}
            {running > 0 && (
              <span className="project-picker__pill project-picker__pill--running">
                <span className="project-picker__dot" aria-hidden="true" />
                <span>{t.runningCount(running)}</span>
              </span>
            )}
          </span>
          {(displayPath || relativeTime) && (
            <span className="project-picker__row-sub">
              {displayPath && (
                <span className="project-picker__path">
                  {renderHighlighted(displayPath, pathIndices)}
                </span>
              )}
              {displayPath && relativeTime && <span aria-hidden="true">·</span>}
              {relativeTime && <span className="project-picker__time">{relativeTime}</span>}
            </span>
          )}
        </button>

        <button
          type="button"
          className={`project-picker__star ${isPinned ? 'project-picker__star--pinned' : ''}`}
          aria-pressed={isPinned}
          aria-label={isPinned ? t.unpinProject(project.name) : t.pinProject(project.name)}
          onClick={() => onTogglePin(project.id)}
        >
          <StarIcon className={`h-4 w-4 ${isPinned ? 'fill-current' : ''}`} />
        </button>

        <span className="project-picker__check" aria-hidden="true">
          {isActive ? <CheckCircleIcon className="h-4 w-4" /> : null}
        </span>
      </div>
    );
  };

  return (
    <SheetFrame
      onRequestClose={onClose}
      size="panel"
      cardRef={sheetRef}
      cardClassName="project-picker-sheet"
      labelledBy="project-picker-title"
    >
      <div ref={handleRef} className="sheet-handle" aria-hidden="true" />

      <div className="project-picker__head">
        <div className="project-picker__title-row">
          <h2 id="project-picker-title" className="project-picker__title">
            {title || t.title}
            <span className="project-picker__count">{projects.length}</span>
          </h2>
          <button
            type="button"
            className="icon-button"
            aria-label={t.close}
            onClick={onClose}
          >
            <XMarkIcon className="h-4 w-4" />
          </button>
        </div>

        {projects.length > 0 && (
          <div className="search-field project-picker__search">
            <SearchIcon className="h-4 w-4 shrink-0 text-[var(--foreground-muted)]" />
            <input
              ref={searchInputRef}
              type="search"
              inputMode="search"
              autoComplete="off"
              placeholder={t.searchPlaceholder}
              aria-label={t.searchAria}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' && trimmedQuery && searchHits[0]) {
                  event.preventDefault();
                  pickProject(searchHits[0].project.id);
                }
              }}
            />
            {query && (
              <button
                type="button"
                className="search-field__clear"
                aria-label={t.clearSearch}
                onClick={() => {
                  setQuery('');
                  searchInputRef.current?.focus();
                }}
              >
                <XMarkIcon className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        )}
      </div>

      <div className="project-picker__list">
        {projects.length === 0 ? (
          <div className="project-picker__empty">
            <p>{t.noProjects}</p>
          </div>
        ) : trimmedQuery ? (
          searchHits.length === 0 ? (
            <div className="project-picker__empty">
              <p>{t.noMatchingProjects(trimmedQuery)}</p>
              <button
                type="button"
                className="secondary-button"
                onClick={() => {
                  setQuery('');
                  searchInputRef.current?.focus();
                }}
              >
                {t.clearSearch}
              </button>
            </div>
          ) : (
            <>
              <div className="project-picker__group">
                <span>{t.sectionMatches}</span>
                <span>{searchHits.length}</span>
              </div>
              {searchHits.map(({ project, match }) =>
                renderProjectRow(project, match.nameIndices, match.pathIndices)
              )}
            </>
          )
        ) : (
          <>
            {allowAll && (
              <div
                className={`project-picker__row ${selectedProjectID === null ? 'project-picker__row--active' : ''}`}
              >
                <button
                  type="button"
                  className="project-picker__row-main"
                  disabled={disabled}
                  aria-pressed={selectedProjectID === null}
                  onClick={() => pickProject(null)}
                >
                  <span className="project-picker__row-top">
                    <span className="project-picker__name">{t.allProjects}</span>
                  </span>
                  <span className="project-picker__row-sub">
                    <span>{t.allProjectsMeta(projects.length, allThreadCount)}</span>
                  </span>
                </button>
                <span className="project-picker__check" aria-hidden="true">
                  {selectedProjectID === null ? <CheckCircleIcon className="h-4 w-4" /> : null}
                </span>
              </div>
            )}

            {grouped.pinned.length > 0 && (
              <>
                <div className="project-picker__group">
                  <span>{t.sectionPinned}</span>
                  <span>{grouped.pinned.length}</span>
                </div>
                {grouped.pinned.map((project) => renderProjectRow(project))}
              </>
            )}

            {grouped.recent.length > 0 && (
              <>
                <div className="project-picker__group">
                  <span>{t.sectionRecent}</span>
                  <span>{grouped.recent.length}</span>
                </div>
                {grouped.recent.map((project) => renderProjectRow(project))}
              </>
            )}

            {grouped.others.length > 0 && (
              <>
                {(grouped.pinned.length > 0 || grouped.recent.length > 0) && (
                  <div className="project-picker__group">
                    <span>{t.sectionAll}</span>
                    <span>{grouped.others.length}</span>
                  </div>
                )}
                {grouped.others.map((project) => renderProjectRow(project))}
              </>
            )}
          </>
        )}
      </div>
    </SheetFrame>
  );
};
