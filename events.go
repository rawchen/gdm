package main

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// EventBus 负责向前端推送事件
type EventBus struct {
	ctx context.Context
}

// NewEventBus 创建事件总线
func NewEventBus() *EventBus {
	return &EventBus{}
}

// SetContext 绑定 Wails 上下文
func (b *EventBus) SetContext(ctx context.Context) {
	b.ctx = ctx
}

// Emit 发送事件给前端
func (b *EventBus) Emit(name string, data interface{}) {
	if b == nil || b.ctx == nil {
		return
	}
	runtime.EventsEmit(b.ctx, name, data)
}
