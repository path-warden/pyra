package security

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanRedactsAndSorts(t *testing.T) {
	root := t.TempDir()
	secret := "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	if err := os.WriteFile(filepath.Join(root, "z.txt"), []byte("token="+secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("-----BEGIN PRIVATE KEY-----\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Scan(context.Background(), Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 2 || r.Findings[0].Path != "a.txt" {
		t.Fatalf("findings=%+v", r.Findings)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), secret) {
		t.Fatal("raw secret returned")
	}
	if r.Findings[1].Fingerprint == "" || r.Findings[1].Preview == secret {
		t.Fatal("missing redaction")
	}
}

func TestScanIgnoreSymlinkAndCancellation(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	secret := "AKIA1234567890ABCDEF"
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.txt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored.txt"), []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "outside.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	r, err := Scan(context.Background(), Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) != 0 {
		t.Fatalf("ignored/symlink findings=%+v", r.Findings)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, Config{Root: root}); err != context.Canceled {
		t.Fatalf("err=%v", err)
	}
}

func TestScanHistory(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "test@example.invalid")
	runGit(t, root, "config", "user.name", "test")
	secret := "AKIA1234567890ABCDEF"
	if err := os.WriteFile(filepath.Join(root, "old.env"), []byte(secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "old.env")
	runGit(t, root, "commit", "-m", "fixture")
	if err := os.Remove(filepath.Join(root, "old.env")); err != nil {
		t.Fatal(err)
	}
	r, err := ScanHistory(context.Background(), Config{Root: root, MaxHistoryObjects: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Findings) == 0 || r.Findings[0].Commit == "" {
		t.Fatalf("history=%+v", r.Findings)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), secret) {
		t.Fatal("raw history secret returned")
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, b)
	}
}
