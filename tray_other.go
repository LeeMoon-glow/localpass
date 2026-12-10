//go:build !darwin

package main

// runOnMainThread 在非 macOS 平台上直接执行：
// Windows 的托盘实现在自己的 goroutine 里跑消息循环，
// Linux 的实现在调用方线程上导出 DBus 接口，都不要求特定线程。
func runOnMainThread(fn func()) {
	fn()
}
