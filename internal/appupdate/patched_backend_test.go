package appupdate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type patchedFixture struct {
	profile, backend, official, trash string
}

func newPatchedFixture(t *testing.T) patchedFixture {
	t.Helper()
	root := t.TempDir()
	f := patchedFixture{
		profile:  filepath.Join(root, "profile"),
		backend:  filepath.Join(root, "Cage", "resources", "cage.exe"),
		official: filepath.Join(root, "patcher", "cage.official.exe"),
		trash:    filepath.Join(root, "trash"),
	}
	for _, dir := range []string{f.profile, filepath.Dir(f.backend), filepath.Dir(f.official)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, f.backend, "patched build")
	write(t, f.official, "signed original")
	return f
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f patchedFixture) record(t *testing.T, mutate func(*patchedBackend)) {
	t.Helper()
	patched, _ := fileSHA256(f.backend)
	official, _ := fileSHA256(f.official)
	r := patchedBackend{Version: 1, Backend: f.backend, PatchedSHA256: patched, Official: f.official, OfficialSHA256: official, Trash: f.trash}
	if mutate != nil {
		mutate(&r)
	}
	data, _ := json.Marshal(r)
	write(t, filepath.Join(f.profile, PatchedBackendFile), string(data))
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The signed installer checks the installed backend right after the download,
// so the rebuilt backend must have stepped aside for the signed original.
func TestRestoreOfficialBackendPutsSignedOriginalBack(t *testing.T) {
	f := newPatchedFixture(t)
	f.record(t, nil)
	restored, err := restoreOfficialBackend(f.profile, f.backend)
	if err != nil || !restored {
		t.Fatalf("restored=%v err=%v", restored, err)
	}
	if got := content(t, f.backend); got != "signed original" {
		t.Fatalf("backend is %q after restore", got)
	}
	entries, _ := os.ReadDir(f.trash)
	if len(entries) != 1 || content(t, filepath.Join(f.trash, entries[0].Name())) != "patched build" {
		t.Fatalf("rebuilt backend not kept aside: %v", entries)
	}
	if _, err := os.Stat(f.official); err != nil {
		t.Fatal("the kept original must stay for the next restore")
	}
	// Running it again is harmless: the backend is already the original.
	if restored, err := restoreOfficialBackend(f.profile, f.backend); err != nil || restored {
		t.Fatalf("second restore restored=%v err=%v", restored, err)
	}
}

func TestRestoreOfficialBackendLeavesOtherInstallationsAlone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*patchedFixture, *patchedBackend)
	}{
		{"no-record", nil},
		{"other-backend", func(_ *patchedFixture, r *patchedBackend) {
			r.Backend = filepath.Join(filepath.Dir(r.Backend), "other.exe")
		}},
		{"not-the-rebuild", func(_ *patchedFixture, r *patchedBackend) { r.PatchedSHA256 = strings.Repeat("0", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchedFixture(t)
			if tc.mutate != nil {
				f.record(t, func(r *patchedBackend) { tc.mutate(&f, r) })
			}
			restored, err := restoreOfficialBackend(f.profile, f.backend)
			if err != nil || restored {
				t.Fatalf("restored=%v err=%v", restored, err)
			}
			if got := content(t, f.backend); got != "patched build" {
				t.Fatalf("backend changed to %q", got)
			}
		})
	}
}

// Without a verified original the update must not start; the rebuilt backend
// stays in place so the installation keeps working.
func TestRestoreOfficialBackendRefusesChangedOriginal(t *testing.T) {
	f := newPatchedFixture(t)
	f.record(t, nil)
	write(t, f.official, "tampered")
	if restored, err := restoreOfficialBackend(f.profile, f.backend); err == nil || restored {
		t.Fatalf("restored=%v err=%v", restored, err)
	}
	if got := content(t, f.backend); got != "patched build" {
		t.Fatalf("backend changed to %q", got)
	}
}

func TestRestoreOfficialBackendRejectsInvalidRecord(t *testing.T) {
	f := newPatchedFixture(t)
	write(t, filepath.Join(f.profile, PatchedBackendFile), `{"version":2}`)
	if _, err := restoreOfficialBackend(f.profile, f.backend); err == nil {
		t.Fatal("an unknown record version was accepted")
	}
	if got := content(t, f.backend); got != "patched build" {
		t.Fatalf("backend changed to %q", got)
	}
}

// The terminal update refuses only while the recorded rebuild is installed.
func TestPatchedBackendActiveFollowsTheRecord(t *testing.T) {
	f := newPatchedFixture(t)
	if PatchedBackendActive(f.profile, f.backend) {
		t.Fatal("active without a record")
	}
	f.record(t, nil)
	if !PatchedBackendActive(f.profile, f.backend) {
		t.Fatal("recorded rebuild not reported as active")
	}
	if _, err := restoreOfficialBackend(f.profile, f.backend); err != nil {
		t.Fatal(err)
	}
	if PatchedBackendActive(f.profile, f.backend) {
		t.Fatal("the restored original was reported as the rebuild")
	}
}
