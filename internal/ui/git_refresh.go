package mcodeui

// gitChanged 在 Git 操作完成后刷新所有展示 Git 状态的界面。
func (s *chatState) gitChanged(threadID string) {
	if s == nil || s.client == nil || threadID == "" {
		return
	}
	s.loadGitState(threadID)
	ps := getGitPaneState(s)
	if _, ok := s.client.(gitPaneClient); ok && ps != nil && ps.threadID == threadID {
		ps.requestRefresh()
	} else {
		reloadBranchPopoverIfLoaded(s, threadID)
	}
	fileTreeRefreshGit(s, threadID)
	invalidateThreadChangeStats(s, threadID)
	s.publishComposerAux()
	s.invalidate()
}
