// Package blob stores immutable, content-addressed mail parts.
package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

func Filename(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`<>:"|?*`, r) {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if name == "" || len(name) > 240 {
		return "attachment.bin"
	}
	return name
}

func Open(dir, hash string) (*os.File, error) {
	if len(hash) != sha256.Size*2 {
		return nil, os.ErrNotExist
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return nil, os.ErrNotExist
	}
	hash = strings.ToLower(hash)
	return os.OpenInRoot(dir, filepath.Join(hash[:2], hash))
}

func Write(root string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	hexHash := hex.EncodeToString(sum[:])
	dir := filepath.Join(root, hexHash[:2])
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	p := filepath.Join(dir, hexHash)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		tmp, err := os.CreateTemp(dir, ".blob-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp.Name())
		_, err = tmp.Write(data)
		closeErr := tmp.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		if err = os.Rename(tmp.Name(), p); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	return hexHash, nil
}
