package core

import "testing"

// 回收站里同身份有多条墓碑时，应挑最近删除的那条复活。
func TestFindDeletedCandidatePicksNewest(t *testing.T) {
	v := NewEmptyVault()
	key := IdentityKey("password", "https://multi.example.com", "frank")

	mk := func(id string, ts int64) {
		v.Items = append(v.Items, PasswordItem{
			ID: id, Type: "password", Title: "multi", URL: "https://multi.example.com",
			Username: "frank", Password: "pw", IdentityKey: key, DeletedAt: &ts, UpdatedAt: ts,
		})
	}
	mk("old", 1000)
	mk("new", 2000)

	got := v.FindDeletedCandidate(key)
	if got == nil || got.ID != "new" {
		t.Fatalf("应挑最近删除的墓碑，实际 %+v", got)
	}
	if c := v.FindDeletedCandidate(""); c != nil {
		t.Fatal("空身份键不应匹配任何条目")
	}
	if c := v.FindDeletedCandidate(IdentityKey("password", "https://other.example.com", "frank")); c != nil {
		t.Fatal("不同站点不应匹配")
	}
}

// 存活条目不算墓碑：不能让「新建」走到复活路径上。
func TestFindDeletedCandidateIgnoresLive(t *testing.T) {
	v := NewEmptyVault()
	key := IdentityKey("password", "https://live.example.com", "gina")
	v.Items = append(v.Items, PasswordItem{
		ID: "live", Type: "password", URL: "https://live.example.com",
		Username: "gina", Password: "pw", IdentityKey: key,
	})
	if got := v.FindDeletedCandidate(key); got != nil {
		t.Fatalf("存活条目不应被当作墓碑：%+v", got)
	}
}
