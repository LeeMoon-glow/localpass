//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// launchInstaller 在 Windows 上通过 ShellExecuteW 直接把安装包交给系统默认处理程序。
//
// 刻意不用 `cmd /c start "" <path>`：cmd.exe 会解析 & | ^ % ( ) 等元字符，
// 若资产名被上游污染，路径里的元字符就会变成命令注入。ShellExecuteW 接收的是
// UTF-16 路径字符串本身，不经过任何 shell 解析。
func launchInstaller(path string) {
	op, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	file, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	shell32 := syscall.NewLazyDLL("shell32.dll")
	proc := shell32.NewProc("ShellExecuteW")
	// HWND(0), "open", path, lpParameters(nil), lpDirectory(nil), SW_SHOWNORMAL(1)
	ret, _, _ := proc.Call(0, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
	if int(ret) <= 32 { // ShellExecuteW 约定：<=32 为错误码
		return
	}
}
