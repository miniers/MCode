package mcodeui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mcode/internal/fsutil"
	"mcode/internal/locale"
)

// 草稿按会话隔离并在重启后恢复文本与附件。
// 磁盘格式（composer-drafts.json）记录文本与附件元数据；附件原始字节以内容寻址写入
// composer-draft-attachments/ 子目录，重启恢复时再重新上传获取新的后端附件 ID。

// composerDraftsFileName 是草稿文件名，保存在 mcode 数据目录（默认 ~/.mcode）下。
const composerDraftsFileName = "composer-drafts.json"

// composerDraftAttachmentsDirName 是草稿附件字节内容寻址目录，位于 mcode 数据目录下。
const composerDraftAttachmentsDirName = "composer-draft-attachments"

// composerDraftSaveDebounce 是草稿落盘防抖时长：连续输入只在停顿后写一次盘。
var composerDraftSaveDebounce = time.Second

// composerDraftsWriteMu 串行化草稿落盘：快照在锁内读取，保证后写入的一定是更新的内容，
// 避免防抖定时器、切换会话与窗口关闭几路写盘乱序后用旧快照覆盖新快照。
var composerDraftsWriteMu sync.Mutex

// composerDraft 是单个会话的草稿内存态；threadID 为空字符串表示新会话页。
type composerDraft struct {
	Text        string
	Attachments []composerAttachment // 已上传附件及待完成的上下文引用；落盘时写元数据与内容寻址字节
	Snippets    []composerSnippet    // 长文本粘贴卡片；落盘时并入 Text，重启后以原文回到输入框
}

// composerDraftAttachmentRecord 是单条草稿附件的磁盘元数据，原始字节通过 Blob 内容寻址存放。
type composerDraftAttachmentRecord struct {
	Name         string            `json:"name"`
	MimeType     string            `json:"mime_type"`
	Size         int               `json:"size"`
	ContextKind  string            `json:"context_kind,omitempty"`
	ByPath       bool              `json:"by_path,omitempty"`
	SourcePath   string            `json:"source_path,omitempty"`
	InspectorRef *inspectorFileRef `json:"inspector_ref,omitempty"`
	Blob         string            `json:"blob,omitempty"`
	data         []byte            // 锁内快照仅保留引用，锁外算 sha256 与写盘
}

// composerDraftRecord 是单条草稿的磁盘格式。
type composerDraftRecord struct {
	Text        string                          `json:"text"`
	Attachments []composerDraftAttachmentRecord `json:"attachments,omitempty"`
}

// composerDraftsFile 是 composer-drafts.json 的顶层结构。
type composerDraftsFile struct {
	Drafts map[string]composerDraftRecord `json:"drafts"`
}

// composerDraftsPath 返回草稿文件路径；找不到数据目录时返回空字符串。
func composerDraftsPath() string {
	dir := resolveDataDirFallback()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, composerDraftsFileName)
}

// composerDraftAttachmentsDir 返回草稿附件内容寻址目录路径；找不到数据目录时返回空字符串。
func composerDraftAttachmentsDir() string {
	dir := resolveDataDirFallback()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, composerDraftAttachmentsDirName)
}

// loadComposerDrafts 读取草稿文件；文件缺失或损坏时返回空 map。
func loadComposerDrafts() map[string]composerDraftRecord {
	drafts := make(map[string]composerDraftRecord)
	path := composerDraftsPath()
	if path == "" {
		return drafts
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return drafts
	}
	var parsed composerDraftsFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return drafts
	}
	if parsed.Drafts == nil {
		return drafts
	}
	return parsed.Drafts
}

// saveComposerDrafts 写入草稿文件与内容寻址附件字节：先写 blob 与同目录临时文件，再重命名覆盖，
// 最后清理不再被任何草稿引用的孤立 blob 文件。map 为空时同样写出（{"drafts":{}}）。
func saveComposerDrafts(m map[string]composerDraftRecord) error {
	path := composerDraftsPath()
	if path == "" {
		return errors.New(locale.T("cmpDraftsNoDataDir"))
	}
	dir := filepath.Dir(path)
	blobDir := filepath.Join(dir, composerDraftAttachmentsDirName)
	file := composerDraftsFile{Drafts: make(map[string]composerDraftRecord, len(m))}
	usedBlobs := make(map[string]bool)
	blobDirReady := false

	for id, rec := range m {
		recCopy := composerDraftRecord{Text: rec.Text}
		if len(rec.Attachments) > 0 {
			atts := make([]composerDraftAttachmentRecord, 0, len(rec.Attachments))
			for _, att := range rec.Attachments {
				if att.ByPath {
					if att.SourcePath == "" {
						continue
					}
					att.Blob = ""
					att.data = nil
					atts = append(atts, att)
					continue
				}
				if len(att.data) > 0 {
					if !blobDirReady {
						if err := os.MkdirAll(blobDir, 0o700); err != nil {
							return err
						}
						blobDirReady = true
					}
					sum := sha256.Sum256(att.data)
					blobName := hex.EncodeToString(sum[:])
					blobPath := filepath.Join(blobDir, blobName)
					if _, err := os.Stat(blobPath); err != nil {
						if err := fsutil.WriteFileAtomic(blobPath, att.data, 0o600); err != nil {
							return err
						}
					}
					att.Blob = blobName
					att.data = nil
				} else if att.Blob == "" {
					continue
				}
				usedBlobs[att.Blob] = true
				atts = append(atts, att)
			}
			recCopy.Attachments = atts
		}
		file.Drafts[id] = recCopy
	}

	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(path, data, 0o600); err != nil {
		return err
	}
	pruneComposerDraftAttachmentBlobs(blobDir, usedBlobs)
	return nil
}

// pruneComposerDraftAttachmentBlobs 删除不再被任何草稿引用的内容寻址附件文件。
func pruneComposerDraftAttachmentBlobs(blobDir string, usedBlobs map[string]bool) {
	entries, err := os.ReadDir(blobDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !usedBlobs[name] {
			_ = os.Remove(filepath.Join(blobDir, name))
		}
	}
}

type restoredDraftAttachment struct {
	att    composerAttachment
	tokens int
}

// applyComposerDrafts 把持久化的草稿文本与附件填入 state，窗口构建时调用一次。
// 恢复的附件保留本地路径或原始字节，待发送时再上传。
func applyComposerDrafts(s *chatState, drafts map[string]composerDraftRecord) {
	if s == nil || len(drafts) == 0 {
		return
	}
	blobDir := composerDraftAttachmentsDir()
	restoredByThread := make(map[string][]restoredDraftAttachment)
	for id, rec := range drafts {
		if len(rec.Attachments) == 0 {
			continue
		}
		var list []restoredDraftAttachment
		for _, attRec := range rec.Attachments {
			var refCopy *inspectorFileRef
			if attRec.InspectorRef != nil {
				c := *attRec.InspectorRef
				refCopy = &c
			}
			if attRec.ByPath {
				if attRec.SourcePath == "" {
					continue
				}
				info, err := os.Stat(attRec.SourcePath)
				if err != nil {
					continue
				}
				isDir := info.IsDir()
				size := 0
				if !isDir {
					size = int(info.Size())
				}
				mime := attRec.MimeType
				if isDir {
					mime = directoryMimeType
				} else if mime == "" {
					mime = detectPathAttachmentMime(attRec.Name, false)
				}
				localID := nextLocalAttachmentID()
				att := composerAttachment{
					InspectorRef: refCopy,
					LocalID:      localID,
					Name:         attRec.Name,
					MimeType:     mime,
					Size:         size,
					ByPath:       true,
					ContextKind:  attRec.ContextKind,
					SourcePath:   attRec.SourcePath,
				}
				list = append(list, restoredDraftAttachment{
					att:    att,
					tokens: 0,
				})
				continue
			}
			if blobDir == "" || attRec.Blob == "" || filepath.Base(attRec.Blob) != attRec.Blob || attRec.Blob == "." || attRec.Blob == ".." {
				continue
			}
			data, err := os.ReadFile(filepath.Join(blobDir, attRec.Blob))
			if err != nil || len(data) == 0 {
				continue
			}
			localID := nextLocalAttachmentID()
			mime := attRec.MimeType
			att := composerAttachment{
				InspectorRef: refCopy,
				LocalID:      localID,
				Name:         attRec.Name,
				MimeType:     mime,
				Size:         len(data),
				Thumb:        attachmentThumbnail(mime, data),
				Data:         attachmentPreviewData(mime, data),
				RetryData:    data,
				ContextKind:  attRec.ContextKind,
				PreviewText:  snapshotAttachmentPreviewText(attRec.Name, mime, data, refCopy),
				SourcePath:   attRec.SourcePath,
			}
			list = append(list, restoredDraftAttachment{
				att:    att,
				tokens: estimateAttachmentTokens(mime, data, len(data)),
			})
		}
		if len(list) > 0 {
			restoredByThread[id] = list
		}
	}

	s.mu.Lock()
	if s.drafts == nil {
		s.drafts = make(map[string]composerDraft)
	}
	for id, rec := range drafts {
		restored := restoredByThread[id]
		if strings.TrimSpace(rec.Text) == "" && len(restored) == 0 {
			continue
		}
		entry := s.drafts[id]
		entry.Text = rec.Text
		if len(restored) > 0 {
			atts := make([]composerAttachment, 0, len(restored))
			for _, item := range restored {
				att := item.att
				atts = append(atts, att)
				attachmentTokenCache.Store(att.LocalID, item.tokens)
			}
			entry.Attachments = atts
		}
		s.drafts[id] = entry
	}
	s.mu.Unlock()
}

// draftAttachments 保留有本地数据、路径或后端 ID 的附件。
func draftAttachments(atts []composerAttachment) []composerAttachment {
	var out []composerAttachment
	for _, att := range atts {
		if att.ByPath {
			if att.SourcePath == "" {
				continue
			}
			out = append(out, att)
			continue
		}
		if len(att.RetryData) == 0 && len(att.Data) == 0 && att.SourcePath == "" && att.ID == "" {
			continue
		}
		out = append(out, att)
	}
	return out
}

// stashDraftLocked 把会话草稿写回草稿表；上下文引用保留上传与失败状态，便于返回来源会话重试。
// threadID 为空字符串表示新会话页。调用方需持有 s.mu。
func (s *chatState) stashDraftLocked(threadID, text string, atts []composerAttachment, snippets []composerSnippet) {
	if s.drafts == nil {
		s.drafts = make(map[string]composerDraft)
	}
	uploaded := draftAttachments(atts)
	if strings.TrimSpace(text) == "" && len(uploaded) == 0 && len(snippets) == 0 {
		delete(s.drafts, threadID)
		return
	}
	s.drafts[threadID] = composerDraft{Text: text, Attachments: uploaded, Snippets: append([]composerSnippet(nil), snippets...)}
}

// takeDraftLocked 读取会话草稿并复制附件与卡片切片；条目缺失时返回零值。调用方需持有 s.mu。
func (s *chatState) takeDraftLocked(threadID string) composerDraft {
	d := s.drafts[threadID]
	d.Attachments = append([]composerAttachment(nil), d.Attachments...)
	d.Snippets = append([]composerSnippet(nil), d.Snippets...)
	return d
}

// clearDraftLocked 删除会话草稿条目。调用方需持有 s.mu。
func (s *chatState) clearDraftLocked(threadID string) {
	delete(s.drafts, threadID)
}

// snapshotDraftRecordsLocked 拷贝草稿文本与附件元数据及字节切片引用用于落盘，粘贴卡片并入文本。
// 实际 sha256 计算与写文件在锁外进行。调用方需持有 s.mu。
func (s *chatState) snapshotDraftRecordsLocked() map[string]composerDraftRecord {
	m := make(map[string]composerDraftRecord, len(s.drafts))
	for id, d := range s.drafts {
		text := composeWithSnippets(d.Text, d.Snippets)
		var atts []composerDraftAttachmentRecord
		for _, att := range d.Attachments {
			var refCopy *inspectorFileRef
			if att.InspectorRef != nil {
				c := *att.InspectorRef
				refCopy = &c
			}
			if att.ByPath {
				if att.SourcePath == "" {
					continue
				}
				atts = append(atts, composerDraftAttachmentRecord{
					Name:         att.Name,
					MimeType:     att.MimeType,
					Size:         att.Size,
					ContextKind:  att.ContextKind,
					ByPath:       true,
					SourcePath:   att.SourcePath,
					InspectorRef: refCopy,
				})
				continue
			}
			raw := att.RetryData
			if len(raw) == 0 {
				raw = att.Data
			}
			if len(raw) == 0 {
				continue
			}
			atts = append(atts, composerDraftAttachmentRecord{
				Name:         att.Name,
				MimeType:     att.MimeType,
				Size:         att.Size,
				ContextKind:  att.ContextKind,
				SourcePath:   att.SourcePath,
				InspectorRef: refCopy,
				data:         raw,
			})
		}
		if strings.TrimSpace(text) == "" && len(atts) == 0 {
			continue
		}
		m[id] = composerDraftRecord{
			Text:        text,
			Attachments: atts,
		}
	}
	return m
}

// persistDraftsAsync 把草稿写入磁盘（写盘在后台 goroutine）；未开启界面状态持久化时不写盘。
// 内部自行加锁，调用方不得持锁调用。
func (s *chatState) persistDraftsAsync() {
	if s == nil || !uiStatePersistenceEnabled(s) {
		return
	}
	go func() {
		composerDraftsWriteMu.Lock()
		defer composerDraftsWriteMu.Unlock()
		s.mu.Lock()
		records := s.snapshotDraftRecordsLocked()
		s.mu.Unlock()
		if err := saveComposerDrafts(records); err != nil {
			if c := toastOwner(s).uiContext(); c != nil {
				c.Post(func() { s.setToast(locale.T("cmpDraftsSaveFailed", "err", err.Error())) })
			}
		}
	}()
}

// flushComposerDrafts 在窗口关闭时同步保存草稿：把当前输入框文本与附件写回草稿表后落盘（非 goroutine）。
// 只在开启界面状态持久化的窗口生效。
func (s *chatState) flushComposerDrafts() {
	if s == nil || !uiStatePersistenceEnabled(s) {
		return
	}
	s.mu.Lock()
	text := s.draft
	atts := s.attachments
	snippets := s.snippets
	if s.editingFollowUpID != "" {
		// 正在编辑排队项时，输入框里是排队项文本，用户自己的草稿在暂存字段里。
		text = s.editStashDraft
		atts = s.editStashAttachments
		snippets = s.editStashSnippets
	}
	s.stashDraftLocked(s.selectedThreadID, text, atts, snippets)
	s.mu.Unlock()
	// 窗口正在关闭，写盘失败只忽略，不再弹 Toast。
	composerDraftsWriteMu.Lock()
	defer composerDraftsWriteMu.Unlock()
	s.mu.Lock()
	records := s.snapshotDraftRecordsLocked()
	s.mu.Unlock()
	_ = saveComposerDrafts(records)
}

// noteComposerDraft 记录输入框文本（UI 帧调用）：更新对应会话草稿的文本并保留其附件，
// 1 秒防抖后落盘；文本与已记录相同时不做任何事。持久化关闭时仍更新内存，只是不写盘。
func (s *chatState) noteComposerDraft(threadID, text string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.drafts == nil {
		s.drafts = make(map[string]composerDraft)
	}
	entry := s.drafts[threadID]
	if entry.Text == text {
		s.mu.Unlock()
		return
	}
	entry.Text = text
	cleared := strings.TrimSpace(text) == "" && len(draftAttachments(entry.Attachments)) == 0 && len(entry.Snippets) == 0
	if cleared {
		delete(s.drafts, threadID)
	} else {
		s.drafts[threadID] = entry
	}
	if s.draftSaveTimer != nil {
		s.draftSaveTimer.Stop()
	}
	s.draftSaveTimer = time.AfterFunc(composerDraftSaveDebounce, s.persistDraftsAsync)
	th, ok := s.threadSnapshotLocked(threadID)
	retain := strings.TrimSpace(text) != "" && ok && th.IsProvisional && s.provisionalRetains[threadID] == nil
	demote := cleared && ok && (!th.IsProvisional || s.provisionalRetains[threadID] != nil) &&
		s.selectedThreadID == threadID &&
		!th.IsRunning && !s.sending && !s.optimisticRunning[threadID] && !s.composerDockPromoArmed(threadID) &&
		len(s.attachments) == 0 && len(s.snippets) == 0 &&
		composerThreadEmpty(len(s.messages), len(s.resolvedPlans[threadID]), len(s.answeredQuestions[threadID]))
	s.mu.Unlock()
	s.publishComposerInput()
	if retain {
		go s.retainProvisionalThread(threadID)
	} else if demote {
		go s.demoteEmptyThread(threadID)
	}
}
