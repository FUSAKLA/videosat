package exchange

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// The links to the sources are encrypted one by one with AES-256-GCM. The key comes from the passphrase (PBKDF2-HMAC-SHA256 with a
// random salt that is in the header). Every link has its own random nonce, so the same link looks different each time.
const (
	encPrefix  = "enc:v1:"
	kdfName    = "pbkdf2-sha256"
	kdfIter    = 600_000 // the OWASP figure for PBKDF2-HMAC-SHA256
	maxKDFIter = 10_000_000
	saltLen    = 16
	checkText  = "videosat"
)

// Crypt describes the encryption in the header: how the key is made, and a small encrypted word that tells a wrong passphrase
// before anything is read.
type Crypt struct {
	KDF   string `json:"kdf"`
	Iter  int    `json:"iter"`
	Salt  string `json:"salt"`
	Check string `json:"check"`
}

// ErrPassphrase is returned for a wrong passphrase, ErrNeedPassphrase when the file is encrypted and none was given.
var (
	ErrPassphrase     = errors.New("wrong passphrase")
	ErrNeedPassphrase = errors.New("the links in the file are encrypted: a passphrase is needed")
)

type cipherBox struct{ gcm cipher.AEAD }

func newBox(pass string, salt []byte, iter int) (*cipherBox, error) {
	key, err := pbkdf2.Key(sha256.New, pass, salt, iter, 32)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &cipherBox{gcm: gcm}, nil
}

func (b *cipherBox) seal(plain string) (string, error) {
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.gcm.Seal(nonce, nonce, []byte(plain), nil)
	return encPrefix + base64.RawURLEncoding.EncodeToString(out), nil
}

func (b *cipherBox) open(s string) (string, error) {
	raw, ok := strings.CutPrefix(s, encPrefix)
	if !ok {
		return "", fmt.Errorf("not an encrypted value")
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(data) < b.gcm.NonceSize() {
		return "", fmt.Errorf("a damaged encrypted value")
	}
	n := b.gcm.NonceSize()
	plain, err := b.gcm.Open(nil, data[:n], data[n:], nil)
	if err != nil {
		return "", ErrPassphrase
	}
	return string(plain), nil
}

// newCrypt makes the header part and the box for a new export.
func newCrypt(pass string) (*Crypt, *cipherBox, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, err
	}
	box, err := newBox(pass, salt, kdfIter)
	if err != nil {
		return nil, nil, err
	}
	check, err := box.seal(checkText)
	if err != nil {
		return nil, nil, err
	}
	return &Crypt{KDF: kdfName, Iter: kdfIter, Salt: base64.RawURLEncoding.EncodeToString(salt), Check: check}, box, nil
}

// boxFor opens the encryption of a file with the passphrase and checks it against the check word.
func (c *Crypt) boxFor(pass string) (*cipherBox, error) {
	if c.KDF != kdfName || c.Iter < 1 || c.Iter > maxKDFIter {
		return nil, fmt.Errorf("%w: unknown key derivation %q", ErrFormat, c.KDF)
	}
	salt, err := base64.RawURLEncoding.DecodeString(c.Salt)
	if err != nil || len(salt) == 0 {
		return nil, fmt.Errorf("%w: a damaged salt", ErrFormat)
	}
	box, err := newBox(pass, salt, c.Iter)
	if err != nil {
		return nil, err
	}
	if w, err := box.open(c.Check); err != nil || w != checkText {
		return nil, ErrPassphrase
	}
	return box, nil
}

// Decrypt opens the encrypted links of the file in place. A file that is not encrypted is left as it is.
func (f *File) Decrypt(pass string) error {
	if f.Header.Encrypted == nil || f.decrypted {
		return nil
	}
	if pass == "" {
		return ErrNeedPassphrase
	}
	box, err := f.Header.Encrypted.boxFor(pass)
	if err != nil {
		return err
	}
	dec := func(u *string, id *string) error {
		if *u == "" {
			return nil
		}
		p, err := box.open(*u)
		if err != nil {
			return err
		}
		if want := SrcID(p); *id != "" && *id != want {
			return fmt.Errorf("%w: a link does not match its src_id", ErrFormat)
		}
		*u, *id = p, SrcID(p)
		return nil
	}
	for i := range f.Titles {
		t := &f.Titles[i]
		if err := dec(&t.URL, &t.SrcID); err != nil {
			return fmt.Errorf("%q: %w", t.Name, err)
		}
		for si := range t.Seasons {
			for ei := range t.Seasons[si].Episodes {
				e := &t.Seasons[si].Episodes[ei]
				if err := dec(&e.URL, &e.SrcID); err != nil {
					return fmt.Errorf("%q: %w", t.Name, err)
				}
			}
		}
	}
	f.decrypted = true
	return nil
}
