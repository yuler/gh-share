package crypto

import (
	"bytes"
	"os"
	"testing"
)

func TestEnvelopeMasterAndPasswordRoundTrip(t *testing.T) {
	owner := "Yuler"
	masterPwd := "super-secret-master"
	postPwd := "friend-temp-pass"
	plaintext := []byte("<p>Hello, private world! 你好世界</p>")

	masterKey, err := DeriveMasterKey(masterPwd, owner)
	if err != nil {
		t.Fatalf("DeriveMasterKey: %v", err)
	}
	dek, err := GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}

	env, err := BuildEnvelope(plaintext, dek, owner, masterKey, postPwd)
	if err != nil {
		t.Fatalf("BuildEnvelope: %v", err)
	}

	// 1. Direct DEK decrypt (#k= mode)
	encoded := EncodeKey(dek)
	decoded, err := DecodeKey("#k=" + encoded)
	if err != nil {
		t.Fatalf("DecodeKey: %v", err)
	}
	got, err := DecryptEnvelope(env, decoded)
	if err != nil || !bytes.Equal(got, plaintext) {
		t.Fatalf("DecryptEnvelope with DEK failed: got=%q err=%v", got, err)
	}

	// 2. MasterKey unwrap
	unwrapped, err := UnwrapDEKWithMaster(env, masterKey)
	if err != nil || !bytes.Equal(unwrapped, dek) {
		t.Fatalf("UnwrapDEKWithMaster failed: err=%v", err)
	}

	// 3. Post password unwrap
	unwrappedPwd, err := UnwrapDEKWithPassword(env, postPwd)
	if err != nil || !bytes.Equal(unwrappedPwd, dek) {
		t.Fatalf("UnwrapDEKWithPassword (postPwd) failed: err=%v", err)
	}

	// 4. Master password unwrap via UnwrapDEKWithPassword
	unwrappedMasterPwd, err := UnwrapDEKWithPassword(env, masterPwd)
	if err != nil || !bytes.Equal(unwrappedMasterPwd, dek) {
		t.Fatalf("UnwrapDEKWithPassword (masterPwd) failed: err=%v", err)
	}

	// 5. Wrong password fails
	if _, err := UnwrapDEKWithPassword(env, "wrong-password"); err == nil {
		t.Fatalf("expected wrong password to fail")
	}
}

func TestMediaEncryptDecrypt(t *testing.T) {
	dek, err := GenerateDEK()
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4, 5}
	enc, err := EncryptMedia(dek, raw)
	if err != nil {
		t.Fatalf("EncryptMedia: %v", err)
	}
	if bytes.Contains(enc, raw) {
		t.Fatalf("encrypted media should not contain raw bytes")
	}
	dec, err := DecryptMedia(dek, enc)
	if err != nil {
		t.Fatalf("DecryptMedia: %v", err)
	}
	if !bytes.Equal(dec, raw) {
		t.Fatalf("decrypted media mismatch")
	}
}

func TestSaveAndLoadMasterKey(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("GH_SHARE_CONFIG_DIR", tmp)
	t.Setenv("GH_SHARE_MASTER_PASSWORD", "")

	if _, err := LoadMasterKey("yuler"); err != ErrMasterKeyNotFound {
		t.Fatalf("expected ErrMasterKeyNotFound, got %v", err)
	}

	mk, err := DeriveMasterKey("my-passphrase", "yuler")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveMasterKey("Yuler", mk); err != nil {
		t.Fatalf("SaveMasterKey: %v", err)
	}

	path, _ := MasterKeyFilePath()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("expected 0600 permissions on master.key, got %o", perm)
	}

	loaded, err := LoadMasterKey("yuler")
	if err != nil {
		t.Fatalf("LoadMasterKey: %v", err)
	}
	if !bytes.Equal(loaded, mk) {
		t.Fatalf("loaded master key mismatch")
	}

	// Verify SaveMasterKey atomically tightens looser permissions on an existing file.
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := SaveMasterKey("Yuler", mk); err != nil {
		t.Fatalf("SaveMasterKey (overwrite): %v", err)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("expected 0600 permissions after atomic overwrite, got %o", perm)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "master.key" {
		t.Fatalf("unexpected files left in config dir: %v", entries)
	}
}
