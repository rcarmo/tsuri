package snowball

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

func TestRuntimeProvenanceDigests(t *testing.T) {
	want := map[string]string{
		"among.go": "c9a99a78b0e09856505418aacd0452ee90ad1368678410496de13753b68ad91d",
		"env.go":   "137f7a166697b92b5b051ca0202562022174a5ab099cd943275f96822fcf3140",
		"util.go":  "bae471cc6f780b4ed9337dc900357f063264d65e83aec3ff2679352a4c3dfae0",
	}
	for file, expected := range want {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != expected {
			t.Fatalf("%s SHA-256 = %s, want %s", file, got, expected)
		}
	}
}

func TestEnvUTF8NavigationAndSlicing(t *testing.T) {
	env := NewEnv("ação")
	if got := RuneCountInString(env.Current()); got != 4 {
		t.Fatalf("RuneCountInString = %d, want 4", got)
	}
	if !env.Hop(2) || env.Cursor != len("aç") {
		t.Fatalf("Hop(2) cursor = %d, want %d", env.Cursor, len("aç"))
	}
	env.Bra = env.Cursor
	env.Ket = env.Limit
	if !env.SliceFrom("ões") || env.Current() != "ações" {
		t.Fatalf("SliceFrom = %q, want %q", env.Current(), "ações")
	}

	env.SetCurrent("coração")
	env.Cursor = env.Limit
	if !env.EqSB("ção") || env.Cursor != len("cora") {
		t.Fatalf("EqSB cursor = %d, want %d", env.Cursor, len("cora"))
	}
	if !env.HopBack(2) || env.Cursor != len("co") {
		t.Fatalf("HopBack(2) cursor = %d, want %d", env.Cursor, len("co"))
	}
	if env.HopChecked(-1) || env.HopBackChecked(-1) {
		t.Fatal("negative HopChecked/HopBackChecked succeeded")
	}
}
