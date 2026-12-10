package core

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// cloneHeader 深拷贝头部：MergeSlots 测试需要两份独立的槽集合
// （直接共用指针的话，改一方的槽另一方也变了，测不出合并行为）。
func cloneHeader(h *EnvelopeHeader) *EnvelopeHeader {
	raw, _ := json.Marshal(h)
	var out EnvelopeHeader
	_ = json.Unmarshal(raw, &out)
	return &out
}

func mustNewKey(t *testing.T, pw string) *VaultKey {
	t.Helper()
	k, err := NewVaultKey(pw)
	if err != nil {
		t.Fatalf("创建密钥失败: %v", err)
	}
	return k
}

func mustSeal(t *testing.T, k *VaultKey, pt string) []byte {
	t.Helper()
	blob, err := k.Seal([]byte(pt))
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	return blob
}

// 新库必须是 hv=2、带 vid、只有一个密码槽，且能原样解回来。
func TestVaultKeyRoundTrip(t *testing.T) {
	k := mustNewKey(t, "master-1")
	blob := mustSeal(t, k, `{"items":[]}`)

	hdr, _, err := PeekEnvelopeHeader(blob)
	if err != nil {
		t.Fatalf("解析头失败: %v", err)
	}
	if hdr.HeaderVersion != EnvelopeHeaderVersionV2 {
		t.Fatalf("应为 hv=2，实际 %d", hdr.HeaderVersion)
	}
	if hdr.VaultID == "" {
		t.Fatal("缺少 vid：多端无法判断是否同一份库")
	}
	if len(hdr.Slots) != 1 || hdr.Slots[0].Type != SlotPassword {
		t.Fatalf("槽位不对: %+v", hdr.Slots)
	}
	if hdr.Salt != "" || hdr.KDF != "" {
		t.Fatal("v2 顶层不应再写 salt/kdf")
	}

	got, err := OpenVaultKey(blob, "master-1")
	if err != nil {
		t.Fatalf("解不开: %v", err)
	}
	pt, err := got.Unseal(blob)
	if err != nil {
		t.Fatalf("解正文失败: %v", err)
	}
	if string(pt) != `{"items":[]}` {
		t.Fatalf("正文不一致: %s", pt)
	}
	if got.VaultID() != hdr.VaultID {
		t.Fatal("vid 应保持一致")
	}

	if _, err := OpenVaultKey(blob, "wrong"); err == nil {
		t.Fatal("错误密码不应解开")
	}
}

// 改主密码只换密码槽：DEK 不变、恢复码继续可用、正文无需重写。
func TestVaultKeyChangePasswordKeepsDEK(t *testing.T) {
	k := mustNewKey(t, "old-pass")
	code, err := k.AddRecovery()
	if err != nil {
		t.Fatalf("生成恢复码失败: %v", err)
	}
	before := append([]byte(nil), k.DEK...)

	if err := k.ChangePassword("new-pass"); err != nil {
		t.Fatalf("改密失败: %v", err)
	}
	if !bytes.Equal(before, k.DEK) {
		t.Fatal("改密不应更换 DEK（否则正文要全量重写）")
	}
	blob2 := mustSeal(t, k, "payload")

	if _, err := OpenVaultKey(blob2, "old-pass"); err == nil {
		t.Fatal("旧密码应失效")
	}
	got, err := OpenVaultKey(blob2, "new-pass")
	if err != nil {
		t.Fatalf("新密码应可解锁: %v", err)
	}
	if !bytes.Equal(got.DEK, before) {
		t.Fatal("DEK 改变了")
	}
	// 恢复槽不受改密影响
	if _, matched, err := OpenVaultKeyWithSecret(blob2, code); err != nil || matched != SlotRecovery {
		t.Fatalf("改密后恢复码应仍可用: matched=%s err=%v", matched, err)
	}
}

// 恢复码：格式、规范化、错误码拒绝、能解出同样的 DEK。
func TestVaultKeyRecoveryCode(t *testing.T) {
	k := mustNewKey(t, "master-2")
	code, err := k.AddRecovery()
	if err != nil {
		t.Fatalf("生成恢复码失败: %v", err)
	}
	if strings.Count(code, "-") != 7 || len(NormalizeRecoveryCode(code)) != 32 {
		t.Fatalf("恢复码格式不对: %s", code)
	}
	blob := mustSeal(t, k, "secret-body")

	for _, variant := range []string{code, strings.ToLower(code), " " + code + " ", strings.ReplaceAll(code, "-", "")} {
		got, matched, err := OpenVaultKeyWithSecret(blob, variant)
		if err != nil {
			t.Fatalf("变体 %q 应可解锁: %v", variant, err)
		}
		if matched != SlotRecovery {
			t.Fatalf("应命中恢复槽，实际 %s", matched)
		}
		if !bytes.Equal(got.DEK, k.DEK) {
			t.Fatal("恢复出的 DEK 不一致")
		}
	}

	if _, _, err := OpenVaultKeyWithSecret(blob, "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"); err == nil {
		t.Fatal("错误恢复码不应解开")
	}
}

// 移除恢复码后不应再有可用恢复槽（保留一个空槽墓碑，供多端传播删除）。
func TestVaultKeyRemoveRecovery(t *testing.T) {
	k := mustNewKey(t, "master-3")
	if _, err := k.AddRecovery(); err != nil {
		t.Fatalf("生成恢复码失败: %v", err)
	}
	if !k.HasRecovery() {
		t.Fatal("应存在恢复槽")
	}
	if err := k.RemoveRecovery(); err != nil {
		t.Fatalf("移除失败: %v", err)
	}
	if k.HasRecovery() {
		t.Fatal("恢复槽应已移除")
	}
	if tomb := k.Header.findSlot(SlotRecovery); tomb == nil || tomb.Wrapped != "" {
		t.Fatalf("应留下空槽墓碑: %+v", k.Header.Slots)
	}
	if k.Header.activeSlot(SlotPassword) == nil {
		t.Fatal("主密码槽不应被移除")
	}
}

// 移除恢复码后，另一台还持有旧恢复槽的设备同步过来，不能把它复活。
func TestVaultKeyRemoveRecoverySurvivesMerge(t *testing.T) {
	local := mustNewKey(t, "master-4")
	code, err := local.AddRecovery()
	if err != nil {
		t.Fatalf("生成恢复码失败: %v", err)
	}
	// 另一台设备此时拿到的头部：还带着可用的恢复槽
	remote := &EnvelopeHeader{
		HeaderVersion: local.Header.HeaderVersion,
		Schema:        local.Header.Schema,
		VaultID:       local.Header.VaultID,
		Slots:         append([]KeySlot(nil), local.Header.Slots...),
	}

	if err := local.RemoveRecovery(); err != nil {
		t.Fatalf("移除失败: %v", err)
	}
	if local.MergeSlots(remote) {
		t.Error("远端旧槽更旧，不应被采纳")
	}
	if local.HasRecovery() {
		t.Fatal("同步后恢复码不应复活")
	}
	blob := mustSeal(t, local, `{"items":[],"schemaVersion":2}`)
	if _, _, err := OpenVaultKeyWithSecret(blob, code); err == nil {
		t.Fatal("已移除的恢复码不应还能解锁")
	}
}

// v1 文件（hv=1）按旧盐派生后应可打开，并能在不重写正文的前提下升级到 v2。
func TestVaultKeyUpgradeFromV1(t *testing.T) {
	salt, _ := GenerateSalt()
	oldKey := DeriveKey("legacy-pass", salt)
	blob, err := EncodeEnvelope(oldKey, salt, CurrentSchema, []byte(`{"items":[],"schemaVersion":2}`))
	if err != nil {
		t.Fatalf("构造 v1 文件失败: %v", err)
	}

	k, err := OpenVaultKey(blob, "legacy-pass")
	if err != nil {
		t.Fatalf("v1 解锁失败: %v", err)
	}
	if k.IsV2() {
		t.Fatal("v1 文件不应被当成 v2")
	}
	if !bytes.Equal(k.DEK, oldKey) {
		t.Fatal("v1 的 DEK 应等于密码派生密钥（保证正文不用重写）")
	}

	if err := k.Upgrade("legacy-pass"); err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	if !k.IsV2() || k.VaultID() == "" {
		t.Fatal("升级后应具备 vid 与密钥槽")
	}
	blob2 := mustSeal(t, k, `{"items":[],"schemaVersion":2}`)
	if _, err := OpenVaultKey(blob2, "legacy-pass"); err != nil {
		t.Fatalf("升级后的文件应可用同一密码打开: %v", err)
	}
	if _, err := OpenVaultKey(blob2, "another"); err == nil {
		t.Fatal("错误密码不应解开升级后的文件")
	}
}

// 无信封的老文件（raw nonce+ct）仍要能打开，并能升级。
func TestVaultKeyUpgradeFromLegacyRaw(t *testing.T) {
	key := DeriveKey("ancient", LegacySalt)
	raw, err := Encrypt(key, []byte(`{"items":[]}`))
	if err != nil {
		t.Fatalf("构造 legacy 失败: %v", err)
	}
	k, err := OpenVaultKey(raw, "ancient")
	if err != nil {
		t.Fatalf("legacy 解锁失败: %v", err)
	}
	if k.IsV2() {
		t.Fatal("legacy 不应被当成 v2")
	}
	if pt, err := k.Unseal(raw); err != nil || string(pt) != `{"items":[]}` {
		t.Fatalf("正文解错: %s / %v", pt, err)
	}
	if err := k.Upgrade("ancient"); err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	if _, err := OpenVaultKey(mustSeal(t, k, "x"), "ancient"); err != nil {
		t.Fatalf("升级后应可解锁: %v", err)
	}
}

// 两份各自新建的库是不同加密域：vid 不同、DEK 不同，互相解不开。
// 这正是「新设备自己建了库」的场景，需要靠密码/恢复码跨库接入。
func TestVaultKeySeparateVaultsAreIndependent(t *testing.T) {
	a := mustNewKey(t, "same-pass")
	b := mustNewKey(t, "same-pass")
	if a.VaultID() == b.VaultID() {
		t.Fatal("vid 应不同")
	}
	if bytes.Equal(a.DEK, b.DEK) {
		t.Fatal("同密码不同库的 DEK 应不同")
	}
	if _, err := b.Unseal(mustSeal(t, a, "from-a")); err == nil {
		t.Fatal("B 不应能解 A 的正文")
	}
	// 同样的主密码可以解开对方的文件（因为盐在文件头/密钥槽里）
	if _, err := OpenVaultKey(mustSeal(t, a, "from-a"), "same-pass"); err != nil {
		t.Fatalf("同密码应能打开对方文件: %v", err)
	}
}

// 密钥槽合并：只在对方更新时才采纳，否则会把自己的改密结果覆盖掉。
func TestVaultKeyMergeSlots(t *testing.T) {
	a := mustNewKey(t, "pass-a")
	blob := mustSeal(t, a, "body")

	// 对方把同一个库改了密码（DEK 不变，密码槽换新）
	time.Sleep(3 * time.Millisecond) // 槽位按毫秒比较，拉开时间避免同刻
	b := &VaultKey{DEK: a.DEK, Header: cloneHeader(a.Header)}
	if err := b.ChangePassword("pass-b"); err != nil {
		t.Fatalf("改密失败: %v", err)
	}
	if !a.MergeSlots(b.Header) {
		t.Fatal("应采纳更晚的密码槽")
	}
	if _, err := OpenVaultKey(mustSeal(t, a, "body"), "pass-b"); err != nil {
		t.Fatalf("合并后应能用新密码打开: %v", err)
	}
	if _, err := OpenVaultKey(blob, "pass-b"); err == nil {
		t.Log("（旧 blob 里仍是旧槽，符合预期）")
	}
	if a.MergeSlots(b.Header) {
		t.Fatal("同版本槽不应重复采纳")
	}

	// 更旧的槽不能覆盖更新的
	older := cloneHeader(a.Header)
	for i := range older.Slots {
		older.Slots[i].Ts = 1
	}
	if a.MergeSlots(older) {
		t.Fatal("更旧的槽不应被采纳")
	}

	// 恢复码可以跨设备传播
	time.Sleep(3 * time.Millisecond)
	c := &VaultKey{DEK: a.DEK, Header: cloneHeader(a.Header)}
	code, err := c.AddRecovery()
	if err != nil {
		t.Fatalf("生成恢复码失败: %v", err)
	}
	if !a.MergeSlots(c.Header) {
		t.Fatal("应采纳新增的恢复槽")
	}
	if !a.HasRecovery() {
		t.Fatal("合并后应具备恢复码能力")
	}
	if _, matched, err := OpenVaultKeyWithSecret(mustSeal(t, a, "x"), code); err != nil || matched != SlotRecovery {
		t.Fatalf("合并后恢复码应可用: %s %v", matched, err)
	}

	// v1 远端没有槽，不应影响本地
	if a.MergeSlots(&EnvelopeHeader{HeaderVersion: EnvelopeHeaderVersion}) {
		t.Fatal("v1 头部不应触发槽合并")
	}
}
