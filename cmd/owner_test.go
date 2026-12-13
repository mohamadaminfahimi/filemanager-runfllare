//go:build unix

package cmd

import (
	"os"
	"os/user"
	"strconv"
	"testing"

	"github.com/spf13/viper"
)

func TestResolveOwnerTarget(t *testing.T) {
	t.Run("empty spec returns nil", func(t *testing.T) {
		got, err := resolveOwnerTarget("")
		if err != nil || got != nil {
			t.Fatalf("got (%+v, %v), want (nil, nil)", got, err)
		}
	})

	t.Run("numeric uid:gid resolves directly", func(t *testing.T) {
		got, err := resolveOwnerTarget("33:33")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.uid != 33 || got.gid != 33 {
			t.Fatalf("got uid=%d gid=%d, want 33:33", got.uid, got.gid)
		}
	})

	t.Run("current user resolves by username", func(t *testing.T) {
		cur, err := user.Current()
		if err != nil {
			t.Skipf("user.Current failed: %v", err)
		}
		got, err := resolveOwnerTarget(cur.Username)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantUID, _ := strconv.Atoi(cur.Uid)
		wantGID, _ := strconv.Atoi(cur.Gid)
		if got.uid != wantUID || got.gid != wantGID {
			t.Fatalf("got uid=%d gid=%d, want %d:%d", got.uid, got.gid, wantUID, wantGID)
		}
	})

	t.Run("rejects empty user or group around colon", func(t *testing.T) {
		if _, err := resolveOwnerTarget(":33"); err == nil {
			t.Fatal("expected error for :33")
		}
		if _, err := resolveOwnerTarget("33:"); err == nil {
			t.Fatal("expected error for 33:")
		}
	})
}

func TestResolveConfiguredOwnerPrecedence(t *testing.T) {
	t.Run("flag or FB_OWNER overrides FB_UID/FB_GID", func(t *testing.T) {
		t.Setenv("FB_UID", "1000")
		t.Setenv("FB_GID", "1000")
		v := viper.New()
		v.Set("owner", "33:33")
		got, err := resolveConfiguredOwner(v)
		if err != nil || got != "33:33" {
			t.Fatalf("got (%q, %v), want (\"33:33\", nil)", got, err)
		}
	})

	t.Run("FB_UID and FB_GID compose uid:gid", func(t *testing.T) {
		t.Setenv("FB_UID", "82")
		t.Setenv("FB_GID", "82")
		v := viper.New()
		got, err := resolveConfiguredOwner(v)
		if err != nil || got != "82:82" {
			t.Fatalf("got (%q, %v), want (\"82:82\", nil)", got, err)
		}
	})

	t.Run("FB_GID without FB_UID fails cleanly", func(t *testing.T) {
		t.Setenv("FB_UID", "")
		t.Setenv("FB_GID", "33")
		v := viper.New()
		if _, err := resolveConfiguredOwner(v); err == nil {
			t.Fatal("expected error when FB_GID is set without FB_UID")
		}
	})

	t.Run("non-root validateProcessOwner rejects mismatching UID", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("running as root")
		}
		if err := validateProcessOwner("0:0"); err == nil {
			t.Fatal("expected error when non-root requests uid 0")
		}
	})
}
