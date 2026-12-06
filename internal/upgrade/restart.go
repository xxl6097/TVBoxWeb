package upgrade

import "context"

// Restarter 重启服务的实现，由调用方注入（见 tvbox.WithRestarter）。
//
// 怎么重启完全取决于部署方式：原地重执行、发信号交给 supervisor、
// 通知编排器重启容器都可以。库只负责把请求转交给它，不替部署方做决定。
type Restarter interface {
	Restart(ctx context.Context) error
}

// RestarterFunc 让普通函数满足 Restarter，与 go-fs 的 gofs.RestarterFunc 一致。
type RestarterFunc func(ctx context.Context) error

// Restart 实现 Restarter。
func (f RestarterFunc) Restart(ctx context.Context) error { return f(ctx) }
