//go:build !windows && !darwin

package main

import (
	"log"
	"sync"
)

var notifyDegradedOnce sync.Once

// sendNativeNotification 其他平台（Linux 等）暂无原生 toast 实现：
// 降级为仅应用内提醒（铃铛 notices + 桌宠气泡 + proactive:message
// 事件仍正常投递），日志明示一次，避免静默丢通知。
func sendNativeNotification(title, body string) error {
	notifyDegradedOnce.Do(func() {
		log.Printf("当前平台无原生通知实现，降级为应用内提醒（铃铛/桌宠）")
	})
	log.Printf("通知（降级展示）: %s — %s", title, body)
	return nil
}
