import { defineMessages } from '../index';

export const composerPartsMessages = defineMessages({
  'zh-Hans': {
    imagePreviewAria: (name: string) => `图片预览 ${name}`,
    closeImagePreview: '关闭图片预览',
    attachedFilesAria: '已添加附件',
    attachmentTitleWithSize: (name: string, size: string) => `${name}（${size}）`,
    previewAttachmentAria: (name: string) => `预览附件 ${name}`,
    attachmentFallback: '附件',
    removeAttachmentAria: (name: string) => `移除附件 ${name}`,
    addAttachment: '添加附件',
    untitledChat: '未命名会话',
    removeMentionAria: (title: string) => `移除引用 ${title}`,
    imagesUnsupportedSkipped: '当前模型不支持图片，已跳过选中的图片',
    browserCannotFilterAttachments: '当前浏览器不支持筛选附件，请只选择非图片文件',
    chatDetail: (detail: string) => `会话 · ${detail}`,
    chatGroup: '会话',
    filesGroup: '文件',
    loadingCommands: 'Mac 正在读取命令列表，稍后会自动补全',
    loadCommandsFailed: '命令列表读取失败，仅显示内置命令',
    loadSkillsFailed: '技能列表读取失败'
  },
  en: {
    imagePreviewAria: (name: string) => `Image preview: ${name}`,
    closeImagePreview: 'Close image preview',
    attachedFilesAria: 'Attached files',
    attachmentTitleWithSize: (name: string, size: string) => `${name} (${size})`,
    previewAttachmentAria: (name: string) => `Preview attachment ${name}`,
    attachmentFallback: 'Attachment',
    removeAttachmentAria: (name: string) => `Remove attachment ${name}`,
    addAttachment: 'Add attachment',
    untitledChat: 'Untitled Chat',
    removeMentionAria: (title: string) => `Remove mention ${title}`,
    imagesUnsupportedSkipped: 'The current Model does not support images; selected images were skipped',
    browserCannotFilterAttachments: 'This browser cannot filter attachments; please select non-image files only',
    chatDetail: (detail: string) => `Chat · ${detail}`,
    chatGroup: 'Chat',
    filesGroup: 'Files',
    loadingCommands: 'Mac is loading commands; completions will appear shortly',
    loadCommandsFailed: 'Failed to load commands; showing built-in commands only',
    loadSkillsFailed: 'Failed to load skills'
  }
});
