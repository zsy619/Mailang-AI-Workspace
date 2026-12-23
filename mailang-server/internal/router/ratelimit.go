package router

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/app"

	"github.com/mailang/mailang-server/internal/platform/ratelimit"
)

// rateLimit 按客户端 IP 限流（F-04）。
//
// 分两档：
//   - 普通接口：120 次/分钟、突发 40
//   - 生成接口（/messages/stream 与 /messages）：40 次/分钟、突发 8
//     因为它们直接消耗供应商额度，是最贵的操作；正常对话约 10 条/分钟，留了 4 倍余量
//
// 客户端标识优先取 X-Forwarded-For 的第一跳（前面有 nginx 时 RemoteAddr 全是网关地址），
// 否则取连接对端地址。
func rateLimit(general, generation *ratelimit.Limiter) app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		key := clientKey(c)
		path := string(c.Path())

		limiter := general
		if strings.Contains(path, "/messages") {
			limiter = generation
		}

		allowed, retryAfter := limiter.Allow(key)
		if !allowed {
			seconds := int(retryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			c.Response.Header.Set("Retry-After", strconv.Itoa(seconds))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, map[string]any{
				"code":    42901,
				"message": "请求过于频繁，请稍后再试",
				"data":    nil,
			})
			return
		}
		c.Next(ctx)
	}
}

func clientKey(c *app.RequestContext) string {
	if forwarded := string(c.GetHeader("X-Forwarded-For")); forwarded != "" {
		first := forwarded
		if idx := strings.IndexByte(forwarded, ','); idx > 0 {
			first = forwarded[:idx]
		}
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	remote := string(c.RemoteAddr().String())
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return remote
}

// newLimiters 用同一组参数构造两档限流器，便于测试注入与生产一致。
//
// 阈值是按「正常使用绝不误伤」反推的，不是拍脑袋：
//   - 首页一次加载约 5 个请求；侧栏每次路由变化重拉 3 个（G-05 待优化）
//   - 快速点 8 次导航 = 5 + 24 ≈ 30 个请求，都在几秒内完成
//   - 所以普通档取突发 40 / 120 次每分钟，留足余量
//
// 限流的目标是拦住脚本刷额度（每秒几十次），不是卡正常点击。
func newLimiters() (general, generation *ratelimit.Limiter) {
	return ratelimit.New(40, 120), ratelimit.New(8, 40)
}

var _ = time.Second
