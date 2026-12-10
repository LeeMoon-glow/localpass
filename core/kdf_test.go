package core

import (
	"bytes"
	"testing"
	"time"
)

// 参数名要能原样写进文件头再解析回来，且两套参数名与常量一致。
func TestKDFParamsStringRoundTrip(t *testing.T) {
	cases := []KDFParams{LegacyKDFParams, CurrentKDFParams}
	for _, p := range cases {
		name := p.String()
		got, ok := ParseKDFParams(name)
		if !ok {
			t.Fatalf("%q 解析失败", name)
		}
		if got != p {
			t.Fatalf("%q 解析结果不一致: %+v != %+v", name, got, p)
		}
	}
	if LegacyKDFParams.String() != LegacyKDFName {
		t.Fatalf("LegacyKDFParams.String()=%q，与常量 %q 不一致", LegacyKDFParams.String(), LegacyKDFName)
	}
	if CurrentKDFParams.String() != KDFName {
		t.Fatalf("CurrentKDFParams.String()=%q，与常量 %q 不一致", CurrentKDFParams.String(), KDFName)
	}
}

func TestParseKDFParamsRejectsGarbage(t *testing.T) {
	for _, s := range []string{"", "argon2", "argon2id-1-64M", "argon2id-x-64M-4", "argon2id-1-64M-0", "pbkdf2-1-64M-4"} {
		if p, ok := ParseKDFParams(s); ok {
			t.Fatalf("%q 不应解析成功，却得到 %+v", s, p)
		}
	}
}

// 关键兼容性：2.0.4 写下的槽（t=1、64 MiB）必须还能用主密码打开，
// 而且 KDF 状态要报「未升级」，以便上层触发就地升级。
func TestOldParamsSlotStillOpens(t *testing.T) {
	k := mustNewKey(t, "old-params-pw")
	old, err := buildSlotWith(LegacyKDFParams, SlotPassword, "old-params-pw", k.DEK)
	if err != nil {
		t.Fatalf("构造旧参数槽失败: %v", err)
	}
	k.Header.Slots = []KeySlot{old}

	blob := mustSeal(t, k, `{"items":[],"schemaVersion":2}`)

	opened, err := OpenVaultKey(blob, "old-params-pw")
	if err != nil {
		t.Fatalf("旧参数的库打不开: %v", err)
	}
	if !bytes.Equal(opened.DEK, k.DEK) {
		t.Fatal("解出的 DEK 不一致")
	}
	if opened.KDFUpToDate() {
		t.Fatal("旧参数槽不应被判定为已升级")
	}
}

// 槽里没有 kdf 字段（更早的实现）时，必须按旧参数回退，否则老库直接打不开。
func TestSlotWithoutKDFNameFallsBackToLegacy(t *testing.T) {
	k := mustNewKey(t, "no-kdf-field")
	old, err := buildSlotWith(LegacyKDFParams, SlotPassword, "no-kdf-field", k.DEK)
	if err != nil {
		t.Fatalf("构造槽失败: %v", err)
	}
	old.KDF = "" // 模拟没有这个字段的文件
	k.Header.Slots = []KeySlot{old}

	blob := mustSeal(t, k, `{"items":[],"schemaVersion":2}`)
	if _, err := OpenVaultKey(blob, "no-kdf-field"); err != nil {
		t.Fatalf("缺 kdf 字段时应按旧参数解开，实际: %v", err)
	}
}

// 新库必须用当前参数；升级后同一把 DEK 保持不变、密码仍可用，
// 而「只会按旧参数派生」的旧客户端会解不开（这是有意的兼容性代价）。
func TestRefreshPasswordSlotUpgradesParams(t *testing.T) {
	k := mustNewKey(t, "upgrade-pw")
	oldSlot, err := buildSlotWith(LegacyKDFParams, SlotPassword, "upgrade-pw", k.DEK)
	if err != nil {
		t.Fatalf("构造旧槽失败: %v", err)
	}
	k.Header.Slots = []KeySlot{oldSlot}

	if err := k.RefreshPasswordSlot("wrong-password"); err == nil {
		t.Fatal("密码不对时不应升级")
	}
	if err := k.RefreshPasswordSlot("upgrade-pw"); err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	if !k.KDFUpToDate() {
		t.Fatal("升级后应判定为最新参数")
	}
	blob := mustSeal(t, k, `{"items":[],"schemaVersion":2}`)
	opened, err := OpenVaultKey(blob, "upgrade-pw")
	if err != nil {
		t.Fatalf("升级后应能用同一主密码打开: %v", err)
	}
	if !bytes.Equal(opened.DEK, k.DEK) {
		t.Fatal("升级不应改变 DEK（否则其它设备的密钥槽全部失效）")
	}

	// 旧客户端的行为：固定按旧参数派生，应当解不开新槽
	newSlot := opened.Header.activeSlot(SlotPassword)
	salt, err := slotSalt(*newSlot)
	if err != nil {
		t.Fatalf("取盐失败: %v", err)
	}
	if _, err := unwrapDEK(DeriveKeyWith("upgrade-pw", salt, LegacyKDFParams), newSlot.Wrapped); err == nil {
		t.Fatal("旧参数不应能解开新槽")
	}
}

// 全新库默认就是当前参数。
func TestNewVaultKeyUsesCurrentParams(t *testing.T) {
	k := mustNewKey(t, "fresh-pw")
	slot := k.Header.activeSlot(SlotPassword)
	if slot == nil {
		t.Fatal("缺少密码槽")
	}
	if slot.KDF != KDFName {
		t.Fatalf("新库槽参数应为 %q，实际 %q", KDFName, slot.KDF)
	}
	if !k.KDFUpToDate() {
		t.Fatal("新库应判定为最新参数")
	}
}

// 远端槽用了本版本不认识的 KDF 时，不能采纳 —— 采纳了也解不开，会把自己锁死。
func TestMergeSlotsIgnoresUnknownKDF(t *testing.T) {
	local := mustNewKey(t, "local-pw")
	remote := &EnvelopeHeader{
		HeaderVersion: local.Header.HeaderVersion,
		Schema:        local.Header.Schema,
		VaultID:       local.Header.VaultID,
		Slots: []KeySlot{{
			Type:    SlotPassword,
			KDF:     "scrypt-1-64M-4",
			Salt:    "AAAAAAAAAAAAAAAAAAAAAA==",
			Wrapped: "AAAA",
			Ts:      time.Now().Add(time.Hour).UnixMilli(),
		}},
	}
	if local.MergeSlots(remote) {
		t.Fatal("不认识的 KDF 不应被采纳")
	}
	if !local.KDFUpToDate() {
		t.Fatal("本机密码槽应保持不变")
	}
	if _, err := OpenVaultKey(mustSeal(t, local, `{"items":[],"schemaVersion":2}`), "local-pw"); err != nil {
		t.Fatalf("本机仍应能用原主密码打开: %v", err)
	}
}

// 参数来自文件头、可被篡改：内存上限之外的槽不能被采纳，也不能拿去派生。
func TestAbsurdKDFParamsAreRejected(t *testing.T) {
	for _, name := range []string{"argon2id-3-16G-4", "argon2id-3-128M-99", "argon2id-0-128M-4"} {
		p, ok := ParseKDFParams(name)
		if ok && p.Sane() {
			t.Fatalf("%q 不该被判定为可用参数: %+v", name, p)
		}
	}
	if !CurrentKDFParams.Sane() || !LegacyKDFParams.Sane() {
		t.Fatal("内置的两套参数必须通过 Sane 检查")
	}

	local := mustNewKey(t, "sane-pw")
	remote := &EnvelopeHeader{
		HeaderVersion: local.Header.HeaderVersion,
		Schema:        local.Header.Schema,
		VaultID:       local.Header.VaultID,
		Slots: []KeySlot{{Type: SlotPassword, KDF: "argon2id-3-16G-4",
			Salt: "AAAAAAAAAAAAAAAAAAAAAA==", Wrapped: "AAAA",
			Ts: time.Now().Add(time.Hour).UnixMilli()}},
	}
	if local.MergeSlots(remote) {
		t.Fatal("内存超上限的槽不应被采纳")
	}
}
