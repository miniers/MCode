package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"mcode/internal/fsutil"
	"mcode/internal/remote/wire"
)

// 覆盖保存工作区文件，对应桌面端内置编辑器的保存动作。复用 files.read 的工作区定位与路径校验。
// 只覆盖「已存在的普通文本文件」：不创建新文件、不写目录、不写二进制。
// filesWriteHeaderBytes 是二进制探测的头部字节数，与 files.read 一致。
const filesWriteHeaderBytes = 512

// FilesWrite 原子覆盖工作区内已存在的文本文件。
// expectedHash 非空时先比对磁盘当前内容的 SHA-256，不一致返回版本冲突。
func (b *MemoryBackend) FilesWrite(ctx context.Context, p wire.FilesWriteExtParams) (wire.FilesWriteExtResult, error) {
	root, err := b.threadWorkspaceRoot(p.ThreadID)
	if err != nil {
		return wire.FilesWriteExtResult{}, err
	}

	// 复用读取侧的路径校验：绝对路径、~、.. 与解析后越界的符号链接都在这里被拒绝。
	targetFile, err := resolveWorkspacePath(root, p.Path)
	if err != nil {
		return wire.FilesWriteExtResult{}, err
	}

	if isGitRelated(p.Path, targetFile) {
		return wire.FilesWriteExtResult{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: "cannot write .git internals",
		}
	}

	f, err := os.Open(targetFile)
	if err != nil {
		if os.IsNotExist(err) {
			// 只允许覆盖已存在的文件，不通过远程写入创建新文件。
			return wire.FilesWriteExtResult{}, &wire.RPCError{
				Code:    wire.ErrCodeFileNotFound,
				Message: fmt.Sprintf("file not found: %s", p.Path),
			}
		}
		return wire.FilesWriteExtResult{}, &wire.RPCError{
			Code:    wire.ErrCodeFileNotFound,
			Message: fmt.Sprintf("failed to open file: %v", err),
		}
	}

	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return wire.FilesWriteExtResult{}, &wire.RPCError{
			Code:    wire.InternalError,
			Message: fmt.Sprintf("failed to stat file: %v", err),
		}
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return wire.FilesWriteExtResult{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: "Not a regular file",
		}
	}

	// 二进制探测与读取侧同一套判据：头部含 0x00 或不是合法 UTF-8 就按二进制拒绝。
	if fi.Size() > 0 {
		header := make([]byte, filesWriteHeaderBytes)
		n, readErr := f.ReadAt(header, 0)
		if readErr != nil && readErr != io.EOF {
			_ = f.Close()
			return wire.FilesWriteExtResult{}, &wire.RPCError{
				Code:    wire.InternalError,
				Message: fmt.Sprintf("failed to read file header: %v", readErr),
			}
		}
		header = header[:n]
		binary := bytes.IndexByte(header, 0) != -1
		if !binary {
			if _, _, ok := cleanUTF8Chunk(header); !ok {
				binary = true
			}
		}
		if binary {
			_ = f.Close()
			return wire.FilesWriteExtResult{}, &wire.RPCError{
				Code:    wire.ErrCodeOperationRejected,
				Message: "cannot write binary file",
			}
		}
	}

	// ReadAt 不移动文件游标，这里从 0 开始整文件哈希，用于冲突检测。
	expectedHash := ""
	if p.ExpectedHash != "" {
		expectedHash, err = normalizeFileHash(p.ExpectedHash)
		if err != nil {
			_ = f.Close()
			return wire.FilesWriteExtResult{}, &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: "expectedHash must be a 64-character hex SHA-256",
			}
		}
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil {
			_ = f.Close()
			return wire.FilesWriteExtResult{}, &wire.RPCError{
				Code:    wire.InternalError,
				Message: fmt.Sprintf("failed to hash file: %v", err),
			}
		}
		if hex.EncodeToString(sum.Sum(nil)) != expectedHash {
			_ = f.Close()
			return wire.FilesWriteExtResult{}, &wire.RPCError{
				Code:    wire.ErrCodeVersionConflict,
				Message: "file content changed since it was read; reload and retry",
			}
		}
	}
	_ = f.Close()

	data := []byte(p.Content)
	perm := fi.Mode().Perm()
	if perm == 0 {
		perm = 0o644
	}
	if err := writeWorkspaceFileAtomic(targetFile, data, perm); err != nil {
		return wire.FilesWriteExtResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: fmt.Sprintf("failed to write file: %v", err),
		}
	}

	return wire.FilesWriteExtResult{
		Hash: fileContentHashHex(data),
		Size: int64(len(data)),
	}, nil
}

// writeWorkspaceFileAtomic 保留原文件权限，原子替换文件内容。
func writeWorkspaceFileAtomic(path string, data []byte, perm os.FileMode) error {
	return fsutil.WriteFileAtomic(path, data, perm)
}

// normalizeFileHash 规范化客户端传入的哈希：去空白、转小写，并校验为 64 位十六进制。
func normalizeFileHash(hash string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(hash))
	if len(clean) != 64 {
		return "", errors.New("hash must be 64 hex characters")
	}
	if _, err := hex.DecodeString(clean); err != nil {
		return "", err
	}
	return clean, nil
}
