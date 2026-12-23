package chat

import (
	"context"
	"time"
)

// cancelPollInterval 是跨实例取消的发现延迟上限。
//
// 取 300ms：比一次 delta 刷库（400ms）更密，用户感知上仍是「立刻停止」，
// 又不会给数据库造成明显压力（每 run 每秒约 3 次点查）。
const cancelPollInterval = 300 * time.Millisecond

// watchCancel 轮询数据库，发现别的实例写入的取消意图后取消本机 run。
// 返回的函数用于结束监听（run 正常结束时调用，避免 goroutine 泄漏）。
func (s *Service) watchCancel(ctx context.Context, runID string, cancel context.CancelFunc) func() {
	if s.store == nil {
		return func() {}
	}

	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(cancelPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				requested, err := s.store.CancelRequested(ctx, runID)
				if err != nil {
					// run 行不存在或数据库抖动：不因此中断生成，下一轮再试。
					continue
				}
				if requested {
					cancel()
					return
				}
			}
		}
	}()

	var once bool
	return func() {
		if once {
			return
		}
		once = true
		close(done)
	}
}

// runStatusFor 把消息终态映射成 run 终态，供运维排查「这次 run 怎么结束的」。
func runStatusFor(messageStatus string) string {
	switch messageStatus {
	case "completed":
		return RunCompleted
	case "cancelled":
		return RunCancelled
	default:
		return RunFailed
	}
}
