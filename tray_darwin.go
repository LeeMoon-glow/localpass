//go:build darwin

package main

/*
#include <dispatch/dispatch.h>

// 由 Go 侧 //export 提供
extern void localpassTrayStart(void);

// AppKit 的 NSStatusItem 只能在主线程创建。Wails 的 OnStartup 跑在 goroutine 里，
// 所以这里把调用丢回主队列；dispatch_async 不阻塞调用方。
static void localpassRunOnMainQueue(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		localpassTrayStart();
	});
}
*/
import "C"

// export 的函数不能有返回值，且必须定义在使用了 cgo 的文件里。
//
//export localpassTrayStart
func localpassTrayStart() {
	if pendingTrayStart != nil {
		pendingTrayStart()
	}
}

var pendingTrayStart func()

// runOnMainThread 把 fn 投递到 macOS 主队列执行。
func runOnMainThread(fn func()) {
	pendingTrayStart = fn
	C.localpassRunOnMainQueue()
}
