package wire

// ThreadsAutoRetryCancelParams 对应 threads.autoRetry.cancel 的请求参数。
type ThreadsAutoRetryCancelParams struct {
	ThreadID  string `json:"threadID"`
	MessageID string `json:"messageID"`
}

// ThreadsAutoRetryCancelResult 对应 threads.autoRetry.cancel 的成功结果。
type ThreadsAutoRetryCancelResult struct {
	OK bool `json:"ok"`
}
