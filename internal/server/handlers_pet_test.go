package server

import (
	"os"
	"path/filepath"
	"testing"
)

// 火焰精灵成为默认皮肤后：存量配置里的旧默认 flint-ember（及更早皮肤）
// 一次性迁到 flint-flame；迁移落标记后显式选回余烬球应持久保留。
func TestPetSkinDefaultMigration(t *testing.T) {
	cases := []struct {
		name  string
		saved string
		want  string
	}{
		{"旧默认余烬球迁火焰精灵", `{"skin_id":"flint-ember","bubble_enabled":true}`, "flint-flame"},
		{"旧皮肤迁火焰精灵", `{"skin_id":"flint-spark"}`, "flint-flame"},
		{"空皮肤用火焰精灵", `{"bubble_enabled":false}`, "flint-flame"},
		{"已迁移后显式余烬球保留", `{"skin_id":"flint-ember","skin_default_v2":true}`, "flint-ember"},
		{"火焰精灵保持", `{"skin_id":"flint-flame","skin_default_v2":true}`, "flint-flame"},
		{"自定义皮肤不迁移", `{"skin_id":"my-skin"}`, "my-skin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &Server{petStatePath: filepath.Join(t.TempDir(), "pet_state.json")}
			if err := os.WriteFile(srv.petStatePath, []byte(tc.saved), 0o644); err != nil {
				t.Fatal(err)
			}
			srv.petMu.Lock()
			srv.loadPetLocked()
			got := srv.petState.SkinID
			srv.savePetLocked() // 落迁移标记
			srv.petMu.Unlock()
			if got != tc.want {
				t.Fatalf("skin = %q, want %q", got, tc.want)
			}
			// 重启后（新 Server 读同一文件）皮肤应保持不变
			srv2 := &Server{petStatePath: srv.petStatePath}
			srv2.petMu.Lock()
			srv2.loadPetLocked()
			got2 := srv2.petState.SkinID
			srv2.petMu.Unlock()
			if got2 != tc.want {
				t.Fatalf("after reload skin = %q, want %q", got2, tc.want)
			}
		})
	}

	// 无配置文件时默认火焰精灵；皮肤列表火焰精灵在前、余烬球可选
	srv := &Server{petStatePath: filepath.Join(t.TempDir(), "pet_state.json")}
	srv.petMu.Lock()
	srv.loadPetLocked()
	srv.petMu.Unlock()
	if srv.petState.SkinID != "flint-flame" {
		t.Fatalf("default skin = %q, want flint-flame", srv.petState.SkinID)
	}
	skins := srv.listPetSkins()
	if len(skins) < 2 || skins[0].ID != "flint-flame" || skins[1].ID != "flint-ember" {
		t.Fatalf("skins = %+v, want [flint-flame flint-ember ...]", skins)
	}
}
