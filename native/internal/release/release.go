package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

const Installer = "Dashboardio-Setup.exe"
const MaxBytes = 128 << 20

//go:embed public.key
var publicKey string

func PublicKey() ed25519.PublicKey {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	return key
}

var versionRE = regexp.MustCompile(`^v(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$`)

func Version(tag string) (uint64, error) {
	parts := versionRE.FindStringSubmatch(tag)
	if parts == nil {
		return 0, errors.New("expected vMAJOR.MINOR.PATCH")
	}
	var n uint64
	for _, part := range parts[1:] {
		v, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return 0, err
		}
		n = n<<16 | v
	}
	return n, nil
}

type Manifest struct {
	Tag       string `json:"version"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

func (m Manifest) Message() []byte {
	return []byte(fmt.Sprintf("Dashboardio/windows-x64/%s\n%s\n%s\n", Installer, m.Tag, m.SHA256))
}

func (m Manifest) Verify(key ed25519.PublicKey, current string) (bool, error) {
	prev, err := Version(current)
	if err != nil {
		return false, err
	}
	next, err := Version(m.Tag)
	if err != nil {
		return false, err
	}
	digest, err := hex.DecodeString(m.SHA256)
	if err != nil || len(digest) != sha256.Size {
		return false, errors.New("invalid installer digest")
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, m.Message(), sig) {
		return false, errors.New("invalid update signature")
	}
	return next > prev, nil
}

func CopyHash(dst io.Writer, src io.Reader) (string, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, MaxBytes+1))
	if err != nil {
		return "", err
	}
	if n == 0 || n > MaxBytes {
		return "", errors.New("invalid installer size")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
