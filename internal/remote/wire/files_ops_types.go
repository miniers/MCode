package wire

// 工作区文件新建、重命名、移到废纸篓与复制的参数和结果，实现在 internal/remote/files_ops.go。
// 所有路径都是相对工作区根目录的路径，不接受绝对路径、~ 与越界路径；
// 返回的 Path 同样相对工作区根目录，并统一使用正斜杠。

// FilesCreateParams 是 FilesCreate 的参数。
type FilesCreateParams struct {
	ThreadID string `json:"threadID"`
	// Path 是待创建的相对路径，父目录必须已经存在。
	Path string `json:"path"`
	// Dir 为 true 时创建目录，否则创建空文件。
	Dir bool `json:"dir,omitempty"`
}

// FilesCreateResult 是 FilesCreate 的结果。
// Path 是新建条目的相对路径（正斜杠）。
type FilesCreateResult struct {
	Path string `json:"path"`
}

// FilesRenameParams 是 FilesRename 的参数。
type FilesRenameParams struct {
	ThreadID string `json:"threadID"`
	// Path 是已存在的源路径。
	Path string `json:"path"`
	// NewPath 是目标路径，不能已存在。
	NewPath string `json:"newPath"`
}

// FilesRenameResult 是 FilesRename 的结果。
// Path 是重命名后的相对路径（正斜杠）。
type FilesRenameResult struct {
	Path string `json:"path"`
}

// FilesTrashParams 是 FilesTrash 的参数。
type FilesTrashParams struct {
	ThreadID string `json:"threadID"`
	// Path 是要移到废纸篓的相对路径。
	Path string `json:"path"`
}

// FilesTrashResult 是 FilesTrash 的结果，没有额外字段。
type FilesTrashResult struct{}

// FilesDuplicateParams 是 FilesDuplicate 的参数。
type FilesDuplicateParams struct {
	ThreadID string `json:"threadID"`
	// Path 是要复制的普通文件路径。
	Path string `json:"path"`
}

// FilesDuplicateResult 是 FilesDuplicate 的结果。
// Path 是副本的相对路径（正斜杠），形如 "a copy.txt" 或 "a copy 2.txt"。
type FilesDuplicateResult struct {
	Path string `json:"path"`
}
