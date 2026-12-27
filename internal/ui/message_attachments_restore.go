package mcodeui

import (
	"context"
	"errors"
	"strings"

	"mcode/internal/locale"
)

// loadMessageAttachments 把已发送消息的附件读回成输入框附件，供撤回和编辑后重发；任一附件读不到就返回错误。
func (s *chatState) loadMessageAttachments(ctx context.Context, threadID string, m Message) ([]composerAttachment, error) {
	if len(m.Media) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, "local_upload", true), previewMediaReadTimeout)
	defer cancel()
	attachments := make([]composerAttachment, 0, len(m.Media))
	for _, med := range m.Media {
		att := composerAttachment{
			LocalID:     nextLocalAttachmentID(),
			Name:        med.Name,
			MimeType:    med.MimeType,
			ContextKind: classifyContextAttachment(med.Name, med.MimeType, nil),
		}
		if med.Path != "" {
			att.ByPath = true
			att.SourcePath = med.Path
			attachmentTokenCache.Store(att.LocalID, 0)
			attachments = append(attachments, att)
			continue
		}
		reader, ok := timelineMediaReader(s)
		if !ok {
			return nil, errors.New(locale.T("tlErrClientNoAttachmentRead"))
		}
		_, data, err := reader.ReadMessageMedia(ctx, threadID, m.ID, med.ID, "full")
		if err != nil {
			return nil, err
		}
		att.Size = len(data)
		att.Thumb = attachmentThumbnail(med.MimeType, data)
		att.Data = attachmentPreviewData(med.MimeType, data)
		att.RetryData = data
		att.PreviewText = snapshotAttachmentPreviewText(med.Name, med.MimeType, data, nil)
		attachmentTokenCache.Store(att.LocalID, estimateAttachmentTokens(med.MimeType, data, len(data)))
		attachments = append(attachments, att)
	}
	return attachments, nil
}

// reuploadMessageAttachments 把已发送消息的附件重新登记到后端，返回可随新消息发送的附件 ID。
func (s *chatState) reuploadMessageAttachments(ctx context.Context, threadID string, m Message) ([]string, error) {
	attachments, err := s.loadMessageAttachments(ctx, threadID, m)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, att := range attachments {
		attachmentTokenCache.Delete(att.LocalID)
		id, err := uploadAttachmentSpec(ctx, s.client, pendingAttachmentUploadSpec{
			name: att.Name, mimeType: att.MimeType, byPath: att.ByPath, sourcePath: att.SourcePath, data: att.RetryData,
		})
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// restoreRecalledDraftLocked 把撤回的原文和附件并入未打开会话的草稿；调用方需持有 s.mu。
func (s *chatState) restoreRecalledDraftLocked(threadID, prompt string, attachments []composerAttachment) {
	d := s.takeDraftLocked(threadID)
	text := prompt
	if strings.TrimSpace(d.Text) != "" {
		text = mergeQueuedDraftText(d.Text, []string{prompt})
	}
	s.stashDraftLocked(threadID, text, append(d.Attachments, attachments...), d.Snippets)
}
