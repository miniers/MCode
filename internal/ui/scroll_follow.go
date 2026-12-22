package mcodeui

// JumpToLatestThreshold 是显示「跳到最新」按钮的离底阈值。
const JumpToLatestThreshold float32 = 120

// shouldShowJumpToLatest 判定是否显示「跳到最新」按钮。
// 距离不可得（小于 0）时保留按 atEnd 判断的退路。
func shouldShowJumpToLatest(atEnd bool, distanceFromBottom float32) bool {
	if atEnd {
		return false
	}
	if distanceFromBottom < 0 {
		return true
	}
	return distanceFromBottom > JumpToLatestThreshold
}
