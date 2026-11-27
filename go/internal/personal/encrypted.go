package personal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Prefix starts every stored value of an encrypted column.
const Prefix = "enc:v1:"

// StoredPattern is the shape of a stored value: the same as the rule in db/gap-fixes/gap2_add_rule.sql.
const StoredPattern = `^enc:v1:[0-9a-f]{24}:([0-9a-f]{2}){16,}$`

var storedForm = regexp.MustCompile(StoredPattern)

// IsStored tells whether s has the stored form of an encrypted value.
func IsStored(s string) bool { return storedForm.MatchString(s) }

// Shorten cuts a stored value for display.
func Shorten(stored string) string {
	if len(stored) <= 40 {
		return stored
	}
	return stored[:40] + "..."
}

// Key is the AES-256 key. The database never sees it.
type Key [32]byte

// LoadKey reads the key file. It never makes one: a lost key must be reported, never replaced by a new one that
// cannot open what the old one encrypted. The file stands in for a managed key service; a real system asks that
// service and never keeps a key in a file next to the application.
func LoadKey(path string) (Key, error) {
	var k Key
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return k, fmt.Errorf("key file %s is missing; only the gap 2 job makes a key, and a lost key is never replaced: %w", path, err)
	}
	if err != nil {
		return k, fmt.Errorf("read key file: %w", err)
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(b) != len(k) {
		return k, errors.New("key file is not a 32-byte key in hex")
	}
	copy(k[:], b)
	return k, nil
}

// CreateKey makes the key file with random bytes. The bytes go to a temporary file in the same folder first and
// the final name is a hard link to it, which fails when the name exists: a half-written or empty key file never
// has the final name, and a key made by another program is read, not overwritten.
func CreateKey(path string) (Key, error) {
	var k Key
	if _, err := rand.Read(k[:]); err != nil {
		return k, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".key-")
	if err != nil {
		return k, fmt.Errorf("make key file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(hex.EncodeToString(k[:]) + "\n"); err != nil {
		tmp.Close()
		return k, fmt.Errorf("write key file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return k, fmt.Errorf("close key file: %w", err)
	}
	if err := os.Link(tmp.Name(), path); errors.Is(err, os.ErrExist) {
		return LoadKey(path)
	} else if err != nil {
		return k, fmt.Errorf("make key file: %w", err)
	}
	return k, nil
}

func (k Key) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(k[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Encrypted is the stored form of a value in a column of an encrypted type. It prints ***. The only way to the
// clear value is Open with the key; Reveal gives the stored form, which is not the clear value.
type Encrypted struct{ secret }

// place is the additional data of AES-GCM: it binds a stored value to its table, column and row key, so a copy
// in another row or column fails to decrypt. The price: a row whose key changes, or a renamed table or column,
// needs its values encrypted again. The separator is NUL, which an identifier cannot hold.
func place(table, column string, id int64) []byte {
	return []byte(table + "\x00" + column + "\x00" + strconv.FormatInt(id, 10))
}

// NewEncrypted makes the stored form: "enc:v1:" + nonce in hex + ":" + ciphertext and tag in hex (AES-256-GCM),
// bound to the place of the value.
func NewEncrypted(k Key, clear, table, column string, id int64) (Encrypted, error) {
	g, err := k.gcm()
	if err != nil {
		return Encrypted{}, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Encrypted{}, err
	}
	stored := Prefix + hex.EncodeToString(nonce) + ":" + hex.EncodeToString(g.Seal(nil, nonce, []byte(clear), place(table, column, id)))
	return Encrypted{secret{&stored}}, nil
}

// Open decrypts the value of the given place. It fails for a wrong key, a changed value, a value copied from
// another place, or a value that is not in the stored form.
func (e Encrypted) Open(k Key, table, column string, id int64) (string, error) {
	if e.v == nil || !IsStored(*e.v) {
		return "", errors.New("not in the stored form")
	}
	nonceHex, bodyHex, _ := strings.Cut(strings.TrimPrefix(*e.v, Prefix), ":")
	nonce, _ := hex.DecodeString(nonceHex)
	body, _ := hex.DecodeString(bodyHex)
	g, err := k.gcm()
	if err != nil {
		return "", err
	}
	clear, err := g.Open(nil, nonce, body, place(table, column, id))
	if err != nil {
		return "", errors.New("cannot decrypt: wrong key, changed value, or a value copied from another row or column")
	}
	return string(clear), nil
}
