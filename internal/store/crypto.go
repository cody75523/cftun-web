package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const encPrefix = "enc:v1:"

type Cipher struct {
	aead      cipher.AEAD
	keySource string // "env" or "file"
}

// NewCipher loads or generates a 32-byte AES-256-GCM key.
// Priority: CF_PANEL_SECRET_KEY environment variable > <dataDir>/.secret.key file.
func NewCipher(dataDir string) (*Cipher, error) {
	var rawKey []byte
	var source string

	if envKey := strings.TrimSpace(os.Getenv("CF_PANEL_SECRET_KEY")); envKey != "" {
		sum := sha256.Sum256([]byte("cftun-web-aes256-v1:" + envKey))
		rawKey = sum[:]
		source = "env"
	} else {
		keyFile := filepath.Join(dataDir, ".secret.key")
		b, err := os.ReadFile(keyFile)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("读取加密密钥文件失败: %w", err)
			}
			rawKey = make([]byte, 32)
			if _, err := rand.Read(rawKey); err != nil {
				return nil, err
			}
			hexStr := hex.EncodeToString(rawKey)
			if err := os.WriteFile(keyFile, []byte(hexStr), 0o600); err != nil {
				return nil, fmt.Errorf("创建加密密钥文件失败: %w", err)
			}
		} else {
			decoded, decErr := hex.DecodeString(strings.TrimSpace(string(b)))
			if decErr != nil || len(decoded) != 32 {
				sum := sha256.Sum256(b)
				rawKey = sum[:]
			} else {
				rawKey = decoded
			}
		}
		source = "file"
	}

	block, err := aes.NewCipher(rawKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead, keySource: source}, nil
}

func (c *Cipher) KeySource() string {
	return c.keySource
}

func (c *Cipher) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (c *Cipher) Decrypt(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, encPrefix) {
		return stored, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, encPrefix))
	if err != nil {
		return "", fmt.Errorf("密文格式损坏: %w", err)
	}
	ns := c.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("密文长度异常")
	}
	plain, err := c.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", errors.New("解密敏感凭证失败，请检查 CF_PANEL_SECRET_KEY 是否与加密时一致")
	}
	return string(plain), nil
}

// SecureRemove zeroes out the file content before removing it to avoid leaving plaintext secrets on disk.
func SecureRemove(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Size() > 0 {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0o600); err == nil {
			zeros := make([]byte, info.Size())
			_, _ = f.WriteAt(zeros, 0)
			_ = f.Sync()
			_ = f.Close()
		}
	}
	return os.Remove(path)
}
