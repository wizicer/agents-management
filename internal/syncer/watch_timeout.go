package syncer

import (
	"fmt"
	"time"
)

const (
	DefaultWatchTimeout    = 2 * time.Hour
	WatchTimeoutStep       = 30 * time.Minute
	WatchTimeoutWarnWindow = 30 * time.Minute
)

// watchDeadlineState 管理 am sync -w 的倒计时、30 分钟提醒与 e/d 增减状态
type watchDeadlineState struct {
	unlimited bool
	deadline  time.Time
	warned30m bool
}

func newWatchDeadlineState(now time.Time, timeout time.Duration, noTimeout bool) watchDeadlineState {
	if noTimeout {
		return watchDeadlineState{unlimited: true}
	}
	if timeout <= 0 {
		timeout = DefaultWatchTimeout
	}
	return watchDeadlineState{
		deadline: now.Add(timeout),
	}
}

func (w *watchDeadlineState) remaining(now time.Time) time.Duration {
	if w.unlimited {
		return 0
	}
	rem := w.deadline.Sub(now)
	if rem < 0 {
		return 0
	}
	return rem
}

// adjust 按 delta (+30m / -30m) 调整截止时间，返回是否已立即过期
func (w *watchDeadlineState) adjust(now time.Time, delta time.Duration) (expired bool, rem time.Duration) {
	if w.unlimited {
		return false, 0
	}
	w.deadline = w.deadline.Add(delta)
	rem = w.deadline.Sub(now)
	if rem <= 0 {
		return true, 0
	}
	if rem > WatchTimeoutWarnWindow {
		w.warned30m = false
	}
	return false, rem
}

// shouldWarn30m 判断当前是否进入 <= 30 分钟提醒窗口且尚未提醒过
func (w *watchDeadlineState) shouldWarn30m(now time.Time) (bool, time.Duration) {
	if w.unlimited || w.warned30m {
		return false, 0
	}
	rem := w.deadline.Sub(now)
	if rem > 0 && rem <= WatchTimeoutWarnWindow {
		w.warned30m = true
		return true, rem
	}
	return false, rem
}

func formatWatchDuration(d time.Duration) string {
	if d <= 0 {
		return "0m"
	}
	totalMins := int(d.Round(time.Second) / time.Minute)
	secs := int(d.Round(time.Second)/time.Second) % 60
	hours := totalMins / 60
	mins := totalMins % 60
	if hours > 0 {
		return fmt.Sprintf("%dh%02dm", hours, mins)
	}
	if totalMins > 0 {
		return fmt.Sprintf("%dm%02ds", mins, secs)
	}
	return fmt.Sprintf("%ds", secs)
}
