//go:build unix

package cmd

import (
	"os/user"
	"strconv"
	"testing"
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
