package chat

import (
	"context"
	"testing"
	"time"
)

// B-04 的核心需求：取消必须能跨实例生效。
//
// 这里模拟两个副本共享同一个数据库：
//   - 实例 A 发起 run（本地持有 cancel 函数）
//   - 实例 B 收到 /runs/:id/cancel（它的内存 map 里没有这个 run）
//
// 旧实现下实例 B 的取消完全无效；现在通过 ai_run.cancel_requested 生效。
func TestCancelWorksAcrossInstances(t *testing.T) {
	f := newFixture(t)

	store := NewGormRunStore(f.db)
	instanceA := NewService(f.convs, f.svc.bots, f.svc.configs, f.svc.ws, f.svc.reg)
	instanceA.SetRunStore(store)

	// 实例 B：同一个数据库，独立的内存 map
	instanceB := NewService(f.convs, f.svc.bots, f.svc.configs, f.svc.ws, f.svc.reg)
	instanceB.SetRunStore(store)

	runID := make(chan string, 1)
	done := make(chan error, 1)

	go func() {
		done <- instanceA.Stream(context.Background(), f.conv.ID, StreamInput{Content: "跨实例取消验证"}, func(event string, payload any) error {
			if event == "run_started" {
				if p, ok := payload.(runStartedPayload); ok {
					select {
					case runID <- p.RunID:
					default:
					}
				}
			}
			return nil
		})
	}()

	var id string
	select {
	case id = <-runID:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not start in time")
	}

	if _, found, err := instanceB.storeStatus(context.Background(), id); err != nil || !found {
		t.Fatalf("run should be visible through the shared store: found=%v err=%v", found, err)
	}

	// 让部分内容先落库，再取消
	time.Sleep(250 * time.Millisecond)

	if !instanceB.Cancel(context.Background(), id) {
		t.Fatal("instance B must be able to cancel a run started by instance A")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Stream after remote cancel: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not stop after a remote cancel")
	}

	msgs, _, err := f.convs.Messages(context.Background(), f.conv.ID, "", 20)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected user+assistant messages, got %d", len(msgs))
	}
	if status := msgs[1].Status; status != "cancelled" {
		t.Fatalf("assistant status = %q, want cancelled", status)
	}

	// run 行应回写终态，便于事后排查
	var run Run
	if err := f.db.First(&run, "id = ?", id).Error; err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.Status != RunCancelled {
		t.Fatalf("run status = %q, want %q", run.Status, RunCancelled)
	}
}

// 已结束的 run 再次取消应返回 false，避免前端把「点了两次」当成成功。
func TestCancelUnknownRunReturnsFalse(t *testing.T) {
	f := newFixture(t)
	svc := NewService(f.convs, f.svc.bots, f.svc.configs, f.svc.ws, f.svc.reg)
	svc.SetRunStore(NewGormRunStore(f.db))

	if svc.Cancel(context.Background(), "no-such-run") {
		t.Fatal("cancelling an unknown run must report false")
	}
}

// storeStatus 是测试辅助：确认 run 已落库。
func (s *Service) storeStatus(ctx context.Context, runID string) (string, bool, error) {
	if s.store == nil {
		return "", false, nil
	}
	var run Run
	if err := s.store.(*gormRunStore).db.WithContext(ctx).First(&run, "id = ?", runID).Error; err != nil {
		return "", false, err
	}
	return run.Status, true, nil
}
