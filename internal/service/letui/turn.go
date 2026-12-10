package letui

import (
	"context"
	"sync"
	"time"
)

const turnWait = 3 * time.Minute

// HoldTurn 把第二段回复按住，直到第一段已经发出或落库。
// release 可重复调用。wait 最多阻塞 turnWait。
func HoldTurn() (wait func(context.Context), release func()) {
	ch := make(chan struct{})
	var once sync.Once
	wait = func(ctx context.Context) {
		if ctx == nil {
			ctx = context.Background()
		}
		timer := time.NewTimer(turnWait)
		defer timer.Stop()
		select {
		case <-ch:
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	release = func() { once.Do(func() { close(ch) }) }
	return wait, release
}

// BindTurn 给尚未绑定等待的请求加上 HoldTurn。已有 Wait 的请求保持调用方自己释放。
func BindTurn(req *Request) *Request {
	if req == nil || req.Wait != nil {
		return req
	}
	wait, release := HoldTurn()
	req.Wait = wait
	req.release = release
	req.owned = true
	return req
}

// ReleaseOwned 放行由 BindTurn 按住的第二段。调用方自己 HoldTurn 的请求不受影响。
func (r *Request) ReleaseOwned() {
	if r == nil || !r.owned || r.release == nil {
		return
	}
	r.release()
}

// ConsoleUnbound 控制台会话没有钉钉群充值配置时的请求。
func ConsoleUnbound(provider, model string, deliver func(context.Context, string) error) *Request {
	return &Request{
		Endpoint: Endpoint{UnconfiguredText: ConsoleUnboundText},
		Provider: provider,
		Model:    model,
		Deliver:  deliver,
	}
}
