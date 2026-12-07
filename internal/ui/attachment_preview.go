package mcodeui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/config"
	"mcode/internal/locale"
)

const (
	attachPreviewModalWidth     float32 = 580
	attachPreviewModalHeight    float32 = 540
	attachPreviewModalMinWidth  float32 = 360
	attachPreviewModalMinHeight float32 = 280
	attachPreviewLineGutterW    float32 = 42
	attachPreviewLogContext     int     = 50
)

var attachPreviewRevealItem = openItemInFinder

// attachPreviewKind 表示附件分类预览弹窗的展示类别。
type attachPreviewKind int

const (
	attachPreviewBinary attachPreviewKind = iota
	attachPreviewImage
	attachPreviewCode
	attachPreviewMarkdown
	attachPreviewLog
	attachPreviewDoc
	attachPreviewArchive
	attachPreviewSnippet
)

type archiveTreeNode struct {
	Name     string
	Path     string
	IsDir    bool
	Size     int64
	Children []*archiveTreeNode
}

type archiveTreeRow struct {
	Name  string
	Path  string
	Depth int
	IsDir bool
	Size  int64
}

// attachPreviewItem 保存单个待预览附件的快照信息与后台加载结果，渲染期间不触发 IO。
type attachPreviewItem struct {
	Kind       attachPreviewKind
	Name       string
	MimeType   string
	Ext        string
	Size       int
	SourcePath string

	// 待发附件标识
	LocalID      string
	ByPath       bool
	SnippetID    int
	InspectorRef *inspectorFileRef

	// 已发附件标识
	ThreadID  string
	MessageID string
	Media     MessageMedia
	ParsedRef *parsedTimelineInspectorRef
	ReadOnly  bool

	// 打开或后台加载时计算好的内容快照
	Text              string
	Lines             []string
	ErrorCount        int
	Truncated         bool
	RawBytes          []byte
	ImageSrc          ui.ImageSource
	SHA256            string
	SHA256Loading     bool
	Loading           bool
	LoadErr           string
	ArchiveEntries    []archiveEntry
	ArchiveTree       []*archiveTreeNode
	ArchiveTruncated  bool
	ArchiveLoaded     bool
	ArchiveSelected   map[string]bool
	ArchiveCollapsed  map[string]bool
	ArchiveRows       []archiveTreeRow
	ArchiveExtracting bool
}

// attachmentPreviewState 是附件分类预览弹窗的运行时状态。
type attachmentPreviewState struct {
	mu                  sync.Mutex
	open                bool
	readOnly            bool
	threadID            string
	generation          uint64
	items               []attachPreviewItem
	index               int
	selStart            int
	selEnd              int
	mdRawMode           bool
	mdEditText          string
	switchGen           uint64
	renderedSwitchGen   uint64
	mdSwitchGen         uint64
	renderedMdSwitchGen uint64
	codeScroll          *ui.ScrollState
	archiveScroll       *ui.ScrollState
	bodyScroll          *ui.ScrollState
}

type attachPreviewSnapshot struct {
	open        bool
	readOnly    bool
	threadID    string
	items       []attachPreviewItem
	index       int
	selStart    int
	selEnd      int
	mdRawMode   bool
	mdEditText  string
	switchGen   uint64
	mdSwitchGen uint64
}

func (st *attachmentPreviewState) observeRenderedSwitchGen(gen uint64) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.renderedSwitchGen == gen {
		return false
	}
	st.renderedSwitchGen = gen
	return true
}

func (st *attachmentPreviewState) observeRenderedMdSwitchGen(gen uint64) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.renderedMdSwitchGen == gen {
		return false
	}
	st.renderedMdSwitchGen = gen
	return true
}

func (s *chatState) getOrCreateAttachmentPreviewState() *attachmentPreviewState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attachmentPreview == nil {
		s.attachmentPreview = &attachmentPreviewState{
			codeScroll:    ui.NewScrollState(),
			archiveScroll: ui.NewScrollState(),
			bodyScroll:    ui.NewScrollState(),
		}
	}
	return s.attachmentPreview
}

func (st *attachmentPreviewState) codeScrollState() *ui.ScrollState {
	st.mu.Lock()
	if st.codeScroll == nil {
		st.codeScroll = ui.NewScrollState()
	}
	scroll := st.codeScroll
	st.mu.Unlock()
	return scroll
}

func (st *attachmentPreviewState) archiveScrollState() *ui.ScrollState {
	st.mu.Lock()
	if st.archiveScroll == nil {
		st.archiveScroll = ui.NewScrollState()
	}
	scroll := st.archiveScroll
	st.mu.Unlock()
	return scroll
}

func (st *attachmentPreviewState) bodyScrollState() *ui.ScrollState {
	st.mu.Lock()
	if st.bodyScroll == nil {
		st.bodyScroll = ui.NewScrollState()
	}
	scroll := st.bodyScroll
	st.mu.Unlock()
	return scroll
}

func (st *attachmentPreviewState) ensureScrollStatesLocked() (*ui.ScrollState, *ui.ScrollState, *ui.ScrollState) {
	if st.codeScroll == nil {
		st.codeScroll = ui.NewScrollState()
	}
	if st.archiveScroll == nil {
		st.archiveScroll = ui.NewScrollState()
	}
	if st.bodyScroll == nil {
		st.bodyScroll = ui.NewScrollState()
	}
	return st.codeScroll, st.archiveScroll, st.bodyScroll
}

func resetAttachmentPreviewScrolls(s *chatState, scrolls ...*ui.ScrollState) {
	reset := func() {
		for _, sc := range scrolls {
			if sc != nil {
				sc.ScrollTo(0, 0)
			}
		}
	}
	if s != nil {
		if c := s.uiContext(); c != nil {
			c.Post(reset)
			return
		}
	}
	reset()
}

// stripLineRangeSuffix 剥离文件名末尾的「:起始-结束」或「:行号」后缀，便于按原始扩展名分类。
func stripLineRangeSuffix(name string) string {
	idx := strings.LastIndexByte(name, ':')
	if idx <= 0 || idx == len(name)-1 {
		return name
	}
	tail := name[idx+1:]
	if dash := strings.IndexByte(tail, '-'); dash >= 0 {
		a, b := tail[:dash], tail[dash+1:]
		if isDigitsOnly(a) && isDigitsOnly(b) {
			return name[:idx]
		}
		return name
	}
	if isDigitsOnly(tail) {
		return name[:idx]
	}
	return name
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func attachmentDisplayExt(name string) string {
	clean := stripLineRangeSuffix(strings.TrimSpace(name))
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(clean), "."))
	if ext == "" {
		return "FILE"
	}
	return ext
}

var attachPreviewDocExts = map[string]bool{
	".pdf":     true,
	".doc":     true,
	".docx":    true,
	".xls":     true,
	".xlsx":    true,
	".ppt":     true,
	".pptx":    true,
	".key":     true,
	".pages":   true,
	".numbers": true,
}

var attachPreviewBinaryExts = map[string]bool{
	".bin":   true,
	".zip":   true,
	".tar":   true,
	".gz":    true,
	".tgz":   true,
	".bz2":   true,
	".xz":    true,
	".7z":    true,
	".rar":   true,
	".exe":   true,
	".dll":   true,
	".so":    true,
	".dylib": true,
	".a":     true,
	".dmg":   true,
	".iso":   true,
	".apk":   true,
	".ipa":   true,
	".wasm":  true,
}

// looksLikeLogText 判断纯文本内容是否包含大量 ERROR/WARN 日志行。
func looksLikeLogText(text string) bool {
	if text == "" {
		return false
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 500 {
		lines = lines[:500]
	}
	nonEmpty := 0
	matches := 0
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		nonEmpty++
		if strings.Contains(ln, "ERROR") || strings.Contains(ln, "WARN") {
			matches++
		}
	}
	if matches < 2 || nonEmpty == 0 {
		return false
	}
	return matches >= 3 || matches*100 >= nonEmpty*15
}

func countLogErrorLines(lines []string) int {
	n := 0
	for _, ln := range lines {
		if strings.Contains(ln, "ERROR") {
			n++
		}
	}
	return n
}

// classifyAttachPreviewKind 按扩展名、MIME 与文本特征判定附件预览分类。
func classifyAttachPreviewKind(name, mimeType, text string, isSnippet, hasInspectorRef bool) attachPreviewKind {
	if isSnippet {
		return attachPreviewSnippet
	}
	cleanName := stripLineRangeSuffix(strings.TrimSpace(name))
	if isArchiveName(cleanName) {
		return attachPreviewArchive
	}
	ext := strings.ToLower(filepath.Ext(cleanName))
	mimeLower := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))

	if isAllowedImageMime(mimeLower) || strings.HasPrefix(mimeLower, "image/") {
		return attachPreviewImage
	}
	if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" || ext == ".tiff" || ext == ".tif" {
		return attachPreviewImage
	}
	if mimeLower == "application/pdf" || attachPreviewDocExts[ext] {
		return attachPreviewDoc
	}
	if ext == ".md" || ext == ".markdown" || mimeLower == "text/markdown" {
		return attachPreviewMarkdown
	}
	if ext == ".log" {
		return attachPreviewLog
	}
	if attachPreviewBinaryExts[ext] || mimeLower == "application/octet-stream" || mimeLower == "application/zip" || mimeLower == "application/x-zip-compressed" {
		return attachPreviewBinary
	}
	if ext != "" && ext != ".txt" {
		if _, isCode := commonCodeAndTextExts[ext]; isCode {
			return attachPreviewCode
		}
	}
	if looksLikeLogText(text) {
		return attachPreviewLog
	}
	if hasInspectorRef || ext == ".txt" || isTextLikeMime(mimeLower) || text != "" {
		return attachPreviewCode
	}
	return attachPreviewBinary
}

// trimLinesRange 按 1-based 闭区间裁剪文本行范围，自动修正顺序并钳位边界。
func trimLinesRange(text string, first, last int) (string, int, int) {
	if text == "" {
		return "", 0, 0
	}
	lines := strings.Split(text, "\n")
	total := len(lines)
	if first > last {
		first, last = last, first
	}
	if first < 1 {
		first = 1
	}
	if last < first {
		last = first
	}
	if last > total {
		last = total
	}
	if first > total {
		first = total
	}
	return strings.Join(lines[first-1:last], "\n"), first, last
}

type lineInterval struct {
	start int
	end   int
}

// trimLogAroundErrors 仅保留含 ERROR 行前后各 contextLines 行的内容，合并重叠或相邻区间；
// 未找到 ERROR 行时返回原文与 false。
func trimLogAroundErrors(text string, contextLines int) (string, bool) {
	if text == "" {
		return "", false
	}
	if contextLines < 0 {
		contextLines = 0
	}
	lines := strings.Split(text, "\n")
	var intervals []lineInterval
	for i, ln := range lines {
		if !strings.Contains(ln, "ERROR") {
			continue
		}
		iv := lineInterval{
			start: max(0, i-contextLines),
			end:   min(len(lines)-1, i+contextLines),
		}
		if n := len(intervals); n > 0 && iv.start <= intervals[n-1].end+1 {
			if iv.end > intervals[n-1].end {
				intervals[n-1].end = iv.end
			}
		} else {
			intervals = append(intervals, iv)
		}
	}
	if len(intervals) == 0 {
		return text, false
	}
	var out []string
	for idx, iv := range intervals {
		if idx > 0 {
			omitted := iv.start - intervals[idx-1].end - 1
			out = append(out, locale.T("cmpAttachLogLinesOmitted", "count", omitted))
		}
		out = append(out, lines[iv.start:iv.end+1]...)
	}
	return strings.Join(out, "\n"), true
}

func formatTrimmedAttachmentName(name string, first, last int) string {
	base := stripLineRangeSuffix(strings.TrimSpace(name))
	if base == "" {
		base = "snippet.txt"
	}
	return fmt.Sprintf("%s:%d-%d", base, first, last)
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sha256HexFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func buildComposerPreviewItem(a composerAttachment) attachPreviewItem {
	text := a.PreviewText
	if text == "" && len(a.RetryData) > 0 && a.InspectorRef == nil && !isAllowedImageMime(a.MimeType) {
		if utf8.Valid(a.RetryData) {
			text = snapshotAttachmentPreviewText(a.Name, a.MimeType, a.RetryData, a.InspectorRef)
		}
	}
	kind := classifyAttachPreviewKind(a.Name, a.MimeType, text, false, a.InspectorRef != nil)
	if kind == attachPreviewCode && text == "" && len(a.RetryData) > 0 && utf8.Valid(a.RetryData) {
		sample := a.RetryData
		if len(sample) > composerPreviewTextLimit {
			sample = sample[:composerPreviewTextLimit]
		}
		if utf8.Valid(sample) {
			text = string(sample)
		}
	}
	var lines []string
	var errCount int
	if kind == attachPreviewCode || kind == attachPreviewLog || kind == attachPreviewMarkdown {
		if text != "" {
			lines = strings.Split(text, "\n")
			if kind == attachPreviewLog {
				errCount = countLogErrorLines(lines)
			}
		}
	}
	var imgSrc ui.ImageSource
	if kind == attachPreviewImage {
		if img := decodeAttachmentImage(a.MimeType, a.Data); img != nil {
			imgSrc = ui.NewBitmap(img)
		} else if a.Thumb != nil {
			imgSrc = a.Thumb
		}
	}
	var rawCopy []byte
	if kind == attachPreviewBinary && a.SourcePath == "" && len(a.RetryData) > 0 {
		rawCopy = append([]byte(nil), a.RetryData...)
	}
	return attachPreviewItem{
		Kind:         kind,
		Name:         a.Name,
		MimeType:     a.MimeType,
		Ext:          attachmentDisplayExt(a.Name),
		Size:         a.Size,
		SourcePath:   a.SourcePath,
		LocalID:      a.LocalID,
		ByPath:       a.ByPath,
		InspectorRef: a.InspectorRef,
		Text:         text,
		Lines:        lines,
		ErrorCount:   errCount,
		Truncated:    a.Size > composerPreviewTextLimit,
		RawBytes:     rawCopy,
		ImageSrc:     imgSrc,
	}
}

func buildSnippetPreviewItem(sn composerSnippet) attachPreviewItem {
	title := snippetChipTitle(sn.Text)
	if title == "" {
		title = locale.T("cmpAttachSnippetTitle")
	}
	return attachPreviewItem{
		Kind:      attachPreviewSnippet,
		Name:      title,
		MimeType:  "text/plain",
		Ext:       "TEXT",
		Size:      len(sn.Text),
		SnippetID: sn.ID,
		Text:      sn.Text,
		Lines:     strings.Split(sn.Text, "\n"),
	}
}

// openAttachmentPreviewForComposer 打开待发附件（含长文本卡片）的分类预览弹窗。
func openAttachmentPreviewForComposer(s *chatState, focusLocalID string, focusSnippetID int) {
	st := s.getOrCreateAttachmentPreviewState()
	if st == nil {
		return
	}
	s.mu.Lock()
	threadID := s.selectedThreadID
	snippets := append([]composerSnippet(nil), s.snippets...)
	atts := append([]composerAttachment(nil), s.attachments...)
	s.mu.Unlock()

	items := make([]attachPreviewItem, 0, len(snippets)+len(atts))
	focusIdx := 0
	for _, sn := range snippets {
		if focusSnippetID != 0 && sn.ID == focusSnippetID {
			focusIdx = len(items)
		}
		items = append(items, buildSnippetPreviewItem(sn))
	}
	for _, a := range atts {
		if a.ByPath && isDirectoryMime(a.MimeType) {
			continue
		}
		if focusLocalID != "" && a.LocalID == focusLocalID {
			focusIdx = len(items)
		}
		items = append(items, buildComposerPreviewItem(a))
	}
	if len(items) == 0 {
		return
	}

	st.mu.Lock()
	st.generation++
	gen := st.generation
	st.open = true
	st.readOnly = false
	st.threadID = threadID
	st.items = items
	st.index = focusIdx
	st.selStart = 0
	st.selEnd = 0
	st.mdRawMode = false
	st.mdEditText = ""
	st.switchGen++
	codeScroll, archiveScroll, bodyScroll := st.ensureScrollStatesLocked()
	st.mu.Unlock()

	resetAttachmentPreviewScrolls(s, codeScroll, archiveScroll, bodyScroll)
	ensureAttachmentPreviewItemReady(s, st, gen, focusIdx)
	s.attachmentInvalidate()
}

// openTimelineAttachmentPreview 从已发送消息的文件胶囊打开只读分类预览弹窗。
func openTimelineAttachmentPreview(s *chatState, threadID string, m Message, focusIdx int) {
	st := s.getOrCreateAttachmentPreviewState()
	if st == nil || len(m.Media) == 0 {
		return
	}
	if focusIdx < 0 || focusIdx >= len(m.Media) {
		focusIdx = 0
	}

	items := make([]attachPreviewItem, 0, len(m.Media))
	for _, med := range m.Media {
		if isImageMedia(med) {
			name := med.Name
			if name == "" {
				name = "image"
			}
			items = append(items, attachPreviewItem{
				Kind:      attachPreviewImage,
				Name:      name,
				MimeType:  med.MimeType,
				Ext:       attachmentDisplayExt(name),
				ThreadID:  threadID,
				MessageID: m.ID,
				Media:     med,
				ReadOnly:  true,
			})
			continue
		}
		ref := cachedTimelineAttachmentRef(threadID, m.ID, med.ID)
		name := timelineFileCapsuleDisplayName(med, ref)
		kind := classifyAttachPreviewKind(name, med.MimeType, "", false, ref != nil && ref.ok)
		if med.Path != "" && isDirectoryMime(med.MimeType) {
			kind = attachPreviewBinary
		}
		items = append(items, attachPreviewItem{
			Kind:       kind,
			Name:       name,
			MimeType:   med.MimeType,
			Ext:        attachmentDisplayExt(name),
			SourcePath: med.Path,
			ThreadID:   threadID,
			MessageID:  m.ID,
			Media:      med,
			ParsedRef:  ref,
			ReadOnly:   true,
		})
	}

	st.mu.Lock()
	st.generation++
	gen := st.generation
	st.open = true
	st.readOnly = true
	st.threadID = threadID
	st.items = items
	st.index = focusIdx
	st.selStart = 0
	st.selEnd = 0
	st.mdRawMode = false
	st.mdEditText = ""
	st.switchGen++
	codeScroll, archiveScroll, bodyScroll := st.ensureScrollStatesLocked()
	st.mu.Unlock()

	resetAttachmentPreviewScrolls(s, codeScroll, archiveScroll, bodyScroll)
	ensureAttachmentPreviewItemReady(s, st, gen, focusIdx)
	s.attachmentInvalidate()
}

func closeAttachmentPreview(s *chatState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	st := s.attachmentPreview
	s.mu.Unlock()
	if st == nil {
		return
	}
	st.mu.Lock()
	wasOpen := st.open
	st.open = false
	st.generation++
	st.items = nil
	st.index = 0
	st.selStart = 0
	st.selEnd = 0
	st.mdRawMode = false
	st.mdEditText = ""
	st.mu.Unlock()
	if wasOpen {
		s.attachmentInvalidate()
	}
}

func stepAttachmentPreview(s *chatState, delta int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	st := s.attachmentPreview
	s.mu.Unlock()
	if st == nil {
		return
	}
	st.mu.Lock()
	if !st.open || len(st.items) < 2 {
		st.mu.Unlock()
		return
	}
	n := len(st.items)
	st.index = (st.index + delta%n + n) % n
	st.selStart = 0
	st.selEnd = 0
	st.mdRawMode = false
	st.mdEditText = ""
	st.switchGen++
	codeScroll, archiveScroll, bodyScroll := st.ensureScrollStatesLocked()
	gen := st.generation
	idx := st.index
	st.mu.Unlock()

	resetAttachmentPreviewScrolls(s, codeScroll, archiveScroll, bodyScroll)
	ensureAttachmentPreviewItemReady(s, st, gen, idx)
	s.attachmentInvalidate()
}

func ensureAttachmentPreviewItemReady(s *chatState, st *attachmentPreviewState, gen uint64, idx int) {
	if s == nil || st == nil {
		return
	}
	st.mu.Lock()
	if !st.open || st.generation != gen || idx < 0 || idx >= len(st.items) {
		st.mu.Unlock()
		return
	}
	item := st.items[idx]
	if item.ReadOnly {
		if item.Media.Path != "" && isDirectoryMime(item.Media.MimeType) {
			st.mu.Unlock()
			return
		}
		if item.Kind == attachPreviewImage {
			st.mu.Unlock()
			prefetchMessageMedia(s, item.ThreadID, item.MessageID, item.Media.ID, "full")
			return
		}
		needLoad := !item.Loading && item.LoadErr == "" && item.Text == "" && item.SHA256 == "" && item.Size == 0 && !item.ArchiveLoaded
		if !needLoad {
			st.mu.Unlock()
			return
		}
		if _, ok := timelineMediaReader(s); !ok || item.ThreadID == "" || item.MessageID == "" || item.Media.ID == "" {
			if item.ParsedRef == nil || !item.ParsedRef.ok {
				st.items[idx].LoadErr = locale.T("cmpAttachReadUnsupported")
			}
			st.mu.Unlock()
			return
		}
		st.items[idx].Loading = true
		st.mu.Unlock()
		go loadSentAttachmentPreview(s, st, gen, idx, item)
		return
	}

	if item.ByPath && item.SourcePath != "" && !item.Loading && item.LoadErr == "" {
		switch item.Kind {
		case attachPreviewCode, attachPreviewMarkdown, attachPreviewLog:
			if item.Text == "" && len(item.Lines) == 0 {
				st.items[idx].Loading = true
				st.mu.Unlock()
				go loadPendingTextPreview(s, st, gen, idx, item)
				return
			}
		case attachPreviewImage:
			if item.ImageSrc == nil {
				st.items[idx].Loading = true
				st.mu.Unlock()
				go loadPendingImagePreview(s, st, gen, idx, item)
				return
			}
		}
	}

	if item.Kind == attachPreviewArchive && !item.Loading && !item.ArchiveLoaded && item.LoadErr == "" {
		if item.SourcePath == "" {
			st.items[idx].LoadErr = locale.T("cmpAttachArchiveReadFailed")
			st.mu.Unlock()
			return
		}
		st.items[idx].Loading = true
		name := item.Name
		sourcePath := item.SourcePath
		st.mu.Unlock()
		go loadPendingArchivePreview(s, st, gen, idx, name, sourcePath)
		return
	}

	if item.Kind == attachPreviewBinary && item.SHA256 == "" && !item.SHA256Loading && (item.SourcePath != "" || len(item.RawBytes) > 0) {
		st.items[idx].SHA256Loading = true
		sourcePath := item.SourcePath
		raw := item.RawBytes
		st.mu.Unlock()
		go computeBinarySHA256Async(s, st, gen, idx, sourcePath, raw)
		return
	}
	st.mu.Unlock()
}

func loadPendingArchivePreview(s *chatState, st *attachmentPreviewState, gen uint64, idx int, name, sourcePath string) {
	f, err := os.Open(sourcePath)
	if err != nil {
		setAttachmentPreviewArchiveError(s, st, gen, idx, shortMediaError(err))
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		setAttachmentPreviewArchiveError(s, st, gen, idx, shortMediaError(err))
		return
	}

	entries, truncated, err := listArchiveEntries(name, f, info.Size())
	if err != nil {
		setAttachmentPreviewArchiveError(s, st, gen, idx, shortMediaError(err))
		return
	}

	tree := buildArchiveTree(entries)
	st.mu.Lock()
	if st.open && st.generation == gen && idx < len(st.items) {
		cur := &st.items[idx]
		cur.Loading = false
		cur.LoadErr = ""
		cur.ArchiveLoaded = true
		cur.ArchiveEntries = entries
		cur.ArchiveTree = tree
		cur.ArchiveTruncated = truncated
		cur.ArchiveRows = flattenArchiveTree(tree, cur.ArchiveCollapsed)
	}
	st.mu.Unlock()
	s.attachmentInvalidate()
}

func setAttachmentPreviewArchiveError(s *chatState, st *attachmentPreviewState, gen uint64, idx int, reason string) {
	if reason == "" {
		reason = locale.T("cmpAttachArchiveReadFailed")
	}
	st.mu.Lock()
	if st.open && st.generation == gen && idx < len(st.items) {
		st.items[idx].Loading = false
		st.items[idx].LoadErr = reason
	}
	st.mu.Unlock()
	s.attachmentInvalidate()
}

func loadPendingTextPreview(s *chatState, st *attachmentPreviewState, gen uint64, idx int, item attachPreviewItem) {
	setErr := func(reason string) {
		st.mu.Lock()
		if st.open && st.generation == gen && idx < len(st.items) {
			st.items[idx].Loading = false
			st.items[idx].LoadErr = reason
		}
		st.mu.Unlock()
		s.attachmentInvalidate()
	}

	f, err := os.Open(item.SourcePath)
	if err != nil {
		if os.IsNotExist(err) {
			setErr(locale.T("cmpAttachFileMissing"))
			return
		}
		setErr(shortMediaError(err))
		return
	}
	data, readErr := io.ReadAll(io.LimitReader(f, composerPreviewTextLimit+1))
	f.Close()
	if readErr != nil {
		setErr(shortMediaError(readErr))
		return
	}

	truncated := false
	sample := data
	if len(sample) > composerPreviewTextLimit {
		truncated = true
		sample = sample[:composerPreviewTextLimit]
		for trimmed := 0; len(sample) > 0 && !utf8.Valid(sample); trimmed++ {
			if trimmed >= utf8.UTFMax {
				sample = nil
				break
			}
			sample = sample[:len(sample)-1]
		}
	} else if !utf8.Valid(sample) {
		sample = nil
	}

	text := ""
	if len(sample) > 0 {
		text = string(sample)
	}
	kind := classifyAttachPreviewKind(item.Name, item.MimeType, text, false, item.InspectorRef != nil)
	var lines []string
	var errCount int
	if text != "" && (kind == attachPreviewCode || kind == attachPreviewLog || kind == attachPreviewMarkdown) {
		lines = strings.Split(text, "\n")
		if kind == attachPreviewLog {
			errCount = countLogErrorLines(lines)
		}
	}

	st.mu.Lock()
	if st.open && st.generation == gen && idx < len(st.items) {
		cur := &st.items[idx]
		cur.Loading = false
		cur.LoadErr = ""
		cur.Kind = kind
		cur.Text = text
		cur.Lines = lines
		cur.ErrorCount = errCount
		cur.Truncated = cur.Truncated || truncated
	}
	st.mu.Unlock()
	s.attachmentInvalidate()
}

func loadPendingImagePreview(s *chatState, st *attachmentPreviewState, gen uint64, idx int, item attachPreviewItem) {
	setErr := func(reason string) {
		st.mu.Lock()
		if st.open && st.generation == gen && idx < len(st.items) {
			st.items[idx].Loading = false
			st.items[idx].LoadErr = reason
		}
		st.mu.Unlock()
		s.attachmentInvalidate()
	}

	f, err := os.Open(item.SourcePath)
	if err != nil {
		if os.IsNotExist(err) {
			setErr(locale.T("cmpAttachFileMissing"))
			return
		}
		setErr(shortMediaError(err))
		return
	}
	data, readErr := io.ReadAll(io.LimitReader(f, attachmentThumbDecodeLimit+1))
	f.Close()
	if readErr != nil {
		setErr(shortMediaError(readErr))
		return
	}
	if len(data) == 0 || len(data) > attachmentThumbDecodeLimit {
		setErr(locale.T("cmpAttachImageReadFailed"))
		return
	}
	mimeType := detectImageMime(item.Name, data)
	if mimeType == "" {
		mimeType = item.MimeType
	}
	img := decodeAttachmentImage(mimeType, data)
	if img == nil {
		setErr(locale.T("cmpAttachImageDecodeFailed"))
		return
	}
	bmp := ui.NewBitmap(img)
	st.mu.Lock()
	if st.open && st.generation == gen && idx < len(st.items) {
		st.items[idx].Loading = false
		st.items[idx].LoadErr = ""
		st.items[idx].ImageSrc = bmp
	}
	st.mu.Unlock()
	s.attachmentInvalidate()
}

func loadSentAttachmentPreview(s *chatState, st *attachmentPreviewState, gen uint64, idx int, item attachPreviewItem) {
	mimeType, data, err := readTimelineAttachmentFull(s, item.ThreadID, item.MessageID, item.Media.ID)
	if err != nil {
		errMsg := shortMediaError(err)
		if isTimelineMissingFileError(err) {
			errMsg = locale.T("cmpAttachFileMissing")
			s.setToast(locale.T("cmpAttachFileMissing"))
		}
		st.mu.Lock()
		if st.open && st.generation == gen && idx < len(st.items) {
			st.items[idx].Loading = false
			st.items[idx].LoadErr = errMsg
		}
		st.mu.Unlock()
		s.attachmentInvalidate()
		return
	}
	if strings.TrimSpace(mimeType) == "" {
		mimeType = item.Media.MimeType
	}
	var parsedRef *parsedTimelineInspectorRef
	if path, first, last, ok := parseInspectorRefContent(data); ok {
		ref := parsedTimelineInspectorRef{path: path, first: first, last: last, ok: true}
		if abs := fileManagerWorkspacePath(s, item.ThreadID, path); abs != "" {
			if info, statErr := os.Stat(abs); statErr == nil {
				ref.isDir = info.IsDir()
			}
		}
		parsedRef = &ref
	}

	displayName := timelineFileCapsuleDisplayName(item.Media, parsedRef)
	cleanDisplayName := stripLineRangeSuffix(displayName)
	var text string
	var truncated bool
	if len(data) > 0 && !attachPreviewDocExts[strings.ToLower(filepath.Ext(cleanDisplayName))] &&
		!attachPreviewBinaryExts[strings.ToLower(filepath.Ext(cleanDisplayName))] &&
		!isArchiveName(cleanDisplayName) &&
		mimeType != "application/pdf" {
		sample := data
		if len(sample) > composerPreviewTextLimit {
			truncated = true
			sample = sample[:composerPreviewTextLimit]
			for trimmed := 0; len(sample) > 0 && !utf8.Valid(sample); trimmed++ {
				if trimmed >= utf8.UTFMax {
					sample = nil
					break
				}
				sample = sample[:len(sample)-1]
			}
		}
		if len(sample) > 0 && utf8.Valid(sample) {
			text = string(sample)
		}
	}

	kind := classifyAttachPreviewKind(displayName, mimeType, text, false, parsedRef != nil && parsedRef.ok)
	var lines []string
	var errCount int
	if text != "" && (kind == attachPreviewCode || kind == attachPreviewLog || kind == attachPreviewMarkdown) {
		lines = strings.Split(text, "\n")
		if kind == attachPreviewLog {
			errCount = countLogErrorLines(lines)
		}
	}

	var archiveEntries []archiveEntry
	var archiveTree []*archiveTreeNode
	var archiveTruncated bool
	var archiveLoaded bool
	var archiveErr string
	if kind == attachPreviewArchive {
		if len(data) == 0 {
			archiveErr = locale.T("cmpAttachArchiveReadFailed")
		} else if entries, trunc, listErr := listArchiveEntries(displayName, bytes.NewReader(data), int64(len(data))); listErr != nil {
			archiveErr = shortMediaError(listErr)
		} else {
			archiveEntries = entries
			archiveTree = buildArchiveTree(entries)
			archiveTruncated = trunc
			archiveLoaded = true
		}
	}
	sha := sha256HexBytes(data)

	st.mu.Lock()
	if st.open && st.generation == gen && idx < len(st.items) {
		cur := &st.items[idx]
		cur.Loading = false
		cur.LoadErr = archiveErr
		cur.Kind = kind
		cur.Name = displayName
		cur.MimeType = mimeType
		cur.Ext = attachmentDisplayExt(displayName)
		cur.Size = len(data)
		cur.ParsedRef = parsedRef
		cur.Text = text
		cur.Lines = lines
		cur.ErrorCount = errCount
		cur.Truncated = truncated
		cur.SHA256 = sha
		cur.SHA256Loading = false
		cur.ArchiveEntries = archiveEntries
		cur.ArchiveTree = archiveTree
		cur.ArchiveTruncated = archiveTruncated
		cur.ArchiveLoaded = archiveLoaded
		cur.ArchiveRows = flattenArchiveTree(archiveTree, cur.ArchiveCollapsed)
	}
	st.mu.Unlock()
	s.attachmentInvalidate()
}

func computeBinarySHA256Async(s *chatState, st *attachmentPreviewState, gen uint64, idx int, sourcePath string, raw []byte) {
	var sha string
	if len(raw) > 0 {
		sha = sha256HexBytes(raw)
	} else if sourcePath != "" {
		if sum, err := sha256HexFile(sourcePath); err == nil {
			sha = sum
		}
	}
	st.mu.Lock()
	if st.open && st.generation == gen && idx < len(st.items) {
		st.items[idx].SHA256Loading = false
		st.items[idx].SHA256 = sha
		st.items[idx].RawBytes = nil
	}
	st.mu.Unlock()
	s.attachmentInvalidate()
}

// replacePendingAttachmentWithText 用裁剪后的文本替换指定待发附件（沿用 removeAttachment 与 addAttachmentToThreadID）。
func replacePendingAttachmentWithText(s *chatState, oldLocalID, newName, mimeType, newText string) (string, bool) {
	if s == nil || oldLocalID == "" || newText == "" {
		return "", false
	}
	data := []byte(newText)
	if len(data) > maxAttachmentBytes {
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredTooLarge", "name", newName))
		return "", false
	}
	if strings.TrimSpace(mimeType) == "" {
		mimeType = "text/plain"
	}
	s.mu.Lock()
	threadID := s.selectedThreadID
	if s.sending {
		s.mu.Unlock()
		return "", false
	}
	var oldAtt *composerAttachment
	for i := range s.attachments {
		if s.attachments[i].LocalID == oldLocalID {
			copyAtt := s.attachments[i]
			oldAtt = &copyAtt
			break
		}
	}
	s.mu.Unlock()
	if oldAtt == nil {
		return "", false
	}

	s.removeAttachment(oldLocalID)
	newID, ok := s.addAttachmentToThreadID(threadID, newName, mimeType, data, nil)
	if !ok {
		return "", false
	}
	return newID, true
}

func selectCodePreviewLine(s *chatState, st *attachmentPreviewState, lineNum int, shift bool) {
	if st == nil || lineNum < 1 {
		return
	}
	st.mu.Lock()
	if shift && st.selStart > 0 {
		st.selEnd = lineNum
	} else {
		st.selStart = lineNum
		st.selEnd = lineNum
	}
	st.mu.Unlock()
	if s != nil {
		s.attachmentInvalidate()
	}
}

func snapshotAttachmentPreview(st *attachmentPreviewState, currentThreadID string) attachPreviewSnapshot {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.open && st.threadID != currentThreadID {
		st.open = false
		st.generation++
		st.items = nil
		st.index = 0
		st.selStart = 0
		st.selEnd = 0
		st.mdRawMode = false
		st.mdEditText = ""
	}
	items := make([]attachPreviewItem, len(st.items))
	copy(items, st.items)
	for i := range items {
		if len(st.items[i].ArchiveSelected) > 0 {
			sel := make(map[string]bool, len(st.items[i].ArchiveSelected))
			for k, v := range st.items[i].ArchiveSelected {
				if v {
					sel[k] = true
				}
			}
			items[i].ArchiveSelected = sel
		}
		if len(st.items[i].ArchiveCollapsed) > 0 {
			col := make(map[string]bool, len(st.items[i].ArchiveCollapsed))
			for k, v := range st.items[i].ArchiveCollapsed {
				if v {
					col[k] = true
				}
			}
			items[i].ArchiveCollapsed = col
		}
	}
	return attachPreviewSnapshot{
		open:        st.open,
		readOnly:    st.readOnly,
		threadID:    st.threadID,
		items:       items,
		index:       st.index,
		selStart:    st.selStart,
		selEnd:      st.selEnd,
		mdRawMode:   st.mdRawMode,
		mdEditText:  st.mdEditText,
		switchGen:   st.switchGen,
		mdSwitchGen: st.mdSwitchGen,
	}
}

// renderAttachmentPreviewModal 渲染非图片附件分类预览弹窗，支持连续翻看与分类交互。
func renderAttachmentPreviewModal(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	openSig := ui.NewSignal(false)
	ui.Watch(openSig.Get, func(v, prev bool) {
		if !v && prev {
			closeAttachmentPreview(s)
		}
	})
	readState := func() (*attachmentPreviewState, attachPreviewSnapshot, bool, bool) {
		s.mu.Lock()
		st := s.attachmentPreview
		currentThreadID := s.selectedThreadID
		sending := s.sending
		s.mu.Unlock()
		if st == nil {
			return nil, attachPreviewSnapshot{}, sending, false
		}
		snap := snapshotAttachmentPreview(st, currentThreadID)
		open := snap.open && len(snap.items) > 0 && snap.index >= 0 && snap.index < len(snap.items)
		return st, snap, sending, open
	}
	ui.Watch(func() bool {
		s.attachmentSignal().Get()
		_, _, _, open := readState()
		return open
	}, func(open, _ bool) {
		if openSig.Peek() != open {
			openSig.Set(open)
		}
	})

	winSize := c.Size()
	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Background(style.RGBA(0, 0, 0, ScrimOpacity)),
		)
		panel.Style(
			style.MaxWidth(func() float32 { return winSize.Get().Width - Space8 }),
			style.MaxHeight(func() float32 { return winSize.Get().Height - Space8 }),
		)
		panel.OverlayShortcut(0, ui.KeyLeft, func() {
			_, snap, _, _ := readState()
			if len(snap.items) > 1 && !c.FocusTakesText() {
				stepAttachmentPreview(s, -1)
			}
		})
		panel.OverlayShortcut(0, ui.KeyRight, func() {
			_, snap, _, _ := readState()
			if len(snap.items) > 1 && !c.FocusTakesText() {
				stepAttachmentPreview(s, 1)
			}
		})

		bodyOp := ui.NewAnimated(float32(1), ui.Animation{Duration: DurFast, Ease: EaseOut})
		mdOp := ui.NewAnimated(float32(1), ui.Animation{Duration: DurFast, Ease: EaseOut})
		ui.Watch(func() uint64 {
			s.attachmentSignal().Get()
			_, snap, _, open := readState()
			if !open || snap.index < 0 || snap.index >= len(snap.items) {
				return 0
			}
			item := snap.items[snap.index]
			if item.Loading || item.LoadErr != "" {
				return 0
			}
			return snap.switchGen
		}, func(gen, _ uint64) {
			if gen == 0 {
				return
			}
			st, _, _, _ := readState()
			if st == nil {
				return
			}
			if reduceMotionPeek() {
				st.observeRenderedSwitchGen(gen)
				bodyOp.Jump(1)
			} else if st.observeRenderedSwitchGen(gen) {
				bodyOp.Jump(0)
				bodyOp.Animate(1, ui.Animation{Duration: DurFast, Ease: EaseOut})
			}
		})
		ui.Watch(func() uint64 {
			s.attachmentSignal().Get()
			_, snap, _, open := readState()
			if !open || snap.index < 0 || snap.index >= len(snap.items) {
				return 0
			}
			item := snap.items[snap.index]
			if item.Loading || item.LoadErr != "" || item.Kind != attachPreviewMarkdown {
				return 0
			}
			return snap.mdSwitchGen
		}, func(gen, _ uint64) {
			if gen == 0 {
				return
			}
			st, _, _, _ := readState()
			if st == nil {
				return
			}
			if reduceMotionPeek() {
				st.observeRenderedMdSwitchGen(gen)
				mdOp.Jump(1)
			} else if st.observeRenderedMdSwitchGen(gen) {
				mdOp.Jump(0)
				mdOp.Animate(1, ui.Animation{Duration: DurFast, Ease: EaseOut})
			}
		})

		_, initSnap, _, _ := readState()
		initName := ""
		if initSnap.index >= 0 && initSnap.index < len(initSnap.items) {
			initName = initSnap.items[initSnap.index].Name
		}
		card := ui.Column().Key("attach-preview-modal").
			Label(locale.T("cmpAttachPreviewTitle", "name", initName)).
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					return min(attachPreviewModalWidth, max(attachPreviewModalMinWidth, sz.Width-Space8))
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					return min(attachPreviewModalHeight, max(attachPreviewModalMinHeight, sz.Height-Space8))
				}),
				style.Background(style.Palette.Surface),
				style.BorderWidth(Hairline),
				style.BorderColor(style.Palette.Border),
				style.Radius(RadiusLG),
				style.Overflow(style.Clip),
				motionDialog(),
			)
		card.Children(func() {
			ui.Dynamic(func() {
				s.attachmentSignal().Get()
				st, snap, sending, open := readState()
				if !open || st == nil {
					return
				}
				item := snap.items[snap.index]
				card.Label(locale.T("cmpAttachPreviewTitle", "name", item.Name))

				// 标题栏：名称、← / → 计数导航、关闭
				ui.Row().Key("attach-preview-head").
					Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
					Children(func() {
						ui.Text(item.Name).
							Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(style.Weight(
								weightFor(600))), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
						if len(snap.items) > 1 {
							ui.Row().Key("attach-preview-nav-group").
								Style(style.Gap(Space1), style.Align(style.Center), style.NoShrink(true)).
								Children(func() {
									Button(ButtonOpts{
										Key:     "attach-preview-prev",
										Text:    "←",
										Label:   locale.T("cmpAttachPrev"),
										Tooltip: locale.T("cmpAttachPrevTip"),
										Size:    ControlXS,
										Variant: ButtonGhost,
										OnClick: func() { stepAttachmentPreview(s, -1) },
									})
									ui.Textf("%d / %d", snap.index+1, len(snap.items)).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
									Button(ButtonOpts{
										Key:     "attach-preview-next",
										Text:    "→",
										Label:   locale.T("cmpAttachNext"),
										Tooltip: locale.T("cmpAttachNextTip"),
										Size:    ControlXS,
										Variant: ButtonGhost,
										OnClick: func() { stepAttachmentPreview(s, 1) },
									})
								})
						}
						IconButton(IconButtonProps{
							Key:     "attach-preview-close-x",
							Icon:    IconX(),
							Label:   locale.T("cmpAttachClosePreview"),
							Tooltip: locale.T("commonClose"),
							Size:    ControlSM,
							Variant: ButtonGhost,
							OnClick: func() { closeAttachmentPreview(s) },
						})
					})

				if item.Loading {
					ui.Column().Key("attach-preview-loading").
						Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space2)).
						Children(func() {
							renderAttachmentSpinner("attach-preview-spinner", IconMD, ThemeAccent(), locale.T("cmpAttachReadingLabel"))
							ui.Text(locale.T("cmpAttachReadingText")).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
						})
					renderAttachPreviewFooter(s, nil)
					return
				}

				if item.LoadErr != "" {
					ui.Column().Key("attach-preview-error").
						Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space4), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space2)).
						Children(func() {
							ui.Text(locale.T("cmpAttachReadFailedWithErr", "err", item.LoadErr)).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
						})
					renderAttachPreviewFooter(s, nil)
					return
				}

				renderAttachmentPreviewByKind(s, st, snap, item, sending, bodyOp, mdOp)
			})
		})
	})
}

// renderAttachmentPreviewByKind 按附件分类渲染弹窗正文与底栏操作按钮。
// 后续新增分类（如压缩包清单）在此函数内扩展分支。
func renderAttachmentPreviewByKind(s *chatState, st *attachmentPreviewState, snap attachPreviewSnapshot, item attachPreviewItem, sending bool, bodyOp, mdOp *ui.Animated) {
	bodyWrap := ui.Column().Key("attach-preview-body").
		Style(
			style.Grow(1),
			style.MinHeight(0),
			style.Width(style.Fill),
			style.Padding(Space4),
			style.Gap(Space3),
			style.Opacity(func() float32 { return float32(bodyOp.Get()) }),
			style.Y(func() float32 { return float32((1 - bodyOp.Get()) * motionRiseOffset) }),
		)

	switch item.Kind {
	case attachPreviewImage:
		renderAttachPreviewImage(s, bodyWrap, item)
	case attachPreviewCode:
		renderAttachPreviewCode(s, st, bodyWrap, snap, item, sending)
	case attachPreviewMarkdown:
		renderAttachPreviewMarkdown(s, st, bodyWrap, snap, item, sending, mdOp)
	case attachPreviewLog:
		renderAttachPreviewLog(s, st, bodyWrap, snap, item, sending)
	case attachPreviewSnippet:
		renderAttachPreviewSnippet(s, st, bodyWrap, snap, item, sending)
	case attachPreviewDoc:
		renderAttachPreviewDoc(s, bodyWrap, snap, item)
	case attachPreviewArchive:
		renderAttachPreviewArchive(s, st, bodyWrap, snap, item, sending)
	default:
		renderAttachPreviewBinary(s, bodyWrap, snap, item)
	}
}

func renderAttachPreviewFooter(s *chatState, leftActions func()) {
	ui.Row().Key("attach-preview-foot").
		Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Gap(Space2), style.Align(style.Center), style.Justify(style.End), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).
		Children(func() {
			if leftActions != nil {
				leftActions()
			}
			Button(ButtonOpts{
				Key:     "attach-preview-foot-close",
				Text:    locale.T("commonClose"),
				Label:   locale.T("commonClose"),
				Size:    ControlSM,
				Variant: ButtonSecondary,
				OnClick: func() { closeAttachmentPreview(s) },
			})
		})
}

func attachPreviewSizeLabel(item attachPreviewItem) string {
	if item.Size > 0 {
		return formatFileSize(int64(item.Size))
	}
	if item.Text != "" {
		return formatFileSize(int64(len(item.Text)))
	}
	return locale.T("cmpAttachUnknownSize")
}

func renderAttachPreviewInspectorOpenButton(s *chatState, item attachPreviewItem, threadID string) {
	if item.InspectorRef != nil {
		ref := *item.InspectorRef
		tid := ref.ThreadID
		if tid == "" {
			tid = threadID
		}
		Button(ButtonOpts{
			Key:     "attach-preview-open-split",
			Text:    locale.T("cmpAttachOpenInRight"),
			Label:   locale.T("cmpAttachOpenInRight"),
			Size:    ControlSM,
			Variant: ButtonSecondary,
			OnClick: func() {
				openTimelineInspectorRef(s, tid, parsedTimelineInspectorRef{
					path:  ref.Path,
					first: ref.First,
					last:  ref.Last,
					ok:    true,
				})
				closeAttachmentPreview(s)
			},
		})
		return
	}
	if item.ParsedRef != nil && item.ParsedRef.ok {
		ref := *item.ParsedRef
		Button(ButtonOpts{
			Key:     "attach-preview-open-split",
			Text:    locale.T("cmpAttachOpenInRight"),
			Label:   locale.T("cmpAttachOpenInRight"),
			Size:    ControlSM,
			Variant: ButtonSecondary,
			OnClick: func() {
				openTimelineInspectorRef(s, threadID, ref)
				closeAttachmentPreview(s)
			},
		})
	}
}

func renderAttachPreviewImage(s *chatState, bodyWrap ui.Element, item attachPreviewItem) {
	src := item.ImageSrc
	var loadErr error
	if src == nil && item.ReadOnly && item.ThreadID != "" && item.MessageID != "" && item.Media.ID != "" {
		if full := cachedMessageMedia(s, item.ThreadID, item.MessageID, item.Media.ID, "full"); full != nil {
			src = full
		} else if thumb := cachedMessageMedia(s, item.ThreadID, item.MessageID, item.Media.ID, "thumb"); thumb != nil {
			src = thumb
		} else {
			state, errText := messageMediaStatus(item.ThreadID, item.MessageID, item.Media.ID, "full")
			if state == messageMediaFailed {
				loadErr = fmt.Errorf("%s", errText)
			}
		}
	}

	bodyWrap.Children(func() {
		stage := ui.Column().Key("attach-preview-img-stage").
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space3), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Align(style.Center), style.Justify(style.Center))
		stage.Children(func() {
			if src != nil {
				dispW, dispH := previewFitSize(460, 340, src)
				ui.Image(func() ui.ImageSource { return src }).Key("attach-preview-img").
					Style(style.Width(dispW), style.Height(dispH), style.Radius(RadiusSM))
				return
			}
			if loadErr != nil {
				ui.Text(locale.T("cmpAttachImageLoadFailed")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				return
			}
			renderAttachmentSpinner("attach-preview-img-spinner", IconMD, ThemeAccent(), locale.T("cmpAttachLoadingImage"))
		})
	})
	renderAttachPreviewFooter(s, nil)
}

func attachPreviewCodeFontFamily(s *chatState) string {
	var appCfg config.AppearanceConfig
	if st := getChatSettings(s); st != nil {
		appCfg = st.cfg.Appearance
	}
	return codeFontFamily(appCfg)
}

func renderAttachPreviewCode(s *chatState, st *attachmentPreviewState, bodyWrap ui.Element, snap attachPreviewSnapshot, item attachPreviewItem, sending bool) {
	c := ui.Current()
	fontFam := attachPreviewCodeFontFamily(s)
	hasSel := snap.selStart > 0 && snap.selEnd > 0
	lo, hi := snap.selStart, snap.selEnd
	if lo > hi {
		lo, hi = hi, lo
	}
	lines := item.Lines
	if len(lines) == 0 && item.Text != "" {
		lines = strings.Split(item.Text, "\n")
	}

	bodyWrap.Children(func() {
		ui.Row().Key("attach-preview-toolbar").
			Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
			Children(func() {
				hint := fmt.Sprintf("%s · %s", item.Ext, attachPreviewSizeLabel(item))
				if !snap.readOnly && !item.ByPath && len(lines) > 0 {
					hint = locale.T("cmpAttachLineSelectHint", "summary", hint)
				}
				ui.Text(hint).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
				renderAttachPreviewInspectorOpenButton(s, item, snap.threadID)
			})

		viewer := ui.Column().Key("attach-preview-code-viewer").
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Padding(Space1, 0), style.Overflow(style.Clip))
		viewer.Children(func() {
			if len(lines) == 0 {
				ui.Box().Key("attach-preview-code-empty").Style(style.Padding(Space3)).Children(func() {
					ui.Text(locale.T("cmpAttachNoTextContent")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				})
				return
			}
			type codePreviewRow struct {
				num      int
				text     string
				selected bool
			}
			codeRows := make([]codePreviewRow, len(lines))
			for i, ln := range lines {
				num := i + 1
				if ln == "" {
					ln = " "
				}
				codeRows[i] = codePreviewRow{
					num:      num,
					text:     ln,
					selected: hasSel && num >= lo && num <= hi,
				}
			}
			ui.List(codeRows, func(r codePreviewRow) int { return r.num }, func(r codePreviewRow, _ ui.ListRow) {
				lineNum := r.num
				lineText := r.text
				selected := r.selected
				rowStyle := style.Of(
					style.Width(style.Fill),
					style.Padding(Hairline, Space3, Hairline, Space2),
					style.Gap(Space3),
					style.Align(style.Start),
				)
				if selected {
					rowStyle = style.Of(rowStyle, style.Background(style.Palette.Selection))
				}
				row := ui.Row().Key(fmt.Sprintf("attach-preview-code-row-%d-%d", snap.index, lineNum)).
					Style(rowStyle)
				row.Children(func() {
					shift := false
					lnBtn := ui.ButtonBase().Key(fmt.Sprintf("attach-preview-ln-%d-%d", snap.index, lineNum)).
						Label(locale.T("cmpAttachSelectLine", "line", lineNum)).
						Style(style.MinWidth(attachPreviewLineGutterW), style.Padding(0, Space1), style.Justify(style.End), style.Cursor(style.CursorPointer), style.Background(style.Transparent)).
						OnPointer(func(ev ui.PointerEvent) {
							if ev.Kind == ui.PointerPress {
								shift = (ev.Mods|c.Modifiers())&ui.Shift != 0
							}
						}).
						OnClick(func() {
							selectCodePreviewLine(s, st, lineNum, shift)
						})
					lnCol := ThemeTertiaryText
					if selected {
						lnCol = func() style.Color { return style.Palette.Accent }
					}
					lnBtn.Children(func() {
						ui.Text(strconv.Itoa(lineNum)).
							Style(style.Font(fontFam), style.FontSize(uiCodeFontBind), style.TextColor(lnCol), style.SingleLine(true))
					})
					ui.Text(lineText).
						Style(style.Font(fontFam), style.FontSize(uiCodeFontBind), style.LineHeight(1.5), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
				})
			}).Key(fmt.Sprintf("attach-preview-code-list-%d", snap.index)).
				Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).
				TrackScroll(st.codeScrollState())
		})
	})

	renderAttachPreviewFooter(s, func() {
		if !snap.readOnly && !item.ByPath && hasSel && len(lines) > 0 {
			Button(ButtonOpts{
				Key:      "attach-preview-trim-lines",
				Text:     locale.T("cmpAttachOnlyLines", "lo", lo, "hi", hi),
				Label:    locale.T("cmpAttachOnlyLines", "lo", lo, "hi", hi),
				Size:     ControlSM,
				Variant:  ButtonPrimary,
				Disabled: func() bool { return sending },
				OnClick: func() {
					trimmed, first, last := trimLinesRange(item.Text, lo, hi)
					if trimmed == "" {
						return
					}
					newName := formatTrimmedAttachmentName(item.Name, first, last)
					if _, ok := replacePendingAttachmentWithText(s, item.LocalID, newName, item.MimeType, trimmed); ok {
						s.setToast(locale.T("cmpAttachTrimmedTo", "name", newName))
						closeAttachmentPreview(s)
					}
				},
			})
		}
	})
}

func renderAttachPreviewMarkdown(s *chatState, st *attachmentPreviewState, bodyWrap ui.Element, snap attachPreviewSnapshot, item attachPreviewItem, sending bool, mdOp *ui.Animated) {
	fontFam := attachPreviewCodeFontFamily(s)
	editable := !snap.readOnly && !item.ByPath && !item.Truncated && item.LocalID != "" && !sending
	draftSig := ui.NewSignal(snap.mdEditText)
	if snap.mdRawMode && editable {
		ui.Watch(draftSig.Get, func(v, _ string) {
			st.mu.Lock()
			st.mdEditText = v
			st.mu.Unlock()
		})
	}

	toggleLabel := locale.T("cmpAttachViewSource")
	if snap.mdRawMode {
		toggleLabel = locale.T("cmpAttachBackToPreview")
	} else if editable {
		toggleLabel = locale.T("cmpAttachViewEditSource")
	}

	bodyWrap.Children(func() {
		ui.Row().Key("attach-preview-md-toolbar").
			Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
			Children(func() {
				ui.Textf("Markdown · %s", attachPreviewSizeLabel(item)).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				renderAttachPreviewInspectorOpenButton(s, item, snap.threadID)
				Button(ButtonOpts{
					Key:     "attach-preview-md-toggle",
					Text:    toggleLabel,
					Label:   toggleLabel,
					Size:    ControlSM,
					Variant: ButtonSecondary,
					OnClick: func() {
						st.mu.Lock()
						st.mdRawMode = !st.mdRawMode
						if st.mdRawMode {
							st.mdEditText = item.Text
						}
						st.mdSwitchGen++
						st.mu.Unlock()
						s.attachmentInvalidate()
					},
				})
			})

		mdPanel := ui.Column().Key("attach-preview-md-panel").
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Opacity(func() float32 { return float32(mdOp.Get()) }))

		mdPanel.Children(func() {
			if !snap.mdRawMode {
				ui.ScrollView().Key(fmt.Sprintf("attach-preview-md-scroll-%d", snap.index)).
					Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space3, Space4), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10))).
					TrackScroll(st.bodyScrollState()).
					Children(func() {
						if item.Text == "" {
							ui.Text(locale.T("cmpAttachNoMarkdown")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
							return
						}
						themedMarkdownBlock(func() {
							ensureChatMarkdown(s)
							markdown.View(item.Text, &s.mdStaticOpts).
								Key(fmt.Sprintf("attach-preview-md-view-%d-%d", snap.switchGen, snap.index))
						})
					})
				return
			}

			if editable {
				ui.TextArea(draftSig).Key(fmt.Sprintf("attach-preview-md-editor-%d", snap.index)).
					Label(locale.T("cmpAttachEditMarkdown")).
					Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Font(fontFam), style.FontSize(uiCodeFontBind), style.TextColor(style.Palette.Text), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Radius(RadiusMD), style.Padding(Space3))
				return
			}

			ui.ScrollView().Key(fmt.Sprintf("attach-preview-md-raw-scroll-%d", snap.index)).
				Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space3), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10))).
				TrackScroll(st.bodyScrollState()).
				Children(func() {
					ui.Text(item.Text).
						Style(style.Width(style.Fill), style.Font(fontFam), style.FontSize(uiCodeFontBind), style.LineHeight(1.5), style.TextColor(style.Palette.Text)).
						Selectable()
				})
		})
	})

	renderAttachPreviewFooter(s, func() {
		if snap.mdRawMode && editable {
			Button(ButtonOpts{
				Key:      "attach-preview-md-save",
				Text:     locale.T("commonSave"),
				Label:    locale.T("cmpSaveChanges"),
				Size:     ControlSM,
				Variant:  ButtonPrimary,
				Disabled: func() bool { v := draftSig.Get(); return sending || len(v) == 0 || v == item.Text },
				OnClick: func() {
					st.mu.Lock()
					newText := st.mdEditText
					idx := st.index
					st.mu.Unlock()
					if newText == "" {
						return
					}
					if s.updateTextAttachment(item.LocalID, newText) {
						st.mu.Lock()
						if idx >= 0 && idx < len(st.items) {
							st.items[idx].Text = newText
							st.items[idx].Lines = strings.Split(newText, "\n")
							st.items[idx].Size = len(newText)
						}
						st.mdRawMode = false
						st.mdSwitchGen++
						st.mu.Unlock()
						s.setToast(locale.T("cmpAttachUpdated", "name", item.Name))
					}
				},
			})
		}
	})
}

func renderAttachPreviewLog(s *chatState, st *attachmentPreviewState, bodyWrap ui.Element, snap attachPreviewSnapshot, item attachPreviewItem, sending bool) {
	fontFam := attachPreviewCodeFontFamily(s)
	lines := item.Lines
	if len(lines) == 0 && item.Text != "" {
		lines = strings.Split(item.Text, "\n")
	}

	bodyWrap.Children(func() {
		ui.Row().Key("attach-preview-log-toolbar").
			Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
			Children(func() {
				ui.Text(locale.T("cmpAttachLogErrors", "count", item.ErrorCount)).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				renderAttachPreviewInspectorOpenButton(s, item, snap.threadID)
			})

		viewer := ui.Column().Key("attach-preview-log-viewer").
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Padding(Space1, 0), style.Overflow(style.Clip))
		viewer.Children(func() {
			if len(lines) == 0 {
				ui.Box().Key("attach-preview-log-empty").Style(style.Padding(Space3)).Children(func() {
					ui.Text(locale.T("cmpAttachLogEmpty")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				})
				return
			}
			type logPreviewRow struct {
				num   int
				text  string
				isErr bool
			}
			logRows := make([]logPreviewRow, len(lines))
			for i, ln := range lines {
				if ln == "" {
					ln = " "
				}
				logRows[i] = logPreviewRow{
					num:   i + 1,
					text:  ln,
					isErr: strings.Contains(ln, "ERROR"),
				}
			}
			ui.List(logRows, func(r logPreviewRow) int { return r.num }, func(r logPreviewRow, _ ui.ListRow) {
				lineNum := r.num
				lineText := r.text
				isErr := r.isErr
				rowStyle := style.Of(
					style.Width(style.Fill),
					style.Padding(Hairline, Space3, Hairline, Space2),
					style.Gap(Space3),
					style.Align(style.Start),
				)
				if isErr {
					rowStyle = style.Of(rowStyle, style.Background(style.Palette.Danger.Alpha(0.12)))
				}
				row := ui.Row().Key(fmt.Sprintf("attach-preview-log-row-%d-%d", snap.index, lineNum)).
					Style(rowStyle)
				row.Children(func() {
					lnColor := ThemeTertiaryText
					txtColor := func() style.Color { return style.Palette.Text }
					lnWeight := 400
					if isErr {
						lnColor = func() style.Color { return style.Palette.Danger }
						txtColor = func() style.Color { return style.Palette.Danger }
						lnWeight = weightFor(600)
					}
					ui.Box().Key(fmt.Sprintf("attach-preview-log-ln-%d-%d", snap.index, lineNum)).
						Style(style.MinWidth(attachPreviewLineGutterW), style.Padding(0, Space1), style.Justify(style.End)).
						Children(func() {
							ui.Text(strconv.Itoa(lineNum)).
								Style(style.Font(fontFam), style.FontSize(uiCodeFontBind), style.FontWeight(style.Weight(

									lnWeight)), style.TextColor(lnColor), style.SingleLine(true))
						})
					ui.Text(lineText).
						Style(style.Font(fontFam), style.FontSize(uiCodeFontBind), style.LineHeight(1.5), style.TextColor(txtColor), style.Grow(1), style.MinWidth(0))
				})
			}).Key(fmt.Sprintf("attach-preview-log-list-%d", snap.index)).
				Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).
				TrackScroll(st.codeScrollState())
		})
	})

	renderAttachPreviewFooter(s, func() {
		if !snap.readOnly && !item.ByPath && item.ErrorCount > 0 {
			Button(ButtonOpts{
				Key:      "attach-preview-keep-err",
				Text:     locale.T("cmpAttachKeepErrorContext"),
				Label:    locale.T("cmpAttachKeepErrorContext"),
				Size:     ControlSM,
				Variant:  ButtonPrimary,
				Disabled: func() bool { return sending },
				OnClick: func() {
					trimmed, matched := trimLogAroundErrors(item.Text, attachPreviewLogContext)
					if !matched || trimmed == "" {
						return
					}
					newID, ok := replacePendingAttachmentWithText(s, item.LocalID, item.Name, item.MimeType, trimmed)
					if !ok {
						return
					}
					newLines := strings.Split(trimmed, "\n")
					errCnt := countLogErrorLines(newLines)
					st.mu.Lock()
					if snap.index >= 0 && snap.index < len(st.items) {
						st.items[snap.index].LocalID = newID
						st.items[snap.index].Text = trimmed
						st.items[snap.index].Lines = newLines
						st.items[snap.index].ErrorCount = errCnt
						st.items[snap.index].Size = len(trimmed)
						st.items[snap.index].SourcePath = ""
					}
					codeScroll := st.codeScroll
					st.mu.Unlock()
					resetAttachmentPreviewScrolls(s, codeScroll)
					s.setToast(locale.T("cmpAttachLogTrimmed"))
					s.attachmentInvalidate()
				},
			})
		}
	})
}

func renderAttachPreviewSnippet(s *chatState, st *attachmentPreviewState, bodyWrap ui.Element, snap attachPreviewSnapshot, item attachPreviewItem, sending bool) {
	fontFam := attachPreviewCodeFontFamily(s)

	bodyWrap.Children(func() {
		ui.Text(locale.T("cmpAttachSnippetStats", "stats", formatContextTextStats(item.Text))).
			Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))

		ui.ScrollView().Key(fmt.Sprintf("attach-preview-snippet-scroll-%d", snap.index)).
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space3), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10))).
			TrackScroll(st.bodyScrollState()).
			Children(func() {
				ui.Text(item.Text).
					Style(style.Width(style.Fill), style.Font(fontFam), style.FontSize(uiCodeFontBind), style.LineHeight(1.5), style.TextColor(style.Palette.Text)).
					Selectable()
			})
	})

	renderAttachPreviewFooter(s, func() {
		if !snap.readOnly && item.SnippetID != 0 {
			Button(ButtonOpts{
				Key:      "attach-preview-insert-snippet",
				Text:     locale.T("cmpInsertIntoInput"),
				Label:    locale.T("cmpInsertIntoInput"),
				Size:     ControlSM,
				Variant:  ButtonPrimary,
				Disabled: func() bool { return sending },
				OnClick: func() {
					s.expandSnippet(item.SnippetID)
					closeAttachmentPreview(s)
				},
			})
		}
	})
}

func attachPreviewCanOpenSent(s *chatState, item attachPreviewItem) bool {
	if !item.ReadOnly {
		return false
	}
	if item.Media.Path != "" {
		return true
	}
	if item.ThreadID == "" || item.MessageID == "" || item.Media.ID == "" {
		return false
	}
	_, ok := timelineMediaReader(s)
	return ok
}

func attachPreviewOpenDocumentAction(s *chatState, item attachPreviewItem, fn func(string) error) {
	if item.ReadOnly {
		if item.Media.Path != "" {
			openTimelinePathAttachment(s, item.Media.Path, fn)
			return
		}
		openTimelineAttachmentTemp(s, item.ThreadID, item.MessageID, item.Media, fn)
		return
	}
	if item.SourcePath == "" {
		return
	}
	_ = fn(item.SourcePath)
}

func renderAttachPreviewDoc(s *chatState, bodyWrap ui.Element, snap attachPreviewSnapshot, item attachPreviewItem) {
	canOpen := item.SourcePath != ""
	if snap.readOnly {
		canOpen = attachPreviewCanOpenSent(s, item)
	}

	bodyWrap.Children(func() {
		ui.Column().Key("attach-preview-doc-card").
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space5), style.Gap(Space3), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.Justify(style.Center)).
			Children(func() {
				cat := categoryFile
				if item.Ext == "PDF" {
					cat = categoryPDF
				}
				renderAttachmentExtBadge("attach-preview-doc-badge", cat, item.Ext, categoryColor(cat))
				ui.Text(item.Name).
					Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(style.Weight(
						weightFor(500))), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(attachPreviewSizeLabel(item)).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))

				hint := locale.T("cmpAttachOpenDefaultAppHint")
				if fileManagerGOOS == "darwin" {
					hint = locale.T("cmpAttachQuickLookHint")
				}
				if !canOpen {
					hint = locale.T("cmpAttachMissingLocalPath")
				}
				ui.Text(hint).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))

				ui.Row().Key("attach-preview-doc-actions").
					Style(style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						Button(ButtonOpts{
							Key:      "attach-preview-quick-look",
							Text:     locale.T("cmpAttachQuickLook"),
							Label:    locale.T("cmpAttachQuickLook"),
							Size:     ControlSM,
							Variant:  ButtonPrimary,
							Disabled: func() bool { return !canOpen },
							OnClick: func() {
								attachPreviewOpenDocumentAction(s, item, fileManagerPreviewItem)
							},
						})
						Button(ButtonOpts{
							Key:      "attach-preview-default-app",
							Text:     locale.T("cmpAttachOpenDefaultApp"),
							Label:    locale.T("cmpAttachOpenDefaultApp"),
							Size:     ControlSM,
							Variant:  ButtonSecondary,
							Disabled: func() bool { return !canOpen },
							OnClick: func() {
								attachPreviewOpenDocumentAction(s, item, fileManagerOpenDefault)
							},
						})
						Button(ButtonOpts{
							Key:      "attach-preview-finder",
							Text:     locale.T("cmpAttachRevealInFinder"),
							Label:    locale.T("cmpAttachRevealInFinder"),
							Size:     ControlSM,
							Variant:  ButtonSecondary,
							Disabled: func() bool { return !canOpen },
							OnClick: func() {
								attachPreviewOpenDocumentAction(s, item, func(p string) error {
									attachPreviewRevealItem(p)
									return nil
								})
							},
						})
					})
			})
	})

	renderAttachPreviewFooter(s, nil)
}

func renderAttachPreviewKVRow(key, label, val, fontFam string) {
	ui.Row().Key(key).
		Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Start)).
		Children(func() {
			ui.Text(label).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			ui.Text(val).
				Style(style.Font(fontFam), style.FontSize(uiCodeFontBind), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0)).
				Selectable()
		})
}

func renderAttachPreviewBinary(s *chatState, bodyWrap ui.Element, snap attachPreviewSnapshot, item attachPreviewItem) {
	fontFam := attachPreviewCodeFontFamily(s)
	pathVal := item.SourcePath
	if pathVal == "" {
		pathVal = "—"
	}
	mimeVal := item.MimeType
	if mimeVal == "" {
		mimeVal = "application/octet-stream"
	}
	shaVal := item.SHA256
	if item.SHA256Loading {
		shaVal = locale.T("cmpAttachCalculating")
	} else if shaVal == "" {
		shaVal = "—"
	}

	canOpen := item.SourcePath != ""
	if snap.readOnly {
		canOpen = attachPreviewCanOpenSent(s, item)
	}

	bodyWrap.Children(func() {
		ui.Column().Key("attach-preview-bin-kv").
			Style(style.Width(style.Fill), style.Padding(Space3), style.Gap(Space2), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10))).
			Children(func() {
				renderAttachPreviewKVRow("attach-preview-kv-path", locale.T("cmpAttachLocalPath"), pathVal, fontFam)
				renderAttachPreviewKVRow("attach-preview-kv-size", locale.T("cmpAttachSize"), attachPreviewSizeLabel(item), fontFam)
				renderAttachPreviewKVRow("attach-preview-kv-mime", locale.T("cmpAttachType"), mimeVal, fontFam)
				renderAttachPreviewKVRow("attach-preview-kv-sha", "SHA-256", shaVal, fontFam)
			})

		ui.Row().Key("attach-preview-bin-notice").
			Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusMD), style.Background(style.Palette.Selection), style.Align(style.Center)).
			Children(func() {
				ui.Text(locale.T("cmpAttachBinaryPathNote")).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Text))
			})
	})

	renderAttachPreviewFooter(s, func() {
		Button(ButtonOpts{
			Key:      "attach-preview-bin-open",
			Text:     locale.T("cmpAttachOpenDefaultApp"),
			Label:    locale.T("cmpAttachOpenDefaultApp"),
			Size:     ControlSM,
			Variant:  ButtonPrimary,
			Disabled: func() bool { return !canOpen },
			OnClick: func() {
				attachPreviewOpenDocumentAction(s, item, fileManagerOpenDefault)
			},
		})
	})
}

func buildArchiveTree(entries []archiveEntry) []*archiveTreeNode {
	root := &archiveTreeNode{IsDir: true}
	dirMap := map[string]*archiveTreeNode{"": root}
	fileSeen := make(map[string]bool)

	var ensureDir func(dirPath string) *archiveTreeNode
	ensureDir = func(dirPath string) *archiveTreeNode {
		if dirPath == "" || dirPath == "." {
			return root
		}
		if node, ok := dirMap[dirPath]; ok {
			return node
		}
		parentPath := path.Dir(dirPath)
		if parentPath == "." {
			parentPath = ""
		}
		parent := ensureDir(parentPath)
		node := &archiveTreeNode{
			Name:  path.Base(dirPath),
			Path:  dirPath,
			IsDir: true,
		}
		parent.Children = append(parent.Children, node)
		dirMap[dirPath] = node
		return node
	}

	for _, e := range entries {
		clean := strings.TrimSuffix(e.Path, "/")
		if clean == "" || clean == "." {
			continue
		}
		if e.IsDir {
			ensureDir(clean)
			continue
		}
		if fileSeen[clean] {
			continue
		}
		fileSeen[clean] = true
		parentPath := path.Dir(clean)
		if parentPath == "." {
			parentPath = ""
		}
		parent := ensureDir(parentPath)
		parent.Children = append(parent.Children, &archiveTreeNode{
			Name:  path.Base(clean),
			Path:  clean,
			IsDir: false,
			Size:  e.Size,
		})
	}

	sortArchiveTreeNodes(root.Children)
	return root.Children
}

func sortArchiveTreeNodes(nodes []*archiveTreeNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].IsDir != nodes[j].IsDir {
			return nodes[i].IsDir
		}
		li, lj := strings.ToLower(nodes[i].Name), strings.ToLower(nodes[j].Name)
		if li != lj {
			return li < lj
		}
		return nodes[i].Name < nodes[j].Name
	})
	for _, n := range nodes {
		if len(n.Children) > 0 {
			sortArchiveTreeNodes(n.Children)
		}
	}
}

func flattenArchiveTree(nodes []*archiveTreeNode, collapsed map[string]bool) []archiveTreeRow {
	var out []archiveTreeRow
	var walk func(list []*archiveTreeNode, depth int)
	walk = func(list []*archiveTreeNode, depth int) {
		for _, n := range list {
			out = append(out, archiveTreeRow{
				Name:  n.Name,
				Path:  n.Path,
				Depth: depth,
				IsDir: n.IsDir,
				Size:  n.Size,
			})
			if n.IsDir && !collapsed[n.Path] && len(n.Children) > 0 {
				walk(n.Children, depth+1)
			}
		}
	}
	walk(nodes, 0)
	return out
}

func toggleArchiveDirCollapsed(s *chatState, st *attachmentPreviewState, idx int, dirPath string) {
	if st == nil || dirPath == "" {
		return
	}
	st.mu.Lock()
	if st.open && idx >= 0 && idx < len(st.items) {
		cur := &st.items[idx]
		if cur.ArchiveCollapsed == nil {
			cur.ArchiveCollapsed = make(map[string]bool)
		}
		if cur.ArchiveCollapsed[dirPath] {
			delete(cur.ArchiveCollapsed, dirPath)
		} else {
			cur.ArchiveCollapsed[dirPath] = true
		}
		cur.ArchiveRows = flattenArchiveTree(cur.ArchiveTree, cur.ArchiveCollapsed)
	}
	st.mu.Unlock()
	if s != nil {
		s.attachmentInvalidate()
	}
}

func toggleArchiveEntrySelected(s *chatState, st *attachmentPreviewState, idx int, entryPath string, checked bool) {
	if st == nil || entryPath == "" {
		return
	}
	st.mu.Lock()
	if st.open && idx >= 0 && idx < len(st.items) {
		cur := &st.items[idx]
		if checked {
			if cur.ArchiveSelected == nil {
				cur.ArchiveSelected = make(map[string]bool)
			}
			cur.ArchiveSelected[entryPath] = true
		} else if cur.ArchiveSelected != nil {
			delete(cur.ArchiveSelected, entryPath)
		}
	}
	st.mu.Unlock()
	if s != nil {
		s.attachmentInvalidate()
	}
}

func startExtractArchiveSelection(s *chatState, st *attachmentPreviewState, idx int) {
	if s == nil || st == nil {
		return
	}
	st.mu.Lock()
	if !st.open || st.readOnly || idx < 0 || idx >= len(st.items) {
		st.mu.Unlock()
		return
	}
	item := &st.items[idx]
	if item.ArchiveExtracting || len(item.ArchiveSelected) == 0 {
		st.mu.Unlock()
		return
	}
	var paths []string
	for _, e := range item.ArchiveEntries {
		if !e.IsDir && item.ArchiveSelected[e.Path] {
			paths = append(paths, e.Path)
		}
	}
	if len(paths) == 0 {
		st.mu.Unlock()
		return
	}
	item.ArchiveExtracting = true
	gen := st.generation
	archiveName := item.Name
	sourcePath := item.SourcePath
	threadID := st.threadID
	st.mu.Unlock()

	s.attachmentInvalidate()
	go extractSelectedArchiveEntries(s, st, gen, idx, archiveName, sourcePath, threadID, paths)
}

func extractSelectedArchiveEntries(s *chatState, st *attachmentPreviewState, gen uint64, idx int, archiveName, sourcePath, threadID string, entryPaths []string) {
	var failed []rejectedAttachment

	finish := func() {
		st.mu.Lock()
		if st.open && st.generation == gen && idx < len(st.items) {
			st.items[idx].ArchiveExtracting = false
			st.items[idx].ArchiveSelected = nil
		}
		st.mu.Unlock()
		if len(failed) > 0 {
			s.setAttachmentNotice(formatRejectionNotice(failed))
		}
		s.attachmentInvalidate()
	}

	if sourcePath == "" {
		for _, p := range entryPaths {
			name := archiveEntryBaseName(p)
			if name == "" {
				name = path.Base(p)
			}
			failed = append(failed, rejectedAttachment{name: name, reason: locale.T("cmpAttachArchiveReadFailed")})
		}
		finish()
		return
	}

	f, err := os.Open(sourcePath)
	if err != nil {
		reason := shortMediaError(err)
		for _, p := range entryPaths {
			name := archiveEntryBaseName(p)
			if name == "" {
				name = path.Base(p)
			}
			failed = append(failed, rejectedAttachment{name: name, reason: reason})
		}
		finish()
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		reason := shortMediaError(err)
		for _, p := range entryPaths {
			name := archiveEntryBaseName(p)
			if name == "" {
				name = path.Base(p)
			}
			failed = append(failed, rejectedAttachment{name: name, reason: reason})
		}
		finish()
		return
	}

	for _, entryPath := range entryPaths {
		baseName := archiveEntryBaseName(entryPath)
		if baseName == "" {
			baseName = path.Base(entryPath)
		}
		data, readErr := readArchiveEntry(archiveName, f, info.Size(), entryPath, maxAttachmentBytes)
		if readErr != nil {
			failed = append(failed, rejectedAttachment{name: baseName, reason: shortMediaError(readErr)})
			continue
		}
		mimeType, ok := detectAttachmentMime(baseName, data)
		if !ok || mimeType == "" {
			mimeType = "application/octet-stream"
		}
		s.addAttachmentToThread(threadID, baseName, mimeType, data, nil)
	}

	finish()
}

func renderAttachPreviewArchive(s *chatState, st *attachmentPreviewState, bodyWrap ui.Element, snap attachPreviewSnapshot, item attachPreviewItem, sending bool) {
	rows := item.ArchiveRows
	selectedCount := len(item.ArchiveSelected)

	canReveal := item.SourcePath != ""
	if snap.readOnly {
		canReveal = attachPreviewCanOpenSent(s, item)
	}

	bodyWrap.Children(func() {
		ui.Row().Key("attach-preview-archive-toolbar").
			Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
			Children(func() {
				ui.Text(locale.T("cmpAttachArchiveList", "count", len(item.ArchiveEntries))).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if !snap.readOnly && selectedCount > 0 {
					ui.Text(locale.T("cmpAttachArchiveSelected", "count", selectedCount)).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent), style.SingleLine(true), style.NoShrink(true))
				}
			})

		viewer := ui.Column().Key("attach-preview-archive-viewer").
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Padding(Space1, 0), style.Overflow(style.Clip))
		viewer.Children(func() {
			if len(rows) == 0 {
				ui.Box().Key("attach-preview-archive-empty").Style(style.Padding(Space3)).Children(func() {
					ui.Text(locale.T("cmpAttachArchiveEmpty")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				})
				return
			}
			type archivePreviewRow struct {
				row        archiveTreeRow
				collapsed  bool
				checked    bool
				readOnly   bool
				extracting bool
			}
			archiveRows := make([]archivePreviewRow, len(rows))
			for i, r := range rows {
				archiveRows[i] = archivePreviewRow{
					row:        r,
					collapsed:  r.IsDir && item.ArchiveCollapsed[r.Path],
					checked:    !r.IsDir && !snap.readOnly && item.ArchiveSelected[r.Path],
					readOnly:   snap.readOnly,
					extracting: item.ArchiveExtracting,
				}
			}
			ui.List(archiveRows, func(ar archivePreviewRow) string { return ar.row.Path }, func(ar archivePreviewRow, _ ui.ListRow) {
				row := ar.row
				indent := float32(row.Depth) * FolderIndent
				padLeft := Space3 + indent
				if row.IsDir {
					dirPath := row.Path
					collapsed := ar.collapsed
					dirKey := fmt.Sprintf("attach-preview-archive-dir-%d-%s", snap.index, dirPath)
					dirBtn := ui.ButtonBase().Key(dirKey).
						Label(row.Name).
						Style(
							style.Width(style.Fill),
							style.MinHeight(RowHeightCompact),
							style.Padding(Space0, Space3, Space0, padLeft),
							style.Gap(Space2),
							style.Align(style.Center),
							style.Radius(RadiusSM),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), motionFeedback(),
						).
						OnClick(func() {
							toggleArchiveDirCollapsed(s, st, snap.index, dirPath)
						})
					dirBtn.Children(func() {
						targetAngle := float32(0)
						if collapsed {
							targetAngle = -90
						}
						ui.Icon(IconChevronDown()).Key(dirKey+"-chev").
							Style(
								style.Width(IconSM),
								style.Height(IconSM),
								style.TextColor(style.Palette.TextMuted),
								style.NoShrink(true),
								style.Rotate(targetAngle), motionTransition(ui.Transition{
									Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap},
									Pose:      true,
								}, style.Attr{}, style.Attr{}),
							)
						folderIcon := IconFolderOpen()
						if collapsed {
							folderIcon = IconFolder()
						}
						ui.Icon(folderIcon).
							Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
						ui.Text(row.Name).
							Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(style.Weight(
								weightFor(500))), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
					})
					return
				}

				entryPath := row.Path
				fileKey := fmt.Sprintf("attach-preview-archive-file-%d-%s", snap.index, entryPath)
				checked := ar.checked
				fileStyle := style.Of(
					style.Width(style.Fill),
					style.MinHeight(RowHeightCompact),
					style.Padding(Space0, Space3, Space0, padLeft),
					style.Gap(Space2),
					style.Align(style.Center),
					style.Radius(RadiusSM),
				)
				if checked {
					fileStyle = style.Of(fileStyle, style.Background(style.Palette.Selection))
				}
				fileRow := ui.Row().Key(fileKey).
					Style(fileStyle, motionFeedback())
				fileRow.Children(func() {
					if !ar.readOnly {
						checkedSig := ui.NewSignal(checked)
						watchChange(checkedSig.Get, func(v, _ bool) {
							toggleArchiveEntrySelected(s, st, snap.index, entryPath, v)
						})
						cb := ui.Checkbox(checkedSig, "").Key(fileKey + "-check").
							Label(locale.T("cmpAttachSelectFile", "name", row.Name))
						if ar.extracting {
							cb.Disabled(true)
						}
					}
					cat, tag := classifyAttachment(row.Name, "")
					renderAttachmentExtBadge(fileKey+"-badge", cat, tag, categoryColor(cat))
					ui.Text(row.Name).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
					ui.Text(formatFileSize(row.Size)).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				})
			}).Key(fmt.Sprintf("attach-preview-archive-list-%d", snap.index)).
				Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
				TrackScroll(st.archiveScrollState())

			if item.ArchiveTruncated {
				ui.Text(locale.T("cmpAttachArchiveTruncated", "limit", archiveListLimit)).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Warning), style.Padding(Space1, Space3, Space1, Space3))
			}
		})
	})

	renderAttachPreviewFooter(s, func() {
		if !snap.readOnly {
			Button(ButtonOpts{
				Key:      "attach-preview-archive-extract",
				Text:     locale.T("cmpAttachExtractSelected"),
				Label:    locale.T("cmpAttachExtractSelected"),
				Size:     ControlSM,
				Variant:  ButtonPrimary,
				Disabled: func() bool { return sending || selectedCount == 0 || item.ArchiveExtracting },
				Loading:  func() bool { return item.ArchiveExtracting },
				OnClick: func() {
					startExtractArchiveSelection(s, st, snap.index)
				},
			})
		}
		Button(ButtonOpts{
			Key:      "attach-preview-archive-finder",
			Text:     locale.T("cmpAttachRevealInFinder"),
			Label:    locale.T("cmpAttachRevealInFinder"),
			Size:     ControlSM,
			Variant:  ButtonSecondary,
			Disabled: func() bool { return !canReveal },
			OnClick: func() {
				attachPreviewOpenDocumentAction(s, item, func(p string) error {
					attachPreviewRevealItem(p)
					return nil
				})
			},
		})
	})
}
