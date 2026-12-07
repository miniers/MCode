package mcodeui

import (
	"bytes"
	"fmt"
	"image"
	"image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
	"mcode/internal/locale"
)

const (
	maxAttachmentBytes      = 20 * 1024 * 1024 // 单文件上限 20MB
	maxTotalAttachmentBytes = 50 * 1024 * 1024 // 附件总大小上限 50MB
)

const (
	// composerAttachThumbSize 是图片附件方形缩略图的边长。
	composerAttachThumbSize float32 = 48
	// composerAttachErrorBorder 是附件出错时卡片的描边宽度，比发丝线更醒目。
	composerAttachErrorBorder float32 = 2
)

// 图片上的遮罩必须与主题无关：压在照片上的永远是黑色遮罩，换成 ThemeOverlay 在深色主题下会变白。
var composerAttachScrim = style.RGBA(0, 0, 0, 0.55) // 缩略图上 × 按钮的底

// attachmentThumbDecodeLimit 限制参与解码的图片字节数，避免大图拖慢输入框。
const attachmentThumbDecodeLimit = 16 * 1024 * 1024

// decodeAttachmentImage 解码受支持的图片数据；GIF 取首帧，不支持的格式返回 nil。
func decodeAttachmentImage(mime string, data []byte) image.Image {
	if !isAllowedImageMime(mime) || len(data) == 0 || len(data) > attachmentThumbDecodeLimit {
		return nil
	}
	var img image.Image
	var err error
	switch mime {
	case "image/gif":
		var g *gif.GIF
		g, err = gif.DecodeAll(bytes.NewReader(data))
		if err == nil && len(g.Image) > 0 {
			img = g.Image[0]
		}
	default:
		// PNG/JPEG 直接解码；WebP/TIFF 由注册的 x/image 解码器处理。
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil
	}
	return img
}

// attachmentThumbnail 为图片附件生成用于 48×48 胶囊预览的位图；非图片或解码失败返回 nil。
func attachmentThumbnail(mime string, data []byte) *ui.Bitmap {
	img := decodeAttachmentImage(mime, data)
	if img == nil {
		return nil
	}
	return ui.NewBitmap(img)
}

// attachmentPreviewData 返回点击放大时要保留的原始图片数据；非图片附件返回 nil，避免长期占用内存。
func attachmentPreviewData(mime string, data []byte) []byte {
	if !isAllowedImageMime(mime) {
		return nil
	}
	return data
}

const directoryMimeType = "inode/directory"

func isDirectoryMime(mime string) bool {
	return strings.EqualFold(strings.TrimSpace(mime), directoryMimeType)
}

type composerAttachment struct {
	// InspectorRef 让引用去重，并在切换会话时保留尚未完成的上传。
	InspectorRef *inspectorFileRef
	LocalID      string
	Name         string
	MimeType     string
	Size         int
	ID           string // 排队消息退回输入框或历史附件的后端 ID
	ByPath       bool   // 路径附件：发送时向后端登记原始绝对路径，不上传字节
	Err          string
	// Progress 是上传进度（0~1）。上传走单次 RPC，客户端拿不到中间进度，因此生产环境通常为 0：
	// 0 表示进度未知，卡片显示不定进度；大于 0 时显示百分比。
	Progress float32
	// RetryData 保存原始字节，用于重试上传和草稿跨重启落盘。
	RetryData []byte
	// Thumb 是图片附件的缩略图位图，用于在胶囊左侧显示 48×48 预览；非图片或解码失败时为 nil。
	Thumb *ui.Bitmap
	// Data 保存图片附件的原始数据，点击缩略图时解码成全尺寸图片；非图片附件为 nil。
	Data []byte
	// ContextKind 标识上下文来源类别（review / annotation / console / selection / text）。
	ContextKind string
	// PreviewText 保存非图片可读文本附件的 UTF-8 快照（上限 256KB），用于草稿区预览与编辑。
	PreviewText string
	// SourcePath 保存从磁盘添加的原始绝对路径；粘贴字节或内存生成附件时为空。
	SourcePath string
}

func (a composerAttachment) uploadName() string {
	// 后端按名称保留扩展名，图片后缀会让 provider 把引用文本误判成图片；路径附件保持原名。
	if !a.ByPath && a.InspectorRef != nil && filepath.Ext(a.Name) != ".txt" {
		return a.Name + ".txt"
	}
	return a.Name
}

var localAttachmentSeq uint64

func nextLocalAttachmentID() string {
	seq := atomic.AddUint64(&localAttachmentSeq, 1)
	return fmt.Sprintf("loc-att-%d", seq)
}

// attachmentNotice 记录当前会话的附件超限或拒绝提示信息（手动关闭前保持显示）。
type attachmentNotice struct {
	message string
}

var (
	attachmentNoticeMu sync.Mutex
	attachmentNotices  = make(map[*chatState]*attachmentNotice)
)

// setAttachmentNotice 设置当前会话的附件超限或拒绝提示，直到用户手动关闭。
func (s *chatState) setAttachmentNotice(msg string) {
	if s == nil || msg == "" {
		return
	}
	attachmentNoticeMu.Lock()
	attachmentNotices[s] = &attachmentNotice{
		message: msg,
	}
	attachmentNoticeMu.Unlock()
	s.publishComposerAttachExtra()
	s.invalidate()
}

// clearAttachmentNotice 手动清除当前会话的附件超限或拒绝提示。
func (s *chatState) clearAttachmentNotice() {
	if s == nil {
		return
	}
	attachmentNoticeMu.Lock()
	delete(attachmentNotices, s)
	attachmentNoticeMu.Unlock()
	s.publishComposerAttachExtra()
	s.invalidate()
}

// getAttachmentNotice 获取当前的附件超限或拒绝提示。
func (s *chatState) getAttachmentNotice() string {
	if s == nil {
		return ""
	}
	attachmentNoticeMu.Lock()
	defer attachmentNoticeMu.Unlock()
	n, ok := attachmentNotices[s]
	if !ok {
		return ""
	}
	return n.message
}

// attachmentNotice 便捷导出方法供同包测试或组件访问。
func (s *chatState) attachmentNotice() string {
	return s.getAttachmentNotice()
}

type rejectedAttachment struct {
	name   string
	reason string
}

// formatRejectionNotice 合并并格式化多个被丢弃文件的提示信息。
func formatRejectionNotice(rejected []rejectedAttachment) string {
	if len(rejected) == 0 {
		return ""
	}
	if len(rejected) == 1 {
		return locale.T("cmpAttachIgnoredOne", "name", rejected[0].name, "reason", rejected[0].reason)
	}

	var reasons []string
	groups := make(map[string][]string)
	for _, r := range rejected {
		if _, ok := groups[r.reason]; !ok {
			reasons = append(reasons, r.reason)
		}
		groups[r.reason] = append(groups[r.reason], r.name)
	}

	var parts []string
	nameSep := locale.T("cmpAttachIgnoredNamesSep")
	groupSep := locale.T("cmpAttachIgnoredGroupsSep")
	for _, reason := range reasons {
		names := groups[reason]
		parts = append(parts, locale.T("cmpAttachIgnoredGroup", "names", strings.Join(names, nameSep), "reason", reason))
	}
	return locale.T("cmpAttachIgnoredMany", "items", strings.Join(parts, groupSep))
}

// isAllowedImageMime 判断 MIME 类型是否为允许上传的图片类型。
func isAllowedImageMime(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/tiff":
		return true
	default:
		return false
	}
}

// detectImageMime 通过扩展名与数据前缀检测图片 MIME 类型。
func detectImageMime(filename string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".tiff", ".tif":
		return "image/tiff"
	}
	if len(data) > 0 {
		ct := http.DetectContentType(data)
		if isAllowedImageMime(ct) {
			return ct
		}
	}
	return ""
}

// commonCodeAndTextExts 定义受支持的代码源文件与纯文本扩展名映射。
var commonCodeAndTextExts = map[string]string{
	".go":       "text/plain",
	".swift":    "text/plain",
	".ts":       "text/plain",
	".tsx":      "text/plain",
	".astro":    "text/plain",
	".js":       "text/plain",
	".jsx":      "text/plain",
	".py":       "text/plain",
	".rs":       "text/plain",
	".java":     "text/plain",
	".kt":       "text/plain",
	".c":        "text/plain",
	".h":        "text/plain",
	".cpp":      "text/plain",
	".cc":       "text/plain",
	".cxx":      "text/plain",
	".hpp":      "text/plain",
	".m":        "text/plain",
	".mm":       "text/plain",
	".rb":       "text/plain",
	".sh":       "text/plain",
	".bash":     "text/plain",
	".zsh":      "text/plain",
	".json":     "application/json",
	".yaml":     "text/yaml",
	".yml":      "text/yaml",
	".toml":     "text/plain",
	".xml":      "application/xml",
	".html":     "text/html",
	".htm":      "text/html",
	".css":      "text/css",
	".scss":     "text/css",
	".sass":     "text/css",
	".less":     "text/css",
	".sql":      "text/plain",
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".txt":      "text/plain",
}

// detectAttachmentMime 检测文件名与数据对应的 MIME 类型。
// 图片、PDF、Markdown 与常见代码/文本按内容识别；其余任意文件（docx、xlsx、pptx、zip、
// 无扩展名的二进制等）也不再拒绝，按扩展名或内容嗅探给一个 MIME 兜底接受，
// 由后端落盘后把路径交给 agent 自行读取。只有内容为空时由调用方另行拦截。
func detectAttachmentMime(filename string, data []byte) (string, bool) {
	// 1. 优先检测图片格式（支持 PNG, JPEG, GIF, WEBP, TIFF）
	imgMime := detectImageMime(filename, data)
	if imgMime != "" {
		return imgMime, true
	}

	ext := strings.ToLower(filepath.Ext(filename))

	// 2. 检测 PDF 格式
	if ext == ".pdf" || bytes.HasPrefix(data, []byte("%PDF")) {
		return "application/pdf", true
	}

	// 3. 检测 Markdown 格式
	if ext == ".md" || ext == ".markdown" {
		if len(data) > 0 && !utf8.Valid(data) {
			// 扩展名是文本但内容是二进制：按二进制兜底接受，避免把二进制误当文本，也不再拒绝。
			return fallbackAttachmentMime(ext, data, false), true
		}
		return "text/markdown", true
	}

	// 4. 常见代码源文件与纯文本
	if defaultMime, exists := commonCodeAndTextExts[ext]; exists {
		if len(data) > 0 && !utf8.Valid(data) {
			return fallbackAttachmentMime(ext, data, false), true
		}
		m := mime.TypeByExtension(ext)
		if m != "" {
			m = strings.TrimSpace(strings.Split(m, ";")[0])
		}
		if m == "" {
			m = defaultMime
		}
		return m, true
	}

	// 5. 其余任意二进制文件（docx/xlsx/pptx/zip/无扩展名等）一律兜底接受
	return fallbackAttachmentMime(ext, data, true), true
}

// fallbackAttachmentMime 为无法可视化预览的附件挑选 MIME：优先按扩展名查系统表，
// 查不到时按内容嗅探，最后退回 application/octet-stream。
// guessByExt 为 false 时跳过扩展名查询——内容与文本类扩展名不符，按扩展名会得到错误的文本 MIME。
// 此时调用方已确认内容不是合法 UTF-8 文本，嗅探结果若仍是 text/*（http.DetectContentType
// 会把 0xFF 0xFE 当成 UTF-16LE BOM 等），说明嗅探不可信，直接按二进制兜底。
func fallbackAttachmentMime(ext string, data []byte, guessByExt bool) string {
	if guessByExt {
		if m := mime.TypeByExtension(ext); m != "" {
			return strings.TrimSpace(strings.Split(m, ";")[0])
		}
	}
	if m := http.DetectContentType(data); m != "" {
		m = strings.TrimSpace(strings.Split(m, ";")[0])
		// 未按扩展名认定、且内容已知非 UTF-8 文本时，不接受嗅探出的文本类型。
		if !guessByExt && strings.HasPrefix(m, "text/") {
			return "application/octet-stream"
		}
		return m
	}
	return "application/octet-stream"
}

// detectPathAttachmentMime 根据文件名与是否为文件夹判定路径附件的 MIME，不读取文件内容。
func detectPathAttachmentMime(name string, isDir bool) string {
	if isDir {
		return directoryMimeType
	}
	cleanName := stripLineRangeSuffix(strings.TrimSpace(name))
	ext := strings.ToLower(filepath.Ext(cleanName))
	if ext == ".pdf" {
		return "application/pdf"
	}
	if ext == ".md" || ext == ".markdown" {
		return "text/markdown"
	}
	if defaultMime, exists := commonCodeAndTextExts[ext]; exists {
		if m := mime.TypeByExtension(ext); m != "" {
			if trimmed := strings.TrimSpace(strings.Split(m, ";")[0]); trimmed != "" {
				return trimmed
			}
		}
		return defaultMime
	}
	if ext != "" {
		if m := mime.TypeByExtension(ext); m != "" {
			if trimmed := strings.TrimSpace(strings.Split(m, ";")[0]); trimmed != "" {
				return trimmed
			}
		}
	}
	return "application/octet-stream"
}

// attachmentUploadTimeout 是单次附件上传的 RPC 超时上限；包级变量便于测试缩短验证超时收尾。
var attachmentUploadTimeout = 2 * time.Minute

// composerPreviewTextLimit 限制文本附件预览快照的内存上限（256KB），超限截断为只读预览。
const composerPreviewTextLimit = 256 * 1024

const (
	contextKindReview     = "review"
	contextKindAnnotation = "annotation"
	contextKindConsole    = "console"
	contextKindSelection  = "selection"
	contextKindText       = "text"
)

// classifyContextAttachment 按附件名、引用元信息与 MIME 类型归类上下文来源。
func classifyContextAttachment(name, mime string, ref *inspectorFileRef) string {
	switch filepath.Base(name) {
	case "评论.txt":
		return contextKindReview
	case "浏览器标注.txt", "浏览器标注.png":
		return contextKindAnnotation
	case "console.txt":
		return contextKindConsole
	}
	if ref != nil {
		return contextKindSelection
	}
	if isAllowedImageMime(mime) {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(name))
	if isTextLikeMime(mime) || ext == ".md" || ext == ".markdown" || ext == ".json" || ext == ".txt" {
		return contextKindText
	}
	return ""
}

// isReadableTextAttachment 判断附件是否可安全提取 UTF-8 预览文本。
func isReadableTextAttachment(name, mime string, ref *inspectorFileRef) bool {
	if isAllowedImageMime(mime) {
		return false
	}
	if ref != nil || isTextLikeMime(mime) {
		return true
	}
	switch filepath.Base(name) {
	case "评论.txt", "浏览器标注.txt", "console.txt":
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".md" || ext == ".markdown" || ext == ".json" || ext == ".txt"
}

// snapshotAttachmentPreviewText 提取非图片文本附件的 UTF-8 原文快照，超过 256KB 时按字符边界截断。
func snapshotAttachmentPreviewText(name, mime string, data []byte, ref *inspectorFileRef) string {
	if len(data) == 0 || !isReadableTextAttachment(name, mime, ref) {
		return ""
	}
	sample := data
	if len(sample) > composerPreviewTextLimit {
		sample = sample[:composerPreviewTextLimit]
		for trimmed := 0; len(sample) > 0 && !utf8.Valid(sample); trimmed++ {
			if trimmed >= utf8.UTFMax {
				return ""
			}
			sample = sample[:len(sample)-1]
		}
	} else if !utf8.Valid(sample) {
		return ""
	}
	return string(sample)
}

// addAttachment 校验并向输入框添加一个本地附件，等待发送时上传。
func (s *chatState) addAttachment(name, mime string, data []byte) bool {
	s.mu.Lock()
	threadID := s.selectedThreadID
	s.mu.Unlock()
	return s.addAttachmentToThread(threadID, name, mime, data, nil)
}

// addAttachmentToThread 复用附件限额与上传；引用明确指定文本类型，不能按被引用路径的后缀解码。
func (s *chatState) addAttachmentToThread(threadID, name, mime string, data []byte, ref *inspectorFileRef) bool {
	_, ok := s.addAttachmentToThreadID(threadID, name, mime, data, ref)
	return ok
}

// addAttachmentToThreadID 与 addAttachmentToThread 相同，并额外返回本地附件 ID。
func (s *chatState) addAttachmentToThreadID(threadID, name, mime string, data []byte, ref *inspectorFileRef) (string, bool) {
	return s.addUploadedAttachmentToThread(threadID, name, mime, data, ref, "")
}

func (s *chatState) addUploadedAttachmentToThread(threadID, name, mime string, data []byte, ref *inspectorFileRef, sourcePath string) (string, bool) {
	if len(data) == 0 {
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredEmpty", "name", name))
		return "", false
	}

	detectedMime, ok := mime, true
	if ref == nil {
		detectedMime, ok = detectAttachmentMime(name, data)
	}
	if !ok || detectedMime == "" {
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredUnsupported", "name", name))
		return "", false
	}
	mime = detectedMime

	// TIFF 转为 PNG 格式
	if ref == nil && (mime == "image/tiff" || strings.ToLower(filepath.Ext(name)) == ".tiff" || strings.ToLower(filepath.Ext(name)) == ".tif") {
		img, err := tiff.Decode(bytes.NewReader(data))
		if err == nil {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err == nil {
				data = buf.Bytes()
				mime = "image/png"
				ext := filepath.Ext(name)
				name = strings.TrimSuffix(name, ext) + ".png"
			}
		}
	}

	if len(data) > maxAttachmentBytes {
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredTooLarge", "name", name))
		return "", false
	}

	limit := s.attachmentLimit()
	s.mu.Lock()
	atts := s.attachments
	if threadID != s.selectedThreadID {
		atts = s.drafts[threadID].Attachments
	}
	if ref != nil {
		for _, att := range atts {
			if att.InspectorRef != nil && *att.InspectorRef == *ref {
				s.mu.Unlock()
				return "", false
			}
		}
	}
	if len(atts) >= limit {
		s.mu.Unlock()
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredMaxCount", "name", name, "limit", limit))
		return "", false
	}

	var totalSize int
	for _, a := range atts {
		if !a.ByPath {
			totalSize += a.Size
		}
	}
	if totalSize+len(data) > maxTotalAttachmentBytes {
		s.mu.Unlock()
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredTotalLimit", "name", name))
		return "", false
	}

	localID := nextLocalAttachmentID()
	att := composerAttachment{
		InspectorRef: ref,
		LocalID:      localID,
		Name:         name,
		MimeType:     mime,
		Size:         len(data),
		Thumb:        attachmentThumbnail(mime, data),
		Data:         attachmentPreviewData(mime, data),
		RetryData:    data,
		ContextKind:  classifyContextAttachment(name, mime, ref),
		PreviewText:  snapshotAttachmentPreviewText(name, mime, data, ref),
		SourcePath:   sourcePath,
	}
	atts = append(atts, att)
	if threadID == s.selectedThreadID {
		s.attachments = atts
	} else {
		if s.drafts == nil {
			s.drafts = make(map[string]composerDraft)
		}
		draft := s.drafts[threadID]
		draft.Attachments = atts
		s.drafts[threadID] = draft
	}
	s.mu.Unlock()
	attachmentTokenCache.Store(localID, estimateAttachmentTokens(mime, data, len(data)))
	s.publishComposerInput()
	s.invalidate()

	go s.retainProvisionalThread(threadID)
	return localID, true
}

// addPathAttachmentToThread 登记本机文件或文件夹的路径附件，跳过 20MB/50MB 大小限制，异步调用 AttachPath。
func (s *chatState) addPathAttachmentToThread(threadID, absPath, name string, ref *inspectorFileRef) bool {
	if s == nil || strings.TrimSpace(absPath) == "" {
		return false
	}
	if abs, err := filepath.Abs(absPath); err == nil {
		absPath = abs
	}
	isDir := false
	size := 0
	if info, err := os.Stat(absPath); err == nil {
		isDir = info.IsDir()
		if !isDir {
			size = int(info.Size())
		}
	}
	return s.addPathAttachmentToThreadWithInfo(threadID, absPath, name, isDir, size, ref)
}

func (s *chatState) addPathAttachmentToThreadWithInfo(threadID, absPath, name string, isDir bool, size int, ref *inspectorFileRef) bool {
	if s == nil || strings.TrimSpace(absPath) == "" {
		return false
	}
	if abs, err := filepath.Abs(absPath); err == nil {
		absPath = abs
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(absPath)
	}
	if isDir {
		size = 0
	}
	mimeType := detectPathAttachmentMime(name, isDir)

	limit := s.attachmentLimit()
	s.mu.Lock()
	atts := s.attachments
	if threadID != s.selectedThreadID {
		atts = s.drafts[threadID].Attachments
	}
	for _, att := range atts {
		if ref != nil {
			if att.InspectorRef != nil && *att.InspectorRef == *ref {
				s.mu.Unlock()
				return false
			}
			// 同一文件无行范围时也与外部路径附件去重。
			if ref.First == 0 && att.ByPath && att.InspectorRef == nil && att.SourcePath == absPath {
				s.mu.Unlock()
				return false
			}
			continue
		}
		if att.ByPath && att.SourcePath == absPath && (att.InspectorRef == nil || att.InspectorRef.First == 0) {
			s.mu.Unlock()
			return false
		}
	}
	if len(atts) >= limit {
		s.mu.Unlock()
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredMaxCount", "name", name, "limit", limit))
		return false
	}

	localID := nextLocalAttachmentID()
	att := composerAttachment{
		InspectorRef: ref,
		LocalID:      localID,
		Name:         name,
		MimeType:     mimeType,
		Size:         size,
		ByPath:       true,
		ContextKind:  classifyContextAttachment(name, mimeType, ref),
		SourcePath:   absPath,
	}
	atts = append(atts, att)
	if threadID == s.selectedThreadID {
		s.attachments = atts
	} else {
		if s.drafts == nil {
			s.drafts = make(map[string]composerDraft)
		}
		draft := s.drafts[threadID]
		draft.Attachments = atts
		s.drafts[threadID] = draft
	}
	s.mu.Unlock()
	attachmentTokenCache.Store(localID, 0)
	s.publishComposerInput()
	s.invalidate()

	go s.retainProvisionalThread(threadID)
	return true
}

// threadAttachmentsLocked 返回指定会话当前持有的附件列表；调用方需持有 s.mu。
func (s *chatState) threadAttachmentsLocked(threadID string) []composerAttachment {
	if threadID == s.selectedThreadID {
		return s.attachments
	}
	return s.drafts[threadID].Attachments
}

// removeThreadAttachmentsLocked 按本地 ID 或上传 ID 清理指定会话的临时附件；调用方需持有 s.mu。
func (s *chatState) removeThreadAttachmentsLocked(threadID string, localIDs, uploadedIDs []string) {
	if len(localIDs) == 0 && len(uploadedIDs) == 0 {
		return
	}
	dropLocal := make(map[string]bool, len(localIDs))
	for _, id := range localIDs {
		if id != "" {
			dropLocal[id] = true
		}
	}
	dropUploaded := make(map[string]bool, len(uploadedIDs))
	for _, id := range uploadedIDs {
		if id != "" {
			dropUploaded[id] = true
		}
	}
	filter := func(atts []composerAttachment) []composerAttachment {
		kept := atts[:0]
		for _, att := range atts {
			if dropLocal[att.LocalID] || (att.ID != "" && dropUploaded[att.ID]) {
				attachmentTokenCache.Delete(att.LocalID)
				continue
			}
			kept = append(kept, att)
		}
		return kept
	}
	if threadID == s.selectedThreadID {
		s.attachments = filter(s.attachments)
		return
	}
	if draft, ok := s.drafts[threadID]; ok {
		draft.Attachments = filter(draft.Attachments)
		s.drafts[threadID] = draft
	}
}

// removeAttachment 根据 localID 移除附件。
func (s *chatState) removeAttachment(localID string) {
	s.mu.Lock()
	for i, a := range s.attachments {
		if a.LocalID == localID {
			s.attachments = append(s.attachments[:i], s.attachments[i+1:]...)
			attachmentTokenCache.Delete(localID)
			break
		}
	}
	s.mu.Unlock()
	s.publishComposerInput()
	s.invalidate()
}

// updateTextAttachment 更新指定文本附件的正文快照，供发送时上传最新内容。
func (s *chatState) updateTextAttachment(localID, newText string) bool {
	if s == nil || localID == "" || len(newText) == 0 {
		return false
	}
	data := []byte(newText)
	if len(data) > maxAttachmentBytes {
		s.setAttachmentNotice(locale.T("cmpAttachEditExceedsFileLimit"))
		return false
	}

	s.mu.Lock()
	if s.sending {
		s.mu.Unlock()
		return false
	}
	targetIdx := -1
	var totalSize int
	for i := range s.attachments {
		if !s.attachments[i].ByPath {
			totalSize += s.attachments[i].Size
		}
		if s.attachments[i].LocalID == localID {
			targetIdx = i
		}
	}
	if targetIdx < 0 {
		s.mu.Unlock()
		return false
	}
	target := &s.attachments[targetIdx]
	if target.ByPath || isAllowedImageMime(target.MimeType) || target.Size > composerPreviewTextLimit {
		s.mu.Unlock()
		return false
	}
	if target.PreviewText == "" && !isReadableTextAttachment(target.Name, target.MimeType, target.InspectorRef) {
		s.mu.Unlock()
		return false
	}
	if totalSize-target.Size+len(data) > maxTotalAttachmentBytes {
		name := target.Name
		s.mu.Unlock()
		s.setAttachmentNotice(locale.T("cmpAttachIgnoredTotalLimit", "name", name))
		return false
	}

	target.PreviewText = newText
	target.Size = len(data)
	target.ID = ""
	target.Err = ""
	target.Progress = 0
	target.RetryData = data
	if target.ContextKind == "" {
		target.ContextKind = classifyContextAttachment(target.Name, target.MimeType, target.InspectorRef)
	}
	mime := target.MimeType
	if mime == "" {
		mime = "text/plain"
		target.MimeType = mime
	}
	s.mu.Unlock()

	attachmentTokenCache.Store(localID, estimateAttachmentTokens(mime, data, len(data)))
	s.publishComposerInput()
	s.invalidate()
	return true
}

func isMergeableTextAttachment(a composerAttachment) bool {
	if a.ByPath || isAllowedImageMime(a.MimeType) || a.PreviewText == "" || a.Size > composerPreviewTextLimit {
		return false
	}
	return a.Err == ""
}

func formatMergedContextSection(a composerAttachment) string {
	var heading string
	switch a.ContextKind {
	case contextKindReview:
		heading = "## 审阅评论"
	case contextKindAnnotation:
		heading = "## 浏览器标注"
	case contextKindConsole:
		heading = "## 控制台日志"
	case contextKindSelection:
		heading = "## 代码选区"
		if a.Name != "" {
			heading += "（" + a.Name + "）"
		}
	default:
		heading = "## 文本附件"
		if a.Name != "" {
			heading += "（" + a.Name + "）"
		}
	}
	return heading + "\n\n" + a.PreviewText
}

// mergeContextAttachments 将选定（localIDs 为空时取全部已完成上传）的文本上下文附件合并为单个「上下文草稿.txt」并触发上传，
// 同时保留未被合并的附件（例如图片截图）。
func (s *chatState) mergeContextAttachments(localIDs []string) bool {
	if s == nil {
		return false
	}
	var wanted map[string]bool
	if len(localIDs) > 0 {
		wanted = make(map[string]bool, len(localIDs))
		for _, id := range localIDs {
			if id != "" {
				wanted[id] = true
			}
		}
	}

	s.mu.Lock()
	if s.sending {
		s.mu.Unlock()
		return false
	}
	var selected []composerAttachment
	var kept []composerAttachment
	var keptSize int
	for _, a := range s.attachments {
		match := len(wanted) == 0 || wanted[a.LocalID]
		if match && isMergeableTextAttachment(a) {
			selected = append(selected, a)
			continue
		}
		kept = append(kept, a)
		if !a.ByPath {
			keptSize += a.Size
		}
	}
	if len(selected) < 2 {
		s.mu.Unlock()
		return false
	}

	sections := make([]string, 0, len(selected))
	for _, a := range selected {
		sections = append(sections, formatMergedContextSection(a))
	}
	mergedText := strings.Join(sections, "\n\n")
	mergedBytes := []byte(mergedText)
	if len(mergedBytes) > maxAttachmentBytes {
		s.mu.Unlock()
		s.setAttachmentNotice(locale.T("cmpAttachMergeExceedsFileLimit"))
		return false
	}
	if keptSize+len(mergedBytes) > maxTotalAttachmentBytes {
		s.mu.Unlock()
		s.setAttachmentNotice(locale.T("cmpAttachMergeExceedsTotalLimit"))
		return false
	}

	for _, a := range selected {
		attachmentTokenCache.Delete(a.LocalID)
	}
	newLocalID := nextLocalAttachmentID()
	mergedAtt := composerAttachment{
		LocalID:     newLocalID,
		Name:        "上下文草稿.txt",
		MimeType:    "text/plain",
		Size:        len(mergedBytes),
		RetryData:   mergedBytes,
		ContextKind: contextKindText,
		PreviewText: snapshotAttachmentPreviewText("上下文草稿.txt", "text/plain", mergedBytes, nil),
	}
	s.attachments = append(kept, mergedAtt)
	threadID := s.selectedThreadID
	s.mu.Unlock()

	attachmentTokenCache.Store(newLocalID, estimateAttachmentTokens("text/plain", mergedBytes, len(mergedBytes)))
	s.publishComposerInput()
	s.invalidate()
	go s.retainProvisionalThread(threadID)
	return true
}

// clearContextDrafts 清空当前会话中的全部上下文附件与长文本粘贴片段，并触发重绘。
func (s *chatState) clearContextDrafts() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.sending {
		s.mu.Unlock()
		return
	}
	for _, a := range s.attachments {
		attachmentTokenCache.Delete(a.LocalID)
	}
	s.attachments = nil
	hadSnippets := len(s.snippets) > 0
	s.snippets = nil
	s.snippetPreviewID = 0
	if s.editingFollowUpID == "" {
		if s.drafts == nil {
			s.drafts = make(map[string]composerDraft)
		}
		entry := s.drafts[s.selectedThreadID]
		if len(entry.Snippets) > 0 {
			hadSnippets = true
		}
		entry.Attachments = nil
		entry.Snippets = nil
		if strings.TrimSpace(entry.Text) == "" {
			delete(s.drafts, s.selectedThreadID)
		} else {
			s.drafts[s.selectedThreadID] = entry
		}
	}
	s.mu.Unlock()
	if hadSnippets {
		s.persistDraftsAsync()
	}
	s.publishComposerInput()
	s.invalidate()
}

// addAttachmentFiles 在后台协程检查每个外部路径：
// 文件夹与非图片普通文件直接登记为路径附件，图片文件保持读取字节并上传。
func (s *chatState) addAttachmentFiles(paths []string) {
	if s == nil || len(paths) == 0 {
		return
	}
	s.mu.Lock()
	threadID := s.selectedThreadID
	s.mu.Unlock()
	pathsCopy := append([]string(nil), paths...)
	go s.processAttachmentFiles(threadID, pathsCopy)
}

func (s *chatState) processAttachmentFiles(threadID string, paths []string) {
	var rejected []rejectedAttachment
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		absPath := p
		if abs, err := filepath.Abs(p); err == nil {
			absPath = abs
		}
		name := filepath.Base(absPath)
		info, err := os.Stat(absPath)
		if err != nil {
			rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrReadFile")})
			continue
		}
		if info.IsDir() {
			s.addPathAttachmentToThreadWithInfo(threadID, absPath, name, true, 0, nil)
			continue
		}
		if !info.Mode().IsRegular() {
			rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrReadFile")})
			continue
		}

		imgMime := detectImageMime(name, nil)
		if imgMime == "" {
			if info.Size() > 0 {
				f, openErr := os.Open(absPath)
				if openErr != nil {
					rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrReadFile")})
					continue
				}
				var head [512]byte
				n, readErr := io.ReadFull(f, head[:])
				if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
					f.Close()
					rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrReadFile")})
					continue
				}
				imgMime = detectImageMime(name, head[:n])
				if imgMime != "" {
					if info.Size() > int64(maxAttachmentBytes) {
						f.Close()
						rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrExceedsFileLimit")})
						continue
					}
					data, err := io.ReadAll(io.LimitReader(io.MultiReader(bytes.NewReader(head[:n]), f), int64(maxAttachmentBytes+1)))
					f.Close()
					if err != nil {
						rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrReadFile")})
						continue
					}
					if len(data) > maxAttachmentBytes {
						rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrExceedsFileLimit")})
						continue
					}
					s.addUploadedAttachmentToThread(threadID, name, imgMime, data, nil, absPath)
					continue
				}
				f.Close()
			}
			s.addPathAttachmentToThreadWithInfo(threadID, absPath, name, false, int(info.Size()), nil)
			continue
		}

		// 已知图片扩展名：在读满前先检查文件大小，避免把超大图片读入内存。
		if info.Size() > int64(maxAttachmentBytes) {
			rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrExceedsFileLimit")})
			continue
		}
		f, openErr := os.Open(absPath)
		if openErr != nil {
			rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrReadFile")})
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(f, int64(maxAttachmentBytes+1)))
		f.Close()
		if readErr != nil {
			rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrReadFile")})
			continue
		}
		if len(data) > maxAttachmentBytes {
			rejected = append(rejected, rejectedAttachment{name: name, reason: locale.T("cmpAttachErrExceedsFileLimit")})
			continue
		}
		s.addUploadedAttachmentToThread(threadID, name, imgMime, data, nil, absPath)
	}

	if len(rejected) > 0 {
		s.setAttachmentNotice(formatRejectionNotice(rejected))
	}
}

// clipboardReaderFunc 定义剪贴板读取函数签名。
type clipboardReaderFunc func() (hasImage bool, name string, mime string, data []byte, filePaths []string)

// defaultClipboardReader 是生产环境下默认的剪贴板读取实现。
func defaultClipboardReader() (bool, string, string, []byte, []string) {
	// 优先检查剪贴板中的文件列表。
	// ReadFiles 读取的是合并后的摘要数据，遇到系统剪贴板切换或格式协商失败时会整体返回错误；
	// 此时仍应继续检查图片格式，不能把一张图片的粘贴当成纯文本。
	if files, err := mygo.Clipboard.ReadFiles(); err == nil && len(files) > 0 {
		return true, "", "", nil, files
	}

	formats := mygo.Clipboard.Formats()

	for _, candidate := range []struct{ mime, ext string }{
		{"image/png", ".png"}, {"image/jpeg", ".jpg"},
		{"image/gif", ".gif"}, {"image/webp", ".webp"},
	} {
		for _, f := range formats {
			if string(f) == candidate.mime {
				data, err := mygo.Clipboard.ReadFormat(f)
				if err == nil && len(data) > 0 {
					return true, "pasted-image" + candidate.ext, candidate.mime, data, nil
				}
			}
		}
	}
	for _, f := range formats {
		if strings.HasPrefix(string(f), "image/") {
			if data := mygo.Clipboard.ReadImage(); len(data) > 0 {
				return true, "pasted-image.png", "image/png", data, nil
			}
			break
		}
	}

	// 纯文本不拦截，交给 TextArea 正常粘贴
	return false, "", "", nil, nil
}

// clipboardReader 是可被测试替换的包级剪贴板读取函数。
var clipboardReader clipboardReaderFunc = defaultClipboardReader
var clipboardFilesReader = mygo.Clipboard.ReadFiles

// tryPasteImage 尝试从剪贴板读取文件路径或图片数据并添加为附件。
func (s *chatState) tryPasteImage() bool {
	hasAttach, name, mime, data, filePaths := clipboardReader()
	if !hasAttach {
		return false
	}
	if len(filePaths) > 0 {
		s.addAttachmentFiles(filePaths)
		return true
	}
	if len(data) > 0 {
		s.addAttachment(name, mime, data)
		return true
	}
	return false
}

// isPastedFilePath 判断粘贴回调拿到的文本是否就是剪贴板里文件本身的路径。
// 从访达复制文件时系统会同时提供文件 URL 与内含文本，其中的文本不应插进草稿。
func isPastedFilePath(text string, filePaths []string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len(filePaths) == 0 {
		return false
	}
	for _, p := range filePaths {
		if p == "" {
			continue
		}
		if trimmed == p || trimmed == filepath.Base(p) {
			return true
		}
	}
	return false
}

// handlePaste 处理输入框的粘贴：剪贴板含图片或文件时作为附件加入并吞掉这次粘贴；
// 纯文本里算长文本的不直接插入（会把输入框撑爆），收成附件行里的卡片并吞掉粘贴；
// 短文本仍交给输入框正常插入并返回 false。
func (s *chatState) handlePaste(text string) bool {
	if strings.TrimSpace(text) != "" {
		if filePaths, err := clipboardFilesReader(); err == nil && isPastedFilePath(text, filePaths) {
			s.addAttachmentFiles(filePaths)
			return true
		}
		return s.pasteLongText(text)
	}
	return s.tryPasteImage()
}

// truncateAttachmentName 截断过长的文件名用于在胶囊中紧凑展示。
func truncateAttachmentName(name string, maxLen int) string {
	runes := []rune(name)
	if len(runes) <= maxLen {
		return name
	}
	ext := filepath.Ext(name)
	extRunes := []rune(ext)
	if len(extRunes) >= maxLen-3 {
		return string(runes[:maxLen-3]) + "..."
	}
	baseLen := maxLen - 3 - len(extRunes)
	return string(runes[:baseLen]) + "..." + ext
}

// attachmentTokenCache 按附件 localID 缓存 token 估算值，避免每帧渲染重复解码图片。
var attachmentTokenCache sync.Map // map[string]int

// estimateAttachmentTokens 粗略估算单个附件占用的 token 数。
// 图片按 Claude 公式 宽×高/750 计算并封顶 1600，长边超过 1568 时先等比缩放再计算；
// 文本/代码按字符数估算（CJK 每字约 1 token，其余每 4 字约 1 token，向上取整）；
// PDF 按每 3KB 约 1000 token 的粗略经验值估算（真实值随排版与内嵌图片波动很大），至少 1000；
// docx/xlsx/pptx/zip 等二进制文件不会解码进上下文（由 agent 按落盘路径自行读取），估算为 0，
// 避免按字节数被误报为超过上下文。
func estimateAttachmentTokens(mime string, data []byte, size int) int {
	if size <= 0 {
		size = len(data)
	}
	switch {
	case isAllowedImageMime(mime):
		img := decodeAttachmentImage(mime, data)
		if img == nil {
			// 解码失败时按图片上限计，宁可高估也不漏报。
			return 1600
		}
		bounds := img.Bounds()
		w, h := bounds.Dx(), bounds.Dy()
		if w <= 0 || h <= 0 {
			return 1600
		}
		long := w
		if h > long {
			long = h
		}
		if long > 1568 {
			scale := float64(1568) / float64(long)
			w = int(float64(w)*scale + 0.5)
			h = int(float64(h)*scale + 0.5)
			if w < 1 {
				w = 1
			}
			if h < 1 {
				h = 1
			}
		}
		tokens := (w*h + 749) / 750
		if tokens > 1600 {
			tokens = 1600
		}
		if tokens < 1 {
			tokens = 1
		}
		return tokens
	case mime == "application/pdf":
		tokens := size / 3000 * 1000
		if tokens < 1000 {
			tokens = 1000
		}
		return tokens
	case isTextLikeMime(mime):
		return estimateTextTokens(data, size)
	default:
		// 其他二进制文件不进入上下文，不计 token。
		return 0
	}
}

// isTextLikeMime 判断 MIME 是否属于文本或代码类附件（与 detectAttachmentMime 的分类保持一致）。
func isTextLikeMime(mime string) bool {
	return strings.HasPrefix(mime, "text/") || mime == "application/json" || mime == "application/xml"
}

// estimateTextTokens 按字符数估算文本 token：CJK 每字约 1 token，其余每 4 字约 1 token，向上取整。
func estimateTextTokens(data []byte, size int) int {
	if len(data) == 0 {
		// 没有内容时退回按字节数的保守估算。
		return size / 4
	}
	var cjk, other int
	for _, r := range string(data) {
		if isCJKRune(r) {
			cjk++
		} else {
			other++
		}
	}
	return cjk + (other+3)/4
}

// isCJKRune 判断字符是否属于常见 CJK 表意文字或假名、谚文范围。
func isCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

// attachmentTokensFor 返回单个附件的 token 估算值；路径附件不计 token，其余优先取缓存，未命中时按 MIME 与大小回退估算。
func attachmentTokensFor(att composerAttachment) int {
	if att.ByPath {
		return 0
	}
	if v, ok := attachmentTokenCache.Load(att.LocalID); ok {
		if n, ok := v.(int); ok {
			return n
		}
	}
	return estimateAttachmentTokens(att.MimeType, nil, att.Size)
}

// attachmentTokenNotice 在附件估算 token 超过剩余上下文 80% 时返回提示文案，否则返回空字符串。
// limitTokens <= 0（上下文上限未知）时不提示；剩余上下文最小按 0 计。
func attachmentTokenNotice(attTokens, usedTokens, limitTokens int64) string {
	if limitTokens <= 0 {
		return ""
	}
	remaining := limitTokens - usedTokens
	if remaining < 0 {
		remaining = 0
	}
	if float64(attTokens) <= float64(remaining)*0.8 {
		return ""
	}
	return locale.T("cmpAttachTokenWarning",
		"tokens", formatTokenCount(int64(attTokens)),
		"remaining", formatTokenCount(int64(remaining)))
}

type attCategory int

const (
	categoryImage attCategory = iota
	categoryDir
	categoryPDF
	categoryMDText
	categoryCode
	// categoryFile 用于 docx/xlsx/pptx/zip 等不可预览的二进制文件：只显示文件名、tag 与大小。
	categoryFile
)

func classifyAttachment(name, mime string) (attCategory, string) {
	if isDirectoryMime(mime) {
		return categoryDir, "DIR"
	}
	ext := strings.ToLower(filepath.Ext(stripLineRangeSuffix(name)))
	if isAllowedImageMime(mime) || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" || ext == ".tiff" || ext == ".tif" {
		return categoryImage, "IMG"
	}
	if mime == "application/pdf" || ext == ".pdf" {
		return categoryPDF, "PDF"
	}
	if ext == ".md" || ext == ".markdown" || ext == ".txt" || mime == "text/markdown" {
		tag := "TXT"
		if ext == ".md" || ext == ".markdown" || mime == "text/markdown" {
			tag = "MD"
		}
		return categoryMDText, tag
	}
	tag := strings.ToUpper(strings.TrimPrefix(ext, "."))
	if tag == "" {
		tag = "FILE"
	}
	if _, isCode := commonCodeAndTextExts[ext]; isCode {
		return categoryCode, tag
	}
	// 非图片、非 PDF、非文本/代码的二进制文件按普通文件渲染，不做内容预览。
	return categoryFile, tag
}

// renderAttachmentSpinner 在 Draw 回调里按 p.Now() 计算相位绘制轻量转圈，
// 仅在上传中挂载；减少动效开启时不调度下一帧。
func renderAttachmentSpinner(key string, size float32, color style.Color, label string) ui.Element {
	c := ui.Current()
	box := ui.Box().Key(key).Style(style.Width(size), style.Height(size), style.NoShrink(true))
	if label != "" {
		box.Label(label)
	}
	ui.OnCleanup(func() {
		cancelMotionRepaint(c, box)
	})
	return box.Draw(func(p *ui.Painter, r ui.Rect) {
		const periodMs = 750
		strokeW := float32(1.75)
		radius := (min(r.W, r.H) - strokeW) / 2
		if radius <= 0 {
			return
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		track := (&ui.Path{}).Circle(cx, cy, radius)
		p.StrokePath(track, strokeW, color.Alpha(0.28))
		var angle float32
		if !reduceMotionPeek() && !p.ReduceMotion() {
			ms := int(p.Now().UnixMilli() % periodMs)
			requestMotionRepaint(c, box, 30)
			angle = float32(ms) / float32(periodMs) * 360
		}
		arc := (&ui.Path{}).Circle(cx, cy, radius).Trim(0, 0.32).Cap(ui.RoundCap)
		p.Transform(ui.Rotation(angle).Around(cx, cy), func() {
			p.StrokePath(arc, strokeW, color)
		})
	})
}

// renderAttachmentRemoveButton 渲染附件卡片上的 × 删除按钮；overlay 为 true 时叠放在图片缩略图右上角，
// 平时透明、卡片悬停或按钮获得键盘焦点时淡入（透明时仍可点击与聚焦）。
func renderAttachmentRemoveButton(s *chatState, a composerAttachment, sending, overlay bool) ui.Element {
	btn := ui.ButtonBase().Key("composer-attach-remove-" + a.LocalID).
		Label(locale.T("cmpAttachRemoveItem", "name", a.Name)).
		Disabled(sending).
		OnClick(func() {
			s.removeAttachment(a.LocalID)
		})
	focusRing(btn)
	if overlay {
		// 叠在缩略图上时用半透明深色底，保证 × 在任何图片上都可见。
		// 淡入进度挂在按钮自身上：透明不影响命中检测与焦点顺序，键盘与 a11y 照常可用。
		btn.Style(
			style.Width(ControlSM),
			style.Height(ControlSM),
			style.Padding(0),
			style.Radius(RadiusPill),
			style.Position(style.Absolute),
			style.Top(-Space1),
			style.Right(-Space1),
			style.Opacity(0),
			style.GroupHover(style.Opacity(1)),
			style.GroupFocusWithin(style.Opacity(1)),
			style.When(func() bool { return sending || a.Err != "" }, style.Opacity(1)),
			style.When(func() bool { return !reduceMotion() }, motionFadeFastStyle),
			style.Background(style.Transparent),
			style.Align(style.Center),
			style.Justify(style.Center),
			composerPressStyle(!sending),
		).
			Children(func() {
				ui.Box().Key("composer-attach-remove-pill-"+a.LocalID).
					Style(style.Width(ControlKbd), style.Height(ControlKbd), style.Radius(RadiusPill), style.Background(composerAttachScrim), style.Align(style.Center), style.Justify(style.Center)).
					Children(func() {
						ui.Text("×").Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.AccentText))
					})
			})
		return btn
	}
	wrap := ui.Box().Key("composer-attach-remove-wrap-"+a.LocalID).
		Style(
			style.Width(ControlSM),
			style.Height(ControlSM),
			style.Position(style.Absolute),
			style.Top(0),
			style.Right(0),
			style.Opacity(0),
			style.GroupHover(style.Opacity(1)),
			style.GroupFocusWithin(style.Opacity(1)),
			style.When(func() bool { return sending }, style.Opacity(1)),
			style.When(func() bool { return !reduceMotion() }, motionFadeFastStyle),
		).
		Children(func() {
			btn.Group().
				Style(
					style.Width(ControlSM),
					style.Height(ControlSM),
					style.Radius(RadiusXS),
					style.Background(style.Transparent),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
					composerPressStyle(!sending),
				).
				Children(func() {
					ui.Text("×").
						Style(
							style.FontSize(uiFontBind(TypeFootnote)),
							style.TextColor(style.Palette.TextMuted),
							style.GroupHover(style.TextColor(style.Palette.Text)),
						)
				})
		})
	return wrap
}

// renderAttachmentUploadBar 渲染图片卡片底部的 3px 上传进度条：
// 拿得到进度（Progress > 0）时画 accent 进度段；拿不到时画不定进度轨道。
func renderAttachmentUploadBar(a composerAttachment) {
	progress := a.Progress
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}

	const railHeight float32 = 3
	barStyle := style.Of(
		style.Position(style.Absolute),
		style.Left(0),
		style.Right(0),
		style.Bottom(0),
		style.Height(railHeight),
	)
	if progress <= 0 {
		// 上传是一次 RPC，拿不到中间进度：画不定比例填充条，并标为加载中供辅助功能识别。
		barStyle = style.Of(barStyle, style.Background(style.Palette.AccentText.Alpha(0.25)))
		ui.Row().Key("composer-attach-progress-" + a.LocalID).
			Label(locale.T("cmpAttachLoading")).
			Style(barStyle).
			Children(func() {
				ui.Box().Key("composer-attach-progress-indet-"+a.LocalID).
					Style(style.Height(railHeight), style.Grow(0.38), style.Background(style.Palette.Accent))
				ui.Box().Style(style.Height(railHeight), style.Grow(0.62))
			})
		return
	}
	ui.Row().Key("composer-attach-progress-" + a.LocalID).
		Style(barStyle).
		Children(func() {
			ProgressBar(ProgressBarProps{
				Key:    "composer-attach-progress-track-" + a.LocalID,
				Label:  locale.T("cmpAttachUploadProgress"),
				Ratio:  func() float32 { return progress },
				Height: railHeight,
				Track:  style.Palette.AccentText.Alpha(0.25),
				Fill:   style.Palette.Accent,
			}).Style(style.Grow(1))
		})
}

// renderImageAttachmentCard 渲染图片附件卡片：常驻 1px 描边，失败时显示红色描边。
func renderImageAttachmentCard(s *chatState, a composerAttachment, sending bool) ui.Element {
	tip := a.Name
	if a.Err != "" {
		tip = a.Name + "\n" + a.Err
	}

	capMotion := motionCapsule()
	cardStyle := style.Of(
		style.Width(composerAttachThumbSize),
		style.Height(composerAttachThumbSize),
		style.Radius(RadiusMD),
		style.Background(ThemeSurfaceRaised),
		style.Align(style.Center),
		style.Justify(style.Center),
		capMotion,
	)
	if a.Err != "" {
		cardStyle = style.Of(cardStyle, style.BorderWidth(composerAttachErrorBorder), style.BorderColor(style.Palette.Danger))
	} else {
		cardStyle = style.Of(
			cardStyle,
			style.BorderWidth(Hairline),
			style.BorderColor(style.Palette.Border),
			style.Hover(style.BorderColor(style.Palette.TextMuted.Alpha(0.35))),
		)
	}
	var card ui.Element
	card = ui.Row().Key("composer-attach-" + a.LocalID).
		Group().
		Style(cardStyle).
		Tooltip(tip)

	card.Children(func() {
		ui.Box().Key("composer-attach-clip-"+a.LocalID).
			Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Radius(RadiusMD), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center)).
			Children(func() {
				// 缩略图铺满卡片；解码失败时退回回形针图标。
				if a.Thumb != nil {
					// 点击缩略图放大：与消息内图片共用同一个浮层。× 删除按钮是后绘制的兄弟节点，
					// 命中检测自顶向下，点 × 只删除附件不会触发这里的放大。
					previewBtn := ui.ButtonBase().Key("composer-attach-preview-"+a.LocalID).
						Label(locale.T("cmpAttachZoomPreview", "name", a.Name)).
						Style(style.Padding(0), style.Width(composerAttachThumbSize), style.Height(composerAttachThumbSize), style.Radius(RadiusMD), style.Background(style.Transparent), style.Cursor(style.CursorPointer), composerPressStyle(true)).
						Tooltip(locale.T("cmpAttachClickToZoomTip", "tip", tip)).
						OnClick(func() {
							openComposerAttachmentPreview(s, a)
						})
					previewBtn.Children(func() {
						ui.Image(a.Thumb).
							Key("composer-attach-thumb-"+a.LocalID).
							Style(style.Width(composerAttachThumbSize), style.Height(composerAttachThumbSize))
					})
				} else {
					ui.Icon(IconPaperclip()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
				}
			})

		// 删除按钮随卡片悬停、获得焦点或失败时淡入，平时透明但仍可点击与聚焦。
		renderAttachmentRemoveButton(s, a, sending, true)
	})
	return card
}

// openComposerAttachmentPreview 打开附件预览：
// 文件夹调用系统文件管理器显示；图片保持放大浮层；非图片打开分类预览弹窗。
func openComposerAttachmentPreview(s *chatState, a composerAttachment) {
	if s == nil {
		return
	}
	if a.ByPath && isDirectoryMime(a.MimeType) {
		if a.SourcePath != "" {
			attachPreviewRevealItem(a.SourcePath)
		}
		return
	}
	if !a.ByPath && a.InspectorRef == nil && isAllowedImageMime(a.MimeType) {
		var src ui.ImageSource
		if img := decodeAttachmentImage(a.MimeType, a.Data); img != nil {
			src = ui.NewBitmap(img)
		} else if a.Thumb != nil {
			src = a.Thumb
		}
		if src == nil {
			return
		}
		setImagePreview(s, &imagePreviewState{src: src, alt: a.Name})
		return
	}
	openAttachmentPreviewForComposer(s, a.LocalID, 0)
}

func categoryColor(cat attCategory) style.Color {
	switch cat {
	case categoryPDF:
		return style.Palette.Danger
	case categoryMDText:
		return style.Palette.TextMuted
	case categoryCode:
		return style.Palette.Accent
	case categoryFile:
		return style.Palette.TextMuted
	default:
		return style.Palette.TextMuted
	}
}

// attachmentExtBadgeInfo 返回附件的分类、显示类型标与色标颜色，带后缀的文件也保留类型标。
func attachmentExtBadgeInfo(a composerAttachment) (attCategory, string, style.Color) {
	cat, tag := classifyAttachment(a.Name, a.MimeType)
	if cat == categoryDir {
		return cat, tag, style.Palette.TextMuted
	}
	if a.InspectorRef != nil {
		cat = categoryMDText
	}
	switch a.ContextKind {
	case contextKindReview, contextKindAnnotation, contextKindConsole, contextKindSelection:
		if srcTag := contextAttachmentBadge(a); srcTag != "" {
			tag = srcTag
		}
	default:
		if tag == "" {
			if srcTag := contextAttachmentBadge(a); srcTag != "" {
				tag = srcTag
			} else {
				tag = "FILE"
			}
		}
	}
	return cat, tag, categoryColor(cat)
}

// renderAttachmentExtBadge 渲染扩展名色标徽章。
func renderAttachmentExtBadge(key string, cat attCategory, tag string, catCol style.Color) {
	bg := style.Palette.Text.Alpha(0.08)
	switch cat {
	case categoryCode:
		bg = style.Palette.Accent.Alpha(0.12)
	case categoryPDF:
		bg = catCol.Alpha(0.14)
	}
	ui.Row().Key(key).
		Style(style.Height(ControlKbd), style.Padding(0, Space1), style.Radius(RadiusXS), style.Background(bg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
		Children(func() {
			ui.Text(tag).
				Style(style.FontSize(uiFontBind(TypeMicro)), style.FontWeight(style.Weight(
					weightFor(600))), style.TextColor(catCol), style.SingleLine(true))
		})
}

const (
	composerFileChipMaxWidth    float32 = 240
	composerAttachMoreReserve   float32 = 64
	composerAttachDraftReserve  float32 = 72
	composerAttachManageWidth   float32 = 520
	composerAttachManageMaxH    float32 = 440
	composerAttachErrReasonMaxW float32 = 84
)

// renderFileAttachmentChip 渲染非图片附件紧凑横条胶囊：
// 左侧扩展名色标，中间文件名（中间截断），右侧文件大小；
// 悬停或键盘焦点进入时 × 与大小在同一位置交叉淡入且宽度不变；
// 失败时就地显示原因与重试按钮，悬停时原因淡出、重试按钮左移让出 ×。
func renderFileAttachmentChip(s *chatState, a composerAttachment, sending bool) ui.Element {
	cat, tag, catCol := attachmentExtBadgeInfo(a)
	tip := a.Name
	if a.Err != "" {
		tip = a.Name + "\n" + a.Err
	}

	label := locale.T("cmpAttachCardLabel", "name", a.Name)

	capMotion := motionCapsule()
	card := ui.ButtonBase().Key("composer-attach-" + a.LocalID).
		Group().
		Label(label).
		Tooltip(tip).
		OnClick(func() {
			openComposerAttachmentPreview(s, a)
		})

	cardStyle := style.Of(
		style.Height(ControlLG),
		style.MaxWidth(composerFileChipMaxWidth),
		style.Padding(0, Space2, 0, Space2),
		style.Radius(RadiusMD),
		style.BorderWidth(Hairline),
		style.Cursor(style.CursorPointer),
		composerPressStyle(true),
		capMotion,
	)
	if a.Err != "" {
		cardStyle = style.Of(
			cardStyle,
			style.BorderColor(style.Palette.Danger),
			style.Background(func() style.Color { return buttonOverlay(ThemeSurface(), ThemeDanger().Alpha(0.07)) }),
		)
	} else {
		cardStyle = style.Of(
			cardStyle,
			style.BorderColor(style.Palette.Border),
			style.Hover(style.BorderColor(style.Palette.TextMuted.Alpha(0.35))),
			style.Background(func() style.Color { return buttonOverlay(ThemeSurface(), ThemeHover()) }),
		)
	}
	card.Style(cardStyle)
	focusRing(card)

	_ = card.Children(func() {
		ui.Row().Key("composer-attach-content-"+a.LocalID).
			Style(style.Gap(Space2), style.Align(style.Center)).
			Children(func() {
				if cat == categoryDir {
					ui.Icon(IconFolder()).
						Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				} else {
					renderAttachmentExtBadge("composer-attach-badge-"+a.LocalID, cat, tag, catCol)
				}

				nameColor := style.Palette.Text
				if a.Err != "" {
					nameColor = style.Palette.Danger
				}
				ui.Text(a.Name).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(nameColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).
					TruncateMiddle()

				if a.Err != "" {
					shift := ControlSM + Space0
					ui.Row().Key("composer-attach-err-slot-"+a.LocalID).
						Style(style.Align(style.Center), style.Gap(Space0), style.NoShrink(true)).
						Children(func() {
							ui.Row().Key("composer-attach-err-reason-"+a.LocalID).
								Style(
									style.MinWidth(shift),
									style.MaxWidth(composerAttachErrReasonMaxW),
									style.Justify(style.End),
									style.Align(style.Center),
									style.Opacity(1),
									style.GroupHover(style.Opacity(0)),
									style.GroupFocusWithin(style.Opacity(0)),
									style.When(func() bool { return sending }, style.Opacity(0)),
									style.When(func() bool { return !reduceMotion() }, motionFadeFastStyle),
								).
								PassThrough(true).
								Children(func() {
									ui.Text(a.Err).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
								})
							ui.Box().Key("composer-attach-err-actions-"+a.LocalID).
								Style(style.Width(ControlSM), style.Height(ControlSM), style.Align(style.Center), style.Justify(style.Center)).
								Children(func() {
									renderAttachmentRemoveButton(s, a, sending, false)
								})
						})
					return
				}

				sizeStr := ""
				if a.Size > 0 && a.InspectorRef == nil {
					sizeStr = formatFileSize(int64(a.Size))
				}
				ui.Box().Key("composer-attach-meta-slot-"+a.LocalID).
					Style(style.MinWidth(ControlSM), style.Height(ControlSM), style.Align(style.Center), style.Justify(style.End), style.NoShrink(true)).
					Children(func() {
						if sizeStr != "" {
							ui.Text(sizeStr).
								Style(
									style.FontSize(uiFontBind(TypeCaption)),
									style.TextColor(ThemeTertiaryText),
									style.SingleLine(true),
									style.Opacity(1),
									style.GroupHover(style.Opacity(0)),
									style.GroupFocusWithin(style.Opacity(0)),
									style.When(func() bool { return sending }, style.Opacity(0)),
									style.When(func() bool { return !reduceMotion() }, motionFadeFastStyle),
								)
						}
						renderAttachmentRemoveButton(s, a, sending, false)
					})
			})
	})
	return card
}

type attachTrayItem struct {
	key        string
	isSnippet  bool
	snippet    composerSnippet
	attachment composerAttachment
}

func estimateAttachItemWidth(item attachTrayItem) float32 {
	if item.isSnippet {
		titleLen := utf8.RuneCountInString(snippetChipTitle(item.snippet.Text))
		return min(composerFileChipMaxWidth, float32(titleLen)*7+Space3*2+IconSM+IconMD+Space2*2)
	}
	a := item.attachment
	cat, tag := classifyAttachment(a.Name, a.MimeType)
	if !a.ByPath && a.InspectorRef == nil && cat == categoryImage {
		return composerAttachThumbSize
	}
	if tag == "" {
		tag = "FILE"
	}
	badgeW := float32(utf8.RuneCountInString(tag))*6.5 + Space1*2
	if cat == categoryDir {
		badgeW = IconSM
	}
	nameW := float32(utf8.RuneCountInString(a.Name)) * 7
	rightW := ControlSM
	if a.Err != "" {
		rightW = min(composerAttachErrReasonMaxW, max(ControlSM+Space0, float32(utf8.RuneCountInString(a.Err))*6.5)) + Space0 + ControlSM
	} else if a.Size > 0 && a.InspectorRef == nil {
		rightW = max(ControlSM, float32(len(formatFileSize(int64(a.Size))))*6.5)
	}
	w := Space2*2 + badgeW + Space2 + nameW + Space2 + rightW
	if w > composerFileChipMaxWidth {
		w = composerFileChipMaxWidth
	}
	return w
}

// packAttachmentRows 计算最多两行能完整放下的附件条目数。
// 超出两行时在第二行末尾为「+N 个」按钮（以及可选的草稿区按钮）预留空间。
func packAttachmentRows(itemWidths []float32, availW, gap, moreReserve, tailReserve float32) int {
	n := len(itemWidths)
	if n == 0 || availW <= 0 {
		return n
	}

	// 第一行
	i := 0
	row1W := float32(0)
	for i < n {
		w := itemWidths[i]
		nextW := w
		if i > 0 {
			nextW = row1W + gap + w
		}
		if i > 0 && nextW > availW {
			break
		}
		row1W = nextW
		i++
	}
	if i == n {
		return n
	}

	// 检查剩余条目是否全部能放进第二行（无需「+N 个」）
	row2TotalW := float32(0)
	fitsAll := true
	for j := i; j < n; j++ {
		w := itemWidths[j]
		if j > i {
			row2TotalW += gap
		}
		row2TotalW += w
		if row2TotalW > availW {
			fitsAll = false
			break
		}
	}
	if fitsAll && tailReserve > 0 {
		if row2TotalW+gap+tailReserve > availW {
			fitsAll = false
		}
	}
	if fitsAll {
		return n
	}

	// 超出两行：在第二行末尾预留「+N 个」按钮空间，至少隐藏 1 个。
	reserve := moreReserve
	if tailReserve > 0 {
		reserve += gap + tailReserve
	}
	row2W := float32(0)
	vis := i
	for j := i; j < n-1; j++ {
		w := itemWidths[j]
		need := w + gap + reserve
		if j > i {
			need += row2W + gap
		}
		if need > availW {
			break
		}
		if j > i {
			row2W += gap
		}
		row2W += w
		vis++
	}
	return vis
}

func renderAttachmentNoticeBar(key, closeLabel, text string, onClose func()) {
	collapseMotion := motionCollapse()
	ui.Row().Key(key).
		Style(
			style.Width(style.Fill),
			style.Gap(Space2),
			style.Padding(Space1, Space3, Space1, Space3),
			style.Radius(RadiusMD),
			style.Background(func() style.Color { return buttonOverlay(ThemeSurface(), ThemeWarning().Alpha(0.09)) }),
			style.BorderWidth(Hairline),
			style.BorderColor(style.Palette.Warning.Alpha(0.35)),
			style.Align(style.Center), collapseMotion,
		).
		Children(func() {
			ui.Icon(IconOctagonAlert()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Warning))
			ui.Text(text).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Warning), style.Grow(1), style.MinWidth(0))

			closeBtn := ui.ButtonBase().Key(key+"-close").
				Label(closeLabel).
				Tooltip(locale.T("cmpAttachDismissNotice")).
				Style(style.Width(ControlXS), style.Height(ControlXS), style.Radius(RadiusXS), style.Background(style.Transparent), style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), composerPressStyle(true)).
				OnClick(onClose)
			focusRing(closeBtn)
			closeBtn.Children(func() {
				ui.Text("×").Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Warning))
			})
		})
}

// renderAttachmentManageModal 渲染附件超出两行时点开「+N 个」打开的「全部附件」管理弹窗，
// 列出全部附件和长文本片段，支持逐个移除、失败重试与清空全部。
func renderAttachmentManageModal(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	openSig := s.composerView.attachManageOpenSignal()
	ui.Watch(func() bool {
		currentThreadID := s.selectionSignal().Get()
		inp := s.composerInputSignal().Get()
		_ = s.composerAttachExtraSignal().Get()
		if !s.composerView.attachManageOpen {
			return false
		}
		totalCount := len(inp.attachments) + len(inp.snippets)
		if totalCount == 0 || s.composerView.attachManageThreadID != currentThreadID {
			s.composerView.attachManageOpen = false
			return false
		}
		return true
	}, func(open, _ bool) {
		openSig.Set(open)
	})
	ui.Watch(openSig.Get, func(open, prev bool) {
		if prev && !open && s.composerView.attachManageOpen {
			s.composerView.attachManageOpen = false
			s.publishComposerAttachExtra()
			s.invalidate()
		}
	})

	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Top(0),
			style.Right(0),
			style.Bottom(0),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Background(style.RGBA(0, 0, 0, ScrimOpacity)),
		)
		panel.Style(
			style.MaxWidth(func() float32 { return c.Size().Get().Width - Space8 }),
			style.MaxHeight(func() float32 { return c.Size().Get().Height - Space8 }),
			style.Padding(0),
		)

		dialogMotion := motionDialog()
		ui.Column().Key("composer-attach-manage-modal").
			Label(locale.T("cmpAttachAll")).
			Style(
				style.Width(func() float32 {
					return min(composerAttachManageWidth, max(composerContextDraftModalMinWidth, c.Size().Get().Width-Space8))
				}),
				style.Height(func() float32 {
					return min(composerAttachManageMaxH, max(composerContextDraftModalMinHeight, c.Size().Get().Height-Space8))
				}),
				style.Background(style.Palette.Surface),
				style.BorderWidth(Hairline),
				style.BorderColor(style.Palette.Border),
				style.Radius(RadiusLG),
				style.Overflow(style.Clip),
				dialogMotion,
			).
			Children(func() {
				type attachManageSnap struct {
					attachments []composerAttachment
					snippets    []composerSnippet
					sending     bool
				}
				manageSnapMemo := ui.NewMemoFunc(func() attachManageSnap {
					_ = s.composerInputSignal().Get()
					_ = s.composerAttachExtraSignal().Get()
					s.mu.Lock()
					attachments := append([]composerAttachment(nil), s.attachments...)
					snippets := append([]composerSnippet(nil), s.snippets...)
					sending := s.sending
					s.mu.Unlock()
					return attachManageSnap{
						attachments: attachments,
						snippets:    snippets,
						sending:     sending,
					}
				}, func(a, b attachManageSnap) bool {
					return a.sending == b.sending &&
						slices.Equal(a.snippets, b.snippets) &&
						slices.EqualFunc(a.attachments, b.attachments, composerAttachmentEqual)
				})
				snippetsMemo := ui.NewMemoFunc(func() []composerSnippet {
					return manageSnapMemo.Get().snippets
				}, slices.Equal)
				attachmentsMemo := ui.NewMemoFunc(func() []composerAttachment {
					return manageSnapMemo.Get().attachments
				}, func(a, b []composerAttachment) bool {
					return slices.EqualFunc(a, b, composerAttachmentEqual)
				})
				isSending := func() bool { return manageSnapMemo.Get().sending }

				ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
					ui.Row().Key("composer-attach-manage-header").
						Style(style.Width(style.Fill), style.Padding(Space3, Space5), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
						Children(func() {
							ui.Text(func() string {
								snap := manageSnapMemo.Get()
								return locale.T("cmpAttachAllCount", "count", len(snap.attachments)+len(snap.snippets))
							}).
								Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(style.Palette.Text), style.Grow(1))
							IconButton(IconButtonProps{
								Key:     "composer-attach-manage-header-close",
								Icon:    IconX(),
								Label:   locale.T("cmpAttachCloseAll"),
								Tooltip: locale.T("commonClose"),
								Size:    ControlSM,
								Variant: ButtonGhost,
								OnClick: func() {
									s.composerView.setAttachManageOpen(false)
									s.publishComposerAttachExtra()
									s.invalidate()
								},
							})
						})

					ui.ScrollView().Key("composer-attach-manage-scroll").
						Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
						TrackScroll(s.composerView.attachManageScrollState()).
						Children(func() {
							ui.Column().Key("composer-attach-manage-list").
								Style(style.Width(style.Fill), style.Padding(Space4, Space5), style.Gap(Space2)).
								Children(func() {
									ui.For(snippetsMemo, func(sn composerSnippet) int { return sn.ID }, func(snVal composerSnippet) {
										title := snippetChipTitle(snVal.Text)
										ui.Row().Key(fmt.Sprintf("composer-attach-manage-sn-%d", snVal.ID)).
											Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Gap(Space3), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Align(style.Center)).
											Children(func() {
												renderAttachmentExtBadge(fmt.Sprintf("composer-attach-manage-sn-badge-%d", snVal.ID), categoryMDText, locale.T("cmpAttachBadgeLongText"), ThemeSecondaryText())
												ui.Column().Key(fmt.Sprintf("composer-attach-manage-sn-meta-%d", snVal.ID)).
													Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
													Children(func() {
														ui.Text(title).
															Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"))
														ui.Text(formatContextTextStats(snVal.Text)).
															Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
													})
												Button(ButtonOpts{
													Key:      fmt.Sprintf("composer-attach-manage-sn-del-%d", snVal.ID),
													Text:     locale.T("cmpRemove"),
													Label:    locale.T("cmpAttachRemoveSnippet", "name", title),
													Size:     ControlSM,
													Variant:  ButtonDanger,
													Disabled: isSending,
													OnClick: func() {
														s.removeSnippet(snVal.ID)
													},
												})
											})
									})
									ui.For(attachmentsMemo, func(a composerAttachment) string { return a.LocalID }, func(a composerAttachment) {
										cat, tag, catCol := attachmentExtBadgeInfo(a)
										sub := ""
										switch {
										case a.Err != "":
											sub = a.Err
										case a.Size > 0:
											sub = formatFileSize(int64(a.Size))
										}
										rowKey := "composer-attach-manage-att-" + a.LocalID
										ui.Row().Key(rowKey).
											Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Gap(Space3), style.Radius(RadiusMD), style.Background(ThemeSurfaceMain), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Align(style.Center)).
											Children(func() {
												if cat == categoryDir {
													ui.Icon(IconFolder()).
														Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
												} else {
													renderAttachmentExtBadge(rowKey+"-badge", cat, tag, catCol)
												}
												ui.Column().Key(rowKey+"-meta").
													Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
													Children(func() {
														ui.Text(a.Name).
															Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"))
														if sub != "" {
															subColor := style.Palette.TextMuted
															if a.Err != "" {
																subColor = style.Palette.Danger
															}
															ui.Text(sub).
																Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(subColor), style.SingleLine(true), style.Ellipsis("…"))
														}
													})
												Button(ButtonOpts{
													Key:      rowKey + "-remove",
													Text:     locale.T("cmpRemove"),
													Label:    locale.T("cmpRemoveItem", "name", a.Name),
													Size:     ControlSM,
													Variant:  ButtonDanger,
													Disabled: isSending,
													OnClick: func() {
														s.removeAttachment(a.LocalID)
													},
												})
											})
									})
								})
						})

					ui.Row().Key("composer-attach-manage-footer").
						Style(style.Width(style.Fill), style.Padding(Space3, Space5), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).
						Children(func() {
							ui.Box().Style(style.Grow(1))
							Button(ButtonOpts{
								Key:      "composer-attach-manage-clear",
								Text:     locale.T("cmpClearAll"),
								Label:    locale.T("cmpAttachClearAllLabel"),
								Size:     ControlSM,
								Variant:  ButtonDanger,
								Disabled: isSending,
								OnClick: func() {
									s.clearContextDrafts()
									s.clearAttachmentNotice()
									s.composerView.setAttachManageOpen(false)
									s.publishComposerAttachExtra()
									s.invalidate()
								},
							})
							Button(ButtonOpts{
								Key:     "composer-attach-manage-done",
								Text:    locale.T("commonDone"),
								Label:   locale.T("commonDone"),
								Size:    ControlSM,
								Variant: ButtonPrimary,
								OnClick: func() {
									s.composerView.setAttachManageOpen(false)
									s.publishComposerAttachExtra()
									s.invalidate()
								},
							})
						})
				})
			})
	})
}

type composerAttachmentsSnap struct {
	notice          string
	tokenNotice     string
	showTokenNotice bool
	attachments     []composerAttachment
	snippets        []composerSnippet
	previewID       int
	sending         bool
	currentThreadID string
	hasAny          bool
}

var composerAttachmentsRenderHook func()

func inspectorFileRefEqual(a, b *inspectorFileRef) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func composerAttachmentEqual(a, b composerAttachment) bool {
	return inspectorFileRefEqual(a.InspectorRef, b.InspectorRef) &&
		a.LocalID == b.LocalID &&
		a.Name == b.Name &&
		a.MimeType == b.MimeType &&
		a.Size == b.Size &&
		a.ID == b.ID &&
		a.ByPath == b.ByPath &&
		a.Err == b.Err &&
		a.Progress == b.Progress &&
		a.Thumb == b.Thumb &&
		a.ContextKind == b.ContextKind &&
		a.PreviewText == b.PreviewText &&
		a.SourcePath == b.SourcePath &&
		bytes.Equal(a.RetryData, b.RetryData) &&
		bytes.Equal(a.Data, b.Data)
}

func composerAttachmentsSnapEqual(a, b composerAttachmentsSnap) bool {
	return a.notice == b.notice &&
		a.tokenNotice == b.tokenNotice &&
		a.showTokenNotice == b.showTokenNotice &&
		a.previewID == b.previewID &&
		a.sending == b.sending &&
		a.currentThreadID == b.currentThreadID &&
		a.hasAny == b.hasAny &&
		slices.Equal(a.snippets, b.snippets) &&
		slices.EqualFunc(a.attachments, b.attachments, composerAttachmentEqual)
}

// renderAttachments 渲染内嵌在输入卡片顶部的提示细条与附件条；没有附件和提示时不占高度。
func renderAttachments(s *chatState) {
	c := ui.Current()
	winSize := c.Size()
	attMemo := ui.NewMemoFunc(func() composerAttachmentsSnap {
		if s == nil {
			return composerAttachmentsSnap{}
		}
		_ = s.selectionSignal().Get()
		_ = s.catalogSignal().Get()
		_ = s.timelineSignal().Get()
		_ = s.composerInputSignal().Get()
		_ = s.composerAttachExtraSignal().Get()

		notice := s.attachmentNotice()
		s.mu.Lock()
		hasAtts := len(s.attachments) > 0
		var attachments []composerAttachment
		if hasAtts {
			attachments = append([]composerAttachment(nil), s.attachments...)
		}
		snippets := append([]composerSnippet(nil), s.snippets...)
		previewID := s.snippetPreviewID
		sending := s.sending
		currentThreadID := s.selectedThreadID
		var currentThread *Thread
		for _, th := range s.threads {
			if th.ID == s.selectedThreadID {
				t := th
				currentThread = &t
				break
			}
		}
		s.mu.Unlock()

		var tokenNotice string
		if hasAtts && currentThread != nil {
			var attTokens int64
			for _, att := range attachments {
				attTokens += int64(attachmentTokensFor(att))
			}
			if used, limit, ok := currentThreadContextTokens(s, currentThread); ok {
				tokenNotice = attachmentTokenNotice(attTokens, used, limit)
			}
		}
		showToken := tokenNotice != "" && tokenNotice != s.composerView.dismissedTokenNotice
		hasItems := hasAtts || len(snippets) > 0
		return composerAttachmentsSnap{
			notice:          notice,
			tokenNotice:     tokenNotice,
			showTokenNotice: showToken,
			attachments:     attachments,
			snippets:        snippets,
			previewID:       previewID,
			sending:         sending,
			currentThreadID: currentThreadID,
			hasAny:          notice != "" || showToken || hasItems,
		}
	}, composerAttachmentsSnapEqual)

	ui.Effect(func() {
		snap := attMemo.Get()
		if snap.tokenNotice == "" && s != nil {
			s.composerView.dismissedTokenNotice = ""
		}
	})

	ui.Show(func() bool { return attMemo.Get().hasAny }, func() {
		collapseMotion := motionCollapse()
		ui.Column().Style(style.Width(style.Fill), collapseMotion).PassThrough(true).Children(func() {
			ui.Column().Key("composer-attachments-container").
				Style(
					style.Width(style.Fill),
					style.Padding(Space3, Space4, Space2, Space4),
					style.Gap(Space2),
					style.BorderColor(style.Palette.Text.Alpha(0.10)),
					style.BorderWidth(0, 0, Hairline, 0),
				).
				PassThrough(true).
				Children(func() {
					ui.Dynamic(func() {
						if composerAttachmentsRenderHook != nil {
							composerAttachmentsRenderHook()
						}
						snap := attMemo.Get()
						if !snap.hasAny {
							return
						}
						notice := snap.notice
						tokenNotice := snap.tokenNotice
						showTokenNotice := snap.showTokenNotice
						attachments := snap.attachments
						snippets := snap.snippets
						previewID := snap.previewID
						sending := snap.sending
						currentThreadID := snap.currentThreadID
						hasItems := len(attachments) > 0 || len(snippets) > 0

						ui.Column().Style(style.Width(style.Fill), style.Gap(Space2)).PassThrough(true).Children(func() {
							// 附件 token 估算超限提示（实时计算，带 × 手动关闭）
							if showTokenNotice {
								renderAttachmentNoticeBar("composer-attachment-token-notice", locale.T("cmpAttachDismissContextNotice"), tokenNotice, func() {
									s.composerView.dismissedTokenNotice = tokenNotice
									s.publishComposerAttachExtra()
									s.invalidate()
								})
							}

							// 超限或类型错误提示细条（带 × 手动关闭，不再定时自动清除）
							if notice != "" {
								renderAttachmentNoticeBar("composer-attachment-notice", locale.T("cmpAttachDismissAttachNotice"), notice, func() {
									s.clearAttachmentNotice()
								})
							}

							// 附件胶囊行：长文本粘贴卡片排在附件前面，最多显示两行，超出收纳为「+N 个」。
							if hasItems {
								items := make([]attachTrayItem, 0, len(snippets)+len(attachments))
								for _, sn := range snippets {
									items = append(items, attachTrayItem{
										key:       fmt.Sprintf("sn-%d", sn.ID),
										isSnippet: true,
										snippet:   sn,
									})
								}
								for _, att := range attachments {
									items = append(items, attachTrayItem{
										key:        "att-" + att.LocalID,
										attachment: att,
									})
								}

								showDraftBtn := shouldShowContextDraftButton(attachments, snippets)
								showClearBtn := len(items) >= 2

								stripRow := ui.Row().Key("composer-attachments-strip").
									Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(Space2))
								stripRow.Children(func() {
									listRow := ui.Row().Key("composer-attachments-row").
										Style(style.Grow(1), style.MinWidth(0), style.Gap(Space2), style.Wrap(true), style.Align(style.Center))
									listRowSize := listRow.Size()
									widthsRev := ui.NewSignal(uint64(0))
									visibleCountMemo := ui.NewMemo(func() int {
										_ = widthsRev.Get()
										availW := listRowSize.Get().Width
										if availW <= 0 {
											winW := winSize.Get().Width
											availW = min(composerDockMaxWidth, max(240, winW-2*Space6)) - 2*Space4
											if showClearBtn {
												availW -= 48
											}
										}
										widths := make([]float32, len(items))
										for idx, it := range items {
											if w, ok := s.composerView.attachChipWidths[it.key]; ok && w > 0 {
												widths[idx] = w
											} else {
												widths[idx] = estimateAttachItemWidth(it)
											}
										}
										var tailReserve float32
										if showDraftBtn {
											tailReserve = composerAttachDraftReserve
										}
										return packAttachmentRows(widths, availW, Space2, composerAttachMoreReserve, tailReserve)
									})

									listRow.Children(func() {
										ui.DynamicOn(visibleCountMemo.Get, func(visibleCount int) {
											hiddenCount := len(items) - visibleCount
											for _, it := range items[:visibleCount] {
												item := it
												var el ui.Element
												if item.isSnippet {
													wrap := ui.Box().Key("composer-attach-sn-wrap-" + item.key).
														Style(style.NoShrink(true)).
														Children(func() {
															renderSnippetChip(s, item.snippet, previewID == item.snippet.ID, sending)
														})
													el = wrap
												} else {
													a := item.attachment
													cat, _ := classifyAttachment(a.Name, a.MimeType)
													if !a.ByPath && a.InspectorRef == nil && cat == categoryImage {
														el = renderImageAttachmentCard(s, a, sending)
													} else {
														el = renderFileAttachmentChip(s, a, sending)
													}
												}
												elSize := el.Size()
												ui.Watch(func() float32 { return elSize.Get().Width }, func(w, _ float32) {
													if w <= 0 {
														return
													}
													if s.composerView.attachChipWidths == nil {
														s.composerView.attachChipWidths = make(map[string]float32)
													}
													if prev, ok := s.composerView.attachChipWidths[item.key]; !ok || math.Abs(float64(w-prev)) > 0.5 {
														s.composerView.attachChipWidths[item.key] = w
														widthsRev.Set(widthsRev.Peek() + 1)
													}
												})
											}

											if hiddenCount > 0 {
												moreCapMotion := motionCapsule()
												moreBtn := ui.ButtonBase().Key("composer-attachments-more").
													Label(locale.T("cmpAttachViewAllLabel", "count", len(items))).
													Style(style.Height(ControlLG), style.Padding(0, Space3), style.Radius(RadiusMD), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.45)), style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), style.Cursor(style.CursorPointer), composerPressStyle(true), moreCapMotion).
													Tooltip(locale.T("cmpAttachViewAllTip")).
													OnClick(func() {
														s.composerView.setAttachManageOpen(true)
														s.composerView.attachManageThreadID = currentThreadID
														s.publishComposerAttachExtra()
														s.invalidate()
													})
												focusRing(moreBtn)
												moreBtn.Children(func() {
													ui.Text(locale.T("cmpAttachMoreCount", "count", hiddenCount)).
														Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
												})
											}

											if showDraftBtn {
												Button(ButtonOpts{
													Key:     "composer-attachments-drafts",
													Text:    locale.T("cmpAttachDraftsBtn"),
													Label:   locale.T("cmpAttachOpenDraftsLabel"),
													Variant: ButtonSecondary,
													Size:    ControlSM,
													Tooltip: locale.T("cmpAttachOpenDraftsTip"),
													OnClick: func() {
														openComposerContextDraftModal(s, "")
													},
												})
											}
										})
									})

									if showClearBtn {
										clearCapMotion := motionCapsule()
										clearBtn := ui.ButtonBase().Key("composer-attachments-clear").
											Group().
											Label(locale.T("cmpAttachClearLabel")).
											Disabled(sending).
											Style(
												style.Height(ControlSM),
												style.Padding(0, Space2),
												style.Margin(Space1, 0, 0, 0),
												style.Radius(RadiusSM),
												style.Cursor(style.CursorPointer),
												style.Background(style.Transparent),
												style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
												composerPressStyle(!sending),
												clearCapMotion,
											).
											OnClick(func() {
												s.clearContextDrafts()
												s.clearAttachmentNotice()
											})
										focusRing(clearBtn)
										clearBtn.Children(func() {
											clearTextStyle := style.Of(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true))
											if !sending {
												clearTextStyle = style.Of(clearTextStyle, style.GroupHover(style.TextColor(style.Palette.Danger)))
											}
											ui.Text(locale.T("cmpAttachClearText")).Style(clearTextStyle)
										})
									}
								})
							}
						})
					})
				})
		})
	})
	renderComposerContextDraftModal(s)
	renderAttachmentManageModal(s)
	renderAttachmentPreviewModal(s)
}
