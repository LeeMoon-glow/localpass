package uiwatchdog

import "testing"

// 连续多次超时才判定卡死：单次探测失败可能只是瞬时繁忙，不能直接重启应用。
func TestUIHangDetector(t *testing.T) {
	d := &hangDetector{threshold: 2}

	if d.observe(true) {
		t.Fatal("正常探测不应判定卡死")
	}
	if d.observe(false) {
		t.Fatal("第一次超时不应判定卡死")
	}
	if !d.observe(false) {
		t.Fatal("连续两次超时应判定卡死")
	}
}

// 中间恢复健康要清零，否则几次偶发繁忙会累加成误杀。
func TestUIHangDetectorResetsOnHealthy(t *testing.T) {
	d := &hangDetector{threshold: 3}
	d.observe(false)
	d.observe(false)
	if d.observe(true) {
		t.Fatal("恢复健康时不应判定卡死")
	}
	if d.observe(false) {
		t.Fatal("计数应已清零，单次超时不该判定卡死")
	}
	if d.misses != 1 {
		t.Fatalf("计数应从 1 重新开始，实际 %d", d.misses)
	}
}
