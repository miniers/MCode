package accounts

import (
	"time"

	"mcode/internal/providers/multiaccount"
)

// 账号状态常量
const (
	StatusActive    = "active"
	StatusDisabled  = "disabled"
	StatusInvalid   = "invalid"
	StatusForbidden = "forbidden"

	SystemAccountID = "system"
)

// 账号额度刷新状态。
const (
	QuotaRefreshIdle    = ""
	QuotaRefreshWaiting = "waiting"
	QuotaRefreshRunning = "running"
	QuotaRefreshFailed  = "failed"
)

// Index 对应 <dataDir>/agy-accounts.json 的全局元数据索引结构。
type Index struct {
	Version          int       `json:"version"`
	DefaultAccountID string    `json:"defaultAccountId"`
	Accounts         []Account `json:"accounts"`
}

// Account 对应单一账号实体元数据。
type Account struct {
	ID            string                `json:"id"`
	Email         string                `json:"email"`
	Name          string                `json:"name"`
	Label         string                `json:"label"`
	Status        string                `json:"status"`
	StatusReason  string                `json:"statusReason"`
	On            bool                  `json:"on"`
	Order         int                   `json:"order"`
	Weight        int                   `json:"weight"`
	ProjectID     string                `json:"projectId"`
	Tier          string                `json:"tier"`
	DeviceProfile DeviceProfile         `json:"deviceProfile"`
	Quota         map[string]QuotaGroup `json:"quota"`
	QuotaReadAt   string                `json:"quotaReadAt"`
	QuotaStale    bool                  `json:"quotaStale"`
	QuotaRefresh  string                `json:"-"`
	AddedAt       string                `json:"addedAt"`
	LastUsedAt    string                `json:"lastUsedAt,omitempty"`
	CoolingUntil  time.Time             `json:"-"`
}

// QuotaGroup 存储某一模型分组的额度快照。
type QuotaGroup struct {
	UsedPercent float64 `json:"usedPercent"`
	ResetAt     string  `json:"resetAt"`
}

// DeviceProfile 按照规划 §6.1 定义的设备指纹模型。
type DeviceProfile struct {
	MachineId        string `json:"machineId"`
	MacMachineId     string `json:"macMachineId"`
	DevDeviceId      string `json:"devDeviceId"`
	SqmId            string `json:"sqmId"`
	ServiceMachineId string `json:"serviceMachineId"`
}

// OAuthTokenFile 对应隔离目录下的 antigravity-oauth-token 文件结构。
type OAuthTokenFile struct {
	AuthMethod string         `json:"auth_method"`
	IDToken    string         `json:"id_token,omitempty"`
	Token      OAuthTokenData `json:"token"`
}

// OAuthTokenData 对应 token 凭证细节。
type OAuthTokenData struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry"`
}

// UpdatePatch 用于更新账号配置的补丁结构体。
type UpdatePatch struct {
	Label  *string `json:"label,omitempty"`
	On     *bool   `json:"on,omitempty"`
	Order  *int    `json:"order,omitempty"`
	Weight *int    `json:"weight,omitempty"`
}

// RoutingStore 对应 <dataDir>/agy-routing.json 的持久化结构。
type RoutingStore struct {
	multiaccount.Config
	Accounts map[string]AccountRoutingOverride `json:"accounts,omitempty"`
}

// AccountRoutingOverride 单个账号在路由配置中的覆盖参数。
type AccountRoutingOverride struct {
	On     *bool `json:"on,omitempty"`
	Order  *int  `json:"order,omitempty"`
	Weight *int  `json:"weight,omitempty"`
}
