package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	FormatVersion       = 1
	PBKDF2Iterations    = 600000
	MasterKeySaltPrefix = "gh-share-master-v1:"
	KeySize             = 32 // AES-256
	GCMNonceSize        = 12
	SaltSize            = 16
)

var (
	ErrMasterKeyNotFound = errors.New("master key not initialized")
	ErrDecryptFailed     = errors.New("decryption failed: invalid key or corrupted ciphertext")
)

// KeySlot stores a DEK wrapped with the owner's MasterKey.
type KeySlot struct {
	IV string `json:"iv"`
	CT string `json:"ct"`
}

// PasswordSlot stores a DEK wrapped with a per-post password derived via PBKDF2-SHA256.
type PasswordSlot struct {
	Salt       string `json:"salt"`
	Iterations int    `json:"iterations"`
	IV         string `json:"iv"`
	CT         string `json:"ct"`
}

// EncryptedEnvelope is embedded in private share HTML pages as JSON.
type EncryptedEnvelope struct {
	Version      int           `json:"v"`
	Owner        string        `json:"owner"`
	IV           string        `json:"iv"`
	Ciphertext   string        `json:"ct"`
	MasterSlot   *KeySlot      `json:"master_slot,omitempty"`
	PasswordSlot *PasswordSlot `json:"password_slot,omitempty"`
}

// DeriveMasterKey deterministically derives the 32-byte MasterKey from a password and GitHub owner.
func DeriveMasterKey(password, owner string) ([]byte, error) {
	if password == "" {
		return nil, fmt.Errorf("master password cannot be empty")
	}
	salt := []byte(MasterKeySaltPrefix + strings.ToLower(strings.TrimSpace(owner)))
	return pbkdf2.Key(sha256.New, password, salt, PBKDF2Iterations, KeySize)
}

// GenerateDEK generates a random 32-byte Data Encryption Key.
func GenerateDEK() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("failed to generate random key: %w", err)
	}
	return key, nil
}

// EncodeKey encodes a binary key as URL-safe base64 without padding (for #k= fragments).
func EncodeKey(key []byte) string {
	return base64.RawURLEncoding.EncodeToString(key)
}

// DecodeKey decodes a URL-safe base64 key.
func DecodeKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "#k=")
	s = strings.TrimPrefix(s, "k=")
	key, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid key encoding: %w", err)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("invalid key length: got %d bytes, want %d", len(key), KeySize)
	}
	return key, nil
}

// EncryptBytes encrypts plaintext with AES-256-GCM and returns base64-encoded IV and ciphertext.
func EncryptBytes(key, plaintext []byte) (ivB64, ctB64 string, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}
	iv := make([]byte, GCMNonceSize)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return "", "", err
	}
	ct := gcm.Seal(nil, iv, plaintext, nil)
	return base64.StdEncoding.EncodeToString(iv), base64.StdEncoding.EncodeToString(ct), nil
}

// DecryptBytes decrypts base64-encoded IV and ciphertext with AES-256-GCM.
func DecryptBytes(key []byte, ivB64, ctB64 string) ([]byte, error) {
	iv, err := base64.StdEncoding.DecodeString(ivB64)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	ct, err := base64.StdEncoding.DecodeString(ctB64)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, iv, ct, nil)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	return pt, nil
}

// EncryptMedia encrypts raw media bytes into [12-byte IV][AES-256-GCM ciphertext].
func EncryptMedia(dek, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, GCMNonceSize)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return nil, err
	}
	out := make([]byte, 0, GCMNonceSize+len(plaintext)+gcm.Overhead())
	out = append(out, iv...)
	out = gcm.Seal(out, iv, plaintext, nil)
	return out, nil
}

// DecryptMedia decrypts a [12-byte IV][AES-256-GCM ciphertext] media blob.
func DecryptMedia(dek, blob []byte) ([]byte, error) {
	if len(blob) < GCMNonceSize {
		return nil, ErrDecryptFailed
	}
	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, blob[:GCMNonceSize], blob[GCMNonceSize:], nil)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	return pt, nil
}

// WrapDEKWithMaster wraps a 32-byte DEK using the owner's MasterKey.
func WrapDEKWithMaster(dek, masterKey []byte) (*KeySlot, error) {
	iv, ct, err := EncryptBytes(masterKey, dek)
	if err != nil {
		return nil, err
	}
	return &KeySlot{IV: iv, CT: ct}, nil
}

// WrapDEKWithPassword wraps a 32-byte DEK using a per-post password.
func WrapDEKWithPassword(dek []byte, password string) (*PasswordSlot, error) {
	salt := make([]byte, SaltSize)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	kek, err := pbkdf2.Key(sha256.New, password, salt, PBKDF2Iterations, KeySize)
	if err != nil {
		return nil, err
	}
	iv, ct, err := EncryptBytes(kek, dek)
	if err != nil {
		return nil, err
	}
	return &PasswordSlot{
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Iterations: PBKDF2Iterations,
		IV:         iv,
		CT:         ct,
	}, nil
}

// BuildEnvelope encrypts plaintext with dek and attaches master/password key slots.
func BuildEnvelope(plaintext []byte, dek []byte, owner string, masterKey []byte, password string) (*EncryptedEnvelope, error) {
	iv, ct, err := EncryptBytes(dek, plaintext)
	if err != nil {
		return nil, err
	}
	env := &EncryptedEnvelope{
		Version:    FormatVersion,
		Owner:      strings.ToLower(strings.TrimSpace(owner)),
		IV:         iv,
		Ciphertext: ct,
	}
	if len(masterKey) == KeySize {
		slot, err := WrapDEKWithMaster(dek, masterKey)
		if err != nil {
			return nil, err
		}
		env.MasterSlot = slot
	}
	if password != "" {
		pslot, err := WrapDEKWithPassword(dek, password)
		if err != nil {
			return nil, err
		}
		env.PasswordSlot = pslot
	}
	return env, nil
}

// UnwrapDEKWithMaster recovers the DEK from the envelope's master_slot.
func UnwrapDEKWithMaster(env *EncryptedEnvelope, masterKey []byte) ([]byte, error) {
	if env == nil || env.MasterSlot == nil {
		return nil, fmt.Errorf("no master recovery slot in envelope")
	}
	return DecryptBytes(masterKey, env.MasterSlot.IV, env.MasterSlot.CT)
}

// UnwrapDEKWithPassword recovers the DEK using either password_slot or master_slot.
func UnwrapDEKWithPassword(env *EncryptedEnvelope, password string) ([]byte, error) {
	if env == nil {
		return nil, ErrDecryptFailed
	}
	if env.PasswordSlot != nil {
		salt, err := base64.StdEncoding.DecodeString(env.PasswordSlot.Salt)
		if err == nil {
			iters := env.PasswordSlot.Iterations
			if iters <= 0 {
				iters = PBKDF2Iterations
			}
			kek, err := pbkdf2.Key(sha256.New, password, salt, iters, KeySize)
			if err == nil {
				if dek, err := DecryptBytes(kek, env.PasswordSlot.IV, env.PasswordSlot.CT); err == nil {
					return dek, nil
				}
			}
		}
	}
	if env.MasterSlot != nil && env.Owner != "" {
		mk, err := DeriveMasterKey(password, env.Owner)
		if err == nil {
			if dek, err := DecryptBytes(mk, env.MasterSlot.IV, env.MasterSlot.CT); err == nil {
				return dek, nil
			}
		}
	}
	return nil, ErrDecryptFailed
}

// DecryptEnvelope decrypts the envelope's body HTML using the provided DEK.
func DecryptEnvelope(env *EncryptedEnvelope, dek []byte) ([]byte, error) {
	if env == nil {
		return nil, ErrDecryptFailed
	}
	return DecryptBytes(dek, env.IV, env.Ciphertext)
}

// configDir returns the directory for gh-share local config files.
func configDir() (string, error) {
	if dir := os.Getenv("GH_SHARE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "gh-share"), nil
}

// MasterKeyFilePath returns the path to ~/.config/gh-share/master.key.
func MasterKeyFilePath() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "master.key"), nil
}

// SaveMasterKey persists the derived 32-byte MasterKey for owner atomically with 0600 permissions.
func SaveMasterKey(owner string, key []byte) error {
	if len(key) != KeySize {
		return fmt.Errorf("invalid master key length: %d", len(key))
	}
	path, err := MasterKeyFilePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	keys := map[string]string{}
	if existing, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(existing, &keys)
	}
	keys[strings.ToLower(strings.TrimSpace(owner))] = base64.StdEncoding.EncodeToString(key)

	data, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".master.key-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// HasSavedMasterKey reports whether master.key already holds an entry for owner
// (ignores GH_SHARE_MASTER_PASSWORD).
func HasSavedMasterKey(owner string) bool {
	path, err := MasterKeyFilePath()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	keys := map[string]string{}
	if json.Unmarshal(data, &keys) != nil {
		return false
	}
	return keys[strings.ToLower(strings.TrimSpace(owner))] != ""
}

// LoadMasterKey loads the MasterKey for owner from GH_SHARE_MASTER_PASSWORD or master.key.
func LoadMasterKey(owner string) ([]byte, error) {
	if envPwd := os.Getenv("GH_SHARE_MASTER_PASSWORD"); envPwd != "" {
		return DeriveMasterKey(envPwd, owner)
	}
	path, err := MasterKeyFilePath()
	if err != nil {
		return nil, ErrMasterKeyNotFound
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrMasterKeyNotFound
		}
		return nil, err
	}
	keys := map[string]string{}
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}
	b64, ok := keys[strings.ToLower(strings.TrimSpace(owner))]
	if !ok || b64 == "" {
		return nil, ErrMasterKeyNotFound
	}
	key, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(key) != KeySize {
		return nil, fmt.Errorf("corrupted master key in %s", path)
	}
	return key, nil
}
