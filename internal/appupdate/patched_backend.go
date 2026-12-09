package appupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PatchedBackendFile is written by the fork's local patcher after it replaces
// the installed backend with a rebuilt one. It records where the signed
// original is kept.
const PatchedBackendFile = "patched-backend.json"

type patchedBackend struct {
	Version        int    `json:"version"`
	Backend        string `json:"backend"`
	PatchedSHA256  string `json:"patched_sha256"`
	Official       string `json:"official"`
	OfficialSHA256 string `json:"official_sha256"`
	Trash          string `json:"trash"`
}

// restoreOfficialBackend puts the signed backend back before the signed
// Windows installer verifies this installation. The installer refuses an
// installation whose resources\cage.exe lacks the official signature, so a
// rebuilt backend has to step aside once an update has been downloaded; the
// patcher rebuilds it for the new version afterwards.
//
// The running executable is renamed into the record's trash directory, which
// Windows allows for a running image on the same volume, and the original is
// copied into its place. Nothing changes unless the record names this very
// executable and its content is the recorded rebuild. It reports whether the
// original was restored.
func restoreOfficialBackend(profile, executable string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(profile, PatchedBackendFile))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var record patchedBackend
	if err := json.Unmarshal(data, &record); err != nil || record.Version != 1 || record.Backend == "" || record.Official == "" || record.Trash == "" {
		return false, errors.New("补丁版后台记录无效")
	}
	if !strings.EqualFold(filepath.Clean(record.Backend), filepath.Clean(executable)) {
		return false, nil
	}
	current, err := fileSHA256(executable)
	if err != nil {
		return false, err
	}
	if !strings.EqualFold(current, record.PatchedSHA256) {
		return false, nil
	}
	if official, err := fileSHA256(record.Official); err != nil || !strings.EqualFold(official, record.OfficialSHA256) {
		return false, fmt.Errorf("官方原版后台文件缺失或已变化：%s", record.Official)
	}
	if err := os.MkdirAll(record.Trash, 0700); err != nil {
		return false, err
	}
	aside := filepath.Join(record.Trash, fmt.Sprintf("cage-%d.exe", time.Now().UnixNano()))
	if err := os.Rename(executable, aside); err != nil {
		return false, fmt.Errorf("无法移开补丁版后台：%w", err)
	}
	restore := func(cause error) (bool, error) {
		if err := os.Rename(aside, executable); err != nil {
			return false, fmt.Errorf("%w；补丁版后台已移到 %s，未能放回：%v", cause, aside, err)
		}
		return false, cause
	}
	staged := executable + ".official-tmp"
	if err := copyFile(record.Official, staged); err != nil {
		_ = os.Remove(staged)
		return restore(err)
	}
	if err := os.Rename(staged, executable); err != nil {
		_ = os.Remove(staged)
		return restore(err)
	}
	if restored, err := fileSHA256(executable); err != nil || !strings.EqualFold(restored, record.OfficialSHA256) {
		_ = os.Remove(executable)
		return restore(errors.New("恢复的官方后台校验失败"))
	}
	return true, nil
}

// PatchedBackendActive reports whether executable is the rebuilt backend that
// the patcher recorded for this profile. The terminal update cannot use it:
// the signed installer pins the calling CLI process to resources\cage.exe,
// and the restore above renames the running rebuild away from that path.
func PatchedBackendActive(profile, executable string) bool {
	data, err := os.ReadFile(filepath.Join(profile, PatchedBackendFile))
	if err != nil {
		return false
	}
	var record patchedBackend
	if json.Unmarshal(data, &record) != nil || record.Version != 1 || !strings.EqualFold(filepath.Clean(record.Backend), filepath.Clean(executable)) {
		return false
	}
	current, err := fileSHA256(executable)
	return err == nil && strings.EqualFold(current, record.PatchedSHA256)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func copyFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}
