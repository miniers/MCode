package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"mcode/internal/fsutil"
	"mcode/internal/locale"
	"mcode/internal/providers/agy/quota"
)

var loginTimeout = 5 * time.Minute

// ErrReloginEmailMismatch 重新登录时授权的 Google 账号邮箱与目标账号已有邮箱不一致。
var ErrReloginEmailMismatch = errors.New("登录的 Google 账号与该账号不一致")

// Login 在隔离目录中拉起 agy acp 触发官方浏览器登录，完成后读取邮箱与额度并采纳或合并到目标账号。
func (m *Manager) Login(ctx context.Context, targetID string) (Account, error) {
	if targetID == SystemAccountID {
		return Account{}, errors.New("cannot login for the system account")
	}

	var targetEmail string
	if targetID != "" {
		acc, exists := m.Get(targetID)
		if !exists {
			return Account{}, ErrAccountNotFound
		}
		targetEmail = acc.Email
	}

	if m.opts.QuotaProbe == nil {
		return Account{}, errors.New("agy: quota probe is not configured")
	}

	tempID := uuid.NewString()
	cleanupTemp := func() {
		_ = os.RemoveAll(m.accountDir(tempID))
	}

	if err := m.setupAccountLayout(tempID); err != nil {
		cleanupTemp()
		return Account{}, fmt.Errorf("setup login layout for %s: %w", tempID, err)
	}

	_, env, args, err := m.buildRuntimeEnv(tempID)
	if err != nil {
		cleanupTemp()
		return Account{}, fmt.Errorf("build login env for %s: %w", tempID, err)
	}

	loginCtx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	res, err := m.opts.QuotaProbe(loginCtx, tempID, env, args, true)
	if err != nil {
		cleanupTemp()
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(loginCtx.Err(), context.DeadlineExceeded) {
			return Account{}, fmt.Errorf("%s: %w", locale.T("provAgyLoginTimeout"), err)
		}
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return Account{}, err
		}
		if errors.Is(err, ErrQuotaAuth) {
			return Account{}, fmt.Errorf("%s: %w", locale.T("provAgyLoginIncomplete"), err)
		}
		return Account{}, fmt.Errorf("%s: %w", locale.T("provAgyLoginFailed"), err)
	}

	email := strings.TrimSpace(res.Email)
	if email == "" {
		cleanupTemp()
		return Account{}, errors.New(locale.T("provAgyLoginNoEmail"))
	}

	if targetID != "" && !strings.EqualFold(targetEmail, email) {
		cleanupTemp()
		return Account{}, ErrReloginEmailMismatch
	}

	acc, err := m.adoptTerminalLoginLocked(tempID, res)
	if err != nil {
		cleanupTemp()
		return Account{}, err
	}
	return acc, nil
}

// TerminalLogin 为备用终端登录预建一个待定账号的目录布局，返回隔离环境参数。
func (m *Manager) TerminalLogin() (id string, env []string, args []string, err error) {
	tempID := uuid.NewString()
	if err := m.setupAccountLayout(tempID); err != nil {
		return "", nil, nil, fmt.Errorf("setup terminal login layout: %w", err)
	}

	homeDir := m.accountHomeDir(tempID)
	env, args = isolatedAgyEnvArgs(homeDir)

	// 本机 agy --help 未提供类似 login 或 auth 的专门子命令，未登录时直接启动交互式 agy 会话即可触发认证，
	// 因此子命令留空，仅传递 --gemini_dir 隔离目录参数（由 isolatedAgyEnvArgs 一并给出）。
	return tempID, env, args, nil
}

// AdoptTerminalLogin 通过本地额度探针核验指定待定账号的登录态并采纳合并。
func (m *Manager) AdoptTerminalLogin(ctx context.Context, id string) (Account, error) {
	// 系统账号映射宿主机真实凭证，禁止通过本入口读取/采纳。
	if id == SystemAccountID {
		return Account{}, errors.New("cannot adopt terminal login for the system account")
	}
	if m.opts.QuotaProbe == nil {
		return Account{}, errors.New("agy: quota probe is not configured")
	}
	if !isolatedLoginAvailable(ctx, m.accountHomeDir(id)) {
		return Account{}, errors.New(locale.T("provAgyTerminalLoginNotDetected"))
	}

	_, env, args, err := m.buildRuntimeEnv(id)
	if err != nil {
		return Account{}, fmt.Errorf("build terminal login env for %s: %w", id, err)
	}

	probeCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	res, err := m.opts.QuotaProbe(probeCtx, id, env, args, true)
	if err != nil {
		if errors.Is(err, ErrQuotaAuth) {
			return Account{}, fmt.Errorf("%s: %w", locale.T("provAgyLoginNotDetected"), err)
		}
		return Account{}, fmt.Errorf("probe terminal login account %s: %w", id, err)
	}
	if strings.TrimSpace(res.Email) == "" {
		return Account{}, errors.New("no email found for terminal login account")
	}

	return m.adoptTerminalLoginLocked(id, res)
}

func (m *Manager) adoptTerminalLoginLocked(id string, res quota.Result) (Account, error) {
	email := strings.TrimSpace(res.Email)
	name := strings.TrimSpace(res.Name)

	var quotaAccountID string
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if quotaAccountID != "" {
			m.notifyQuotaChange(quotaAccountID)
		}
	}()

	// 检查是否已有相同 email 的账号
	for i, acc := range m.index.Accounts {
		if acc.ID != SystemAccountID && acc.Email != "" && strings.EqualFold(acc.Email, email) {
			existingID := acc.ID
			if err := m.copyTerminalCredentials(id, existingID); err != nil {
				return Account{}, fmt.Errorf("copy credentials to existing account %s: %w", existingID, err)
			}

			// 清理临时目录。仅当临时 id 与既有账号不同时才删除，避免重复采纳同一
			// 临时账号（existingID == id）时把已生效账号自己的隔离目录删掉。
			if existingID != id {
				_ = os.RemoveAll(m.accountDir(id))
			}

			m.index.Accounts[i].Status = StatusActive
			m.index.Accounts[i].StatusReason = ""
			if name != "" && m.index.Accounts[i].Name == "" {
				m.index.Accounts[i].Name = name
			}
			m.applyQuotaResultLocked(i, res)
			quotaAccountID = existingID
			if err := m.saveIndexLocked(); err != nil {
				return Account{}, err
			}
			return cloneAccount(m.index.Accounts[i]), nil
		}
	}

	// id 已被其他账号占用（例如误传 system 或既有账号 id）时拒绝，避免索引出现重复 id。
	if _, exists := m.findAccountLocked(id); exists {
		return Account{}, fmt.Errorf("account id %s already exists", id)
	}

	// 转换为正式账号条目
	devProfile := generateDeviceProfile()
	newAcc := Account{
		ID:            id,
		Email:         email,
		Name:          name,
		Label:         "",
		Status:        StatusActive,
		StatusReason:  "",
		On:            true,
		Order:         len(m.index.Accounts),
		Weight:        100,
		ProjectID:     "",
		Tier:          "",
		DeviceProfile: devProfile,
		Quota:         make(map[string]QuotaGroup),
		QuotaReadAt:   "",
		QuotaStale:    false,
		AddedAt:       m.opts.Now().UTC().Format(time.RFC3339),
	}

	m.index.Accounts = append(m.index.Accounts, newAcc)
	idx := len(m.index.Accounts) - 1
	m.applyQuotaResultLocked(idx, res)
	quotaAccountID = id
	if err := m.saveIndexLocked(); err != nil {
		return Account{}, err
	}

	return cloneAccount(m.index.Accounts[idx]), nil
}

func (m *Manager) copyTerminalCredentials(srcID, dstID string) error {
	srcKeychain := filepath.Join(m.accountHomeDir(srcID), "Library", "Keychains", "account.keychain-db")
	dstKeychain := filepath.Join(m.accountHomeDir(dstID), "Library", "Keychains", "account.keychain-db")
	dstLoginLink := filepath.Join(filepath.Dir(dstKeychain), "login.keychain-db")

	hasKeychain := false
	keychainData, err := os.ReadFile(srcKeychain)
	if err == nil {
		hasKeychain = true
		if srcID != dstID {
			if err := os.MkdirAll(filepath.Dir(dstKeychain), dirPerm0700); err != nil {
				return fmt.Errorf("create keychain dir: %w", err)
			}
			if err := fsutil.WriteFileAtomic(dstKeychain, keychainData, filePerm0600); err != nil {
				return fmt.Errorf("write keychain file: %w", err)
			}
		}
		if err := ensureKeychainSymlink(dstKeychain, dstLoginLink); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read terminal keychain: %w", err)
	}

	hasToken, err := m.copyTerminalTokenFile(srcID, dstID)
	if err != nil {
		return err
	}

	if !hasKeychain && !hasToken {
		return fmt.Errorf("no credentials found for terminal login account %s", srcID)
	}
	return nil
}

func ensureKeychainSymlink(targetPath, linkPath string) error {
	base := filepath.Base(targetPath)
	if target, err := os.Readlink(linkPath); err == nil && target == base {
		return nil
	}
	if _, err := os.Lstat(linkPath); err == nil {
		if rerr := os.Remove(linkPath); rerr != nil {
			return fmt.Errorf("remove existing keychain symlink: %w", rerr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("lstat keychain symlink: %w", err)
	}
	if err := os.Symlink(base, linkPath); err != nil {
		return fmt.Errorf("symlink keychain: %w", err)
	}
	return nil
}

func (m *Manager) copyTerminalTokenFile(srcID, dstID string) (bool, error) {
	if srcID == dstID {
		var hasToken bool
		err := m.withTokenLock(srcID, func(tokenPath string) error {
			_, statErr := os.Stat(tokenPath)
			if statErr == nil {
				hasToken = true
				return nil
			}
			if errors.Is(statErr, os.ErrNotExist) {
				return nil
			}
			return statErr
		})
		return hasToken, err
	}

	var tokenData []byte
	var hasToken bool
	if err := m.withTokenLock(srcID, func(tokenPath string) error {
		data, readErr := os.ReadFile(tokenPath)
		if errors.Is(readErr, os.ErrNotExist) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		tokenData = data
		hasToken = true
		return nil
	}); err != nil {
		return false, fmt.Errorf("read terminal token: %w", err)
	}
	if !hasToken {
		return false, nil
	}

	if err := m.withTokenLock(dstID, func(tokenPath string) error {
		if err := os.MkdirAll(filepath.Dir(tokenPath), dirPerm0700); err != nil {
			return err
		}
		return fsutil.WriteFileAtomic(tokenPath, tokenData, filePerm0600)
	}); err != nil {
		return false, fmt.Errorf("write token file: %w", err)
	}
	return true, nil
}
