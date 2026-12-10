package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func testKey() []byte { return DeriveKey("test-master-password", LegacySalt) }

func TestEnvelopeRoundtrip(t *testing.T) {
	v := NewEmptyVault()
	v.ApplyCreate(PasswordItem{Title: "GitHub", Username: "alice", Password: "p1", URL: "https://github.com"}, SourceUI, "dev1", 1000)
	salt, _ := GenerateSalt()
	key := DeriveKey("pw", salt)
	dir := t.TempDir()
	path := filepath.Join(dir, "vault.dat")
	// 这个用例验证「v1 信封」的读写兼容路径（不改用 DEK，确保旧格式仍可复现）
	if err := SaveVault(path, &VaultKey{DEK: key, Salt: salt}, v); err != nil {
		t.Fatal(err)
	}
	blob, _ := os.ReadFile(path)
	if !HasEnvelope(blob) {
		t.Fatal("新文件应带信封头")
	}
	gotSalt, err := SaltFromBlob(blob)
	if err != nil || string(gotSalt) != string(salt) {
		t.Fatalf("盐回读失败: %v", err)
	}
	loaded, err := LoadVault(path, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Items) != 1 || loaded.Items[0].Password != "p1" {
		t.Fatalf("回读数据不对: %+v", loaded.Items)
	}
	if loaded.SchemaVersion != CurrentSchema {
		t.Fatalf("schema 应为 %d, 得 %d", CurrentSchema, loaded.SchemaVersion)
	}
	// 密码错误应解密失败。
	if _, err := LoadVault(path, DeriveKey("wrong", salt)); err == nil {
		t.Fatal("错误密码应解密失败")
	}
}

func TestLegacyFileLoadsAndMigrates(t *testing.T) {
	// 手工构造 v1 裸文件（无信封头、无 schemaVersion、有 History + DeletedIDs）。
	legacy := map[string]interface{}{
		"items": []map[string]interface{}{
			{
				"id": "item-1", "title": "GitHub", "username": "Alice",
				"password": "newpass", "url": "https://github.com",
				"history":   []map[string]interface{}{{"password": "oldpass", "timestamp": int64(1700000000)}},
				"updatedAt": int64(1700000001000), "createdAt": int64(1700000000000),
			},
		},
		"deletedIds": []string{"gone-1"},
	}
	raw, _ := json.Marshal(legacy)
	blob, err := Encrypt(testKey(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if HasEnvelope(blob) {
		t.Fatal("legacy 构造不应带信封头")
	}
	v, err := LoadVaultFromData(blob, testKey())
	if err != nil {
		t.Fatal(err)
	}
	if v.SchemaVersion != CurrentSchema {
		t.Fatalf("应迁移到 v%d", CurrentSchema)
	}
	if len(v.DeletedIDs) != 0 {
		t.Fatal("DeletedIDs 应被消费清空")
	}
	it := v.FindItem("item-1")
	if it == nil {
		t.Fatal("条目丢失")
	}
	if it.IdentityKey != "password|github.com|alice" {
		t.Fatalf("身份键错误: %q", it.IdentityKey)
	}
	if len(it.Versions) == 0 {
		t.Fatal("History 应转为 Versions")
	}
	tomb := v.FindItem("gone-1")
	if tomb == nil || !tomb.IsDeleted() {
		t.Fatal("DeletedIDs 应转为墓碑行")
	}
}

func TestFutureSchemaRefused(t *testing.T) {
	salt, _ := GenerateSalt()
	key := DeriveKey("pw", salt)
	data, _ := json.Marshal(map[string]interface{}{"schemaVersion": 99, "items": []interface{}{}})
	blob, err := EncodeEnvelope(key, salt, 99, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadVaultFromData(blob, key); err == nil {
		t.Fatal("未来版本应明确报错")
	}
}

func TestPasswordTOTPHistoryAndReplay(t *testing.T) {
	v := NewEmptyVault()
	created := v.ApplyCreate(PasswordItem{
		Title: "GitHub", Username: "alice", Password: "p1",
		URL: "https://github.com", TOTPSecret: "AAA",
	}, SourceUI, "dev1", 1000)

	// 改密码 + 改 TOTP（两次独立变更）。
	next := *created
	next.Password = "p2"
	if _, err := v.ApplyUpdate(created.ID, next, SourceUI, "dev1", 2000); err != nil {
		t.Fatal(err)
	}
	cur := v.FindItem(created.ID)
	next2 := *cur
	next2.TOTPSecret = "BBB"
	if _, err := v.ApplyUpdate(created.ID, next2, SourceExtension, "dev1", 3000); err != nil {
		t.Fatal(err)
	}

	it := v.FindItem(created.ID)
	if len(it.Versions) != 3 {
		t.Fatalf("应有 3 个版本，得 %d", len(it.Versions))
	}
	if len(v.OpLog) != 3 {
		t.Fatalf("OpLog 应有 3 条，得 %d", len(v.OpLog))
	}

	// 预览 v1：密码 p1 + TOTP AAA。
	pv, err := v.PreviewVersion(created.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Password != "p1" || pv.TOTPSecret != "AAA" {
		t.Fatalf("v1 预览错误: %+v", pv)
	}

	// 模拟误操作覆盖后回放：当前改成错误值，再恢复到 v2。
	bad := *v.FindItem(created.ID)
	bad.Password = "oops"
	bad.TOTPSecret = "WRONG"
	if _, err := v.ApplyUpdate(created.ID, bad, SourceUI, "dev1", 4000); err != nil {
		t.Fatal(err)
	}
	if err := v.RestoreVersion(created.ID, 2, SourceRollback, "dev1", 5000); err != nil {
		t.Fatal(err)
	}
	fixed := v.FindItem(created.ID)
	if fixed.Password != "p2" || fixed.TOTPSecret != "AAA" {
		t.Fatalf("回放恢复错误: %+v", fixed)
	}
	if len(fixed.Versions) != 5 {
		t.Fatalf("回放应追加新版本，得 %d", len(fixed.Versions))
	}
}

func TestSoftDeleteAndRestore(t *testing.T) {
	v := NewEmptyVault()
	created := v.ApplyCreate(PasswordItem{Title: "A", Username: "u", Password: "p"}, SourceUI, "d", 1000)
	if err := v.ApplyDelete(created.ID, SourceUI, "d", 2000); err != nil {
		t.Fatal(err)
	}
	if len(v.VisibleItems()) != 0 {
		t.Fatal("删除后列表应不可见")
	}
	if len(v.DeletedItems()) != 1 {
		t.Fatal("墓碑应可列出")
	}
	// 删除后编辑应拒绝（防复活丢历史）。
	if _, err := v.ApplyUpdate(created.ID, *created, SourceUI, "d", 3000); err == nil {
		t.Fatal("已删除条目应拒绝直接编辑")
	}
	if err := v.RestoreDeleted(created.ID, SourceUI, "d", 4000); err != nil {
		t.Fatal(err)
	}
	if len(v.VisibleItems()) != 1 || v.VisibleItems()[0].Password != "p" {
		t.Fatal("恢复后数据应完整")
	}
}

func TestFieldLevelMerge(t *testing.T) {
	mk := func(password, totp string, pts, tts int64) *Vault {
		v := NewEmptyVault()
		c := v.ApplyCreate(PasswordItem{
			ID: "same", Title: "GitHub", Username: "alice",
			Password: "base", URL: "https://github.com", TOTPSecret: "base-totp",
		}, SourceUI, "d", 1000)
		n := *c
		n.Password = password
		n.TOTPSecret = totp
		it := v.FindItem("same")
		applySnapshotTo(it, snapshotOf(&n))
		it.FieldTs[FieldPassword] = pts
		it.FieldTs[FieldTOTPSecret] = tts
		it.UpdatedAt = pts
		if tts > pts {
			it.UpdatedAt = tts
		}
		return v
	}
	// A 改了密码，B 改了 TOTP → 合并后两者各取最新，互不覆盖。
	a := mk("pass-A", "base-totp", 2000, 1000)
	b := mk("base", "totp-B", 1000, 3000)
	// 让双方 VerID 不同以模拟多端独立写入。
	a.Items[0].Versions[0].VerID = "vid-a1"
	b.Items[0].Versions[0].VerID = "vid-b1"

	m := MergeVaults(a, b, "dev-test", 9000)
	it := m.FindItem("same")
	if it == nil {
		t.Fatal("合并丢失条目")
	}
	if it.Password != "pass-A" {
		t.Fatalf("密码应取 A 的新值，得 %q", it.Password)
	}
	if it.TOTPSecret != "totp-B" {
		t.Fatalf("TOTP 应取 B 的新值，得 %q", it.TOTPSecret)
	}
	if len(it.Versions) < 2 {
		t.Fatal("历史应并集保留")
	}
	// 真正的字段组合应留下合并版本 + OpMerge 痕迹。
	var mergeOps int
	for _, op := range m.OpLog {
		if op.Op == OpMerge && op.ItemID == "same" {
			mergeOps++
		}
	}
	if mergeOps != 1 {
		t.Fatalf("应恰好 1 条 OpMerge，得 %d", mergeOps)
	}
	versBefore := len(it.Versions)
	opsBefore := len(m.OpLog)
	// 重复同步必须幂等：不再产生新版本/新 Op。
	m2self := MergeVaults(m, m, "dev-test", 9100)
	if got := len(m2self.FindItem("same").Versions); got != versBefore {
		t.Fatalf("重复合并不应增长版本：%d -> %d", versBefore, got)
	}
	if got := len(m2self.OpLog); got != opsBefore {
		t.Fatalf("重复合并不应增长 OpLog：%d -> %d", opsBefore, got)
	}
}

func TestMergeTieBreakConverges(t *testing.T) {
	mk := func(password string, ts int64, vid string) *Vault {
		v := NewEmptyVault()
		c := v.ApplyCreate(PasswordItem{
			ID: "same", Title: "T", Username: "u",
			Password: "base", URL: "https://e.com",
		}, SourceUI, "d", 1000)
		n := *c
		n.Password = password
		it := v.FindItem("same")
		applySnapshotTo(it, snapshotOf(&n))
		it.FieldTs[FieldPassword] = ts
		it.UpdatedAt = ts
		it.Versions[0].VerID = vid
		return v
	}
	// 同一字段、同一毫秒、不同值：两侧合并必须收敛到同一结果。
	a := mk("pass-A", 2000, "vid-a")
	b := mk("pass-B", 2000, "vid-b")
	mab := MergeVaults(a, b, "d", 9000).FindItem("same")
	mba := MergeVaults(b, a, "d", 9000).FindItem("same")
	if mab.Password != mba.Password {
		t.Fatalf("tie-break 不对称：A+B=%q, B+A=%q", mab.Password, mba.Password)
	}
}

func TestRestoreCollision(t *testing.T) {
	v := NewEmptyVault()
	old := v.ApplyCreate(PasswordItem{
		Title: "GitHub", Username: "alice", Password: "old",
		URL: "https://github.com",
	}, SourceUI, "d", 1000)
	if err := v.ApplyDelete(old.ID, SourceUI, "d", 2000); err != nil {
		t.Fatal(err)
	}
	// 删除后重建同平台同账号（新 ID）。
	nw := v.ApplyCreate(PasswordItem{
		Title: "GitHub", Username: "alice", Password: "new",
		URL: "https://github.com",
	}, SourceUI, "d", 3000)
	_ = nw
	// 直接恢复旧墓碑必须被拒绝，否则出现两条同 key 活条目。
	if err := v.RestoreDeleted(old.ID, SourceUI, "d", 4000); err == nil {
		t.Fatal("存在同 key 活条目时恢复墓碑应报错")
	}
	if v.FindItem(old.ID).IsDeleted() != true {
		t.Fatal("被拒绝的恢复不应改变墓碑状态")
	}
	// 回放恢复同样须被拒绝。
	if err := v.RestoreVersion(old.ID, 1, SourceRollback, "d", 4000); err == nil {
		t.Fatal("存在同 key 活条目时回放复活应报错")
	}
	// 无碰撞时恢复正常。
	v2 := NewEmptyVault()
	o2 := v2.ApplyCreate(PasswordItem{Title: "Solo", Username: "s", Password: "p"}, SourceUI, "d", 1000)
	if err := v2.ApplyDelete(o2.ID, SourceUI, "d", 2000); err != nil {
		t.Fatal(err)
	}
	if err := v2.RestoreDeleted(o2.ID, SourceUI, "d", 3000); err != nil {
		t.Fatalf("无碰撞恢复应成功: %v", err)
	}
}

func TestDeleteVsEditMerge(t *testing.T) {
	v := NewEmptyVault()
	c := v.ApplyCreate(PasswordItem{Title: "A", Username: "u", Password: "p1"}, SourceUI, "d", 1000)

	// A 端删除（ts=3000），B 端在删除后还有编辑（ts=4000）→ 应复活且保留编辑。
	a := cloneVault(t, v)
	b := cloneVault(t, v)
	_ = c
	if err := a.ApplyDelete(a.Items[0].ID, SourceUI, "da", 3000); err != nil {
		t.Fatal(err)
	}
	eb := *b.FindItem(b.Items[0].ID)
	eb.Password = "p2-edited"
	if _, err := b.ApplyUpdate(eb.ID, eb, SourceUI, "db", 4000); err != nil {
		t.Fatal(err)
	}
	m := MergeVaults(a, b, "dev-test", 9000)
	it := m.FindItem(a.Items[0].ID)
	if it == nil || it.IsDeleted() {
		t.Fatal("删除后的编辑更新 → 应复活，不丢数据")
	}
	if it.Password != "p2-edited" {
		t.Fatalf("复活后应保留编辑值，得 %q", it.Password)
	}

	// 反向：编辑旧（2000），删除新（5000）→ 删除生效，但历史仍在。
	a2 := cloneVault(t, v)
	b2 := cloneVault(t, v)
	ea := *a2.FindItem(a2.Items[0].ID)
	ea.Password = "p-old"
	if _, err := a2.ApplyUpdate(ea.ID, ea, SourceUI, "da", 2000); err != nil {
		t.Fatal(err)
	}
	if err := b2.ApplyDelete(b2.Items[0].ID, SourceUI, "db", 5000); err != nil {
		t.Fatal(err)
	}
	m2 := MergeVaults(a2, b2, "dev-test", 9000)
	it2 := m2.FindItem(a2.Items[0].ID)
	if it2 == nil || !it2.IsDeleted() {
		t.Fatal("更新的删除应保持墓碑")
	}
	if len(it2.Versions) == 0 {
		t.Fatal("墓碑也必须保留历史以供恢复")
	}
	// 墓碑可通过回放恢复。
	if err := m2.RestoreDeleted(it2.ID, SourceUI, "d", 6000); err != nil {
		t.Fatal(err)
	}
	if m2.FindItem(it2.ID).IsDeleted() {
		t.Fatal("墓碑应可恢复")
	}
}

func TestIdentityKey(t *testing.T) {
	cases := []struct{ typ, url, user, want string }{
		{"password", "https://WWW.GitHub.com/foo", "Alice", "password|github.com|alice"},
		{"password", "github.com", " Bob ", "password|github.com|bob"},
		{"", "https://example.com:8443/x?y=1", "U", "password|example.com|u"},
	}
	for _, c := range cases {
		if got := IdentityKey(c.typ, c.url, c.user); got != c.want {
			t.Fatalf("IdentityKey(%q,%q,%q)=%q want %q", c.typ, c.url, c.user, got, c.want)
		}
	}
}

func cloneVault(t *testing.T, v *Vault) *Vault {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out Vault
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}
