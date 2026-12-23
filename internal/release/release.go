// Package release signs and checks htfi releases. An offline root key certifies a yearly release key and signs the revocation list; the release key signs each release's file list.
package release

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type File struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Manifest struct {
	Version string    `json:"version"`
	Created time.Time `json:"created"`
	Files   []File    `json:"files"`
}

// Cert lets a release key sign until NotAfter.
type Cert struct {
	ID       string    `json:"id"`
	Key      []byte    `json:"key"`
	NotAfter time.Time `json:"not_after"`
}

// Revocations lists release keys that no longer count. Serial only grows, and a client refuses a list older than one it has seen.
type Revocations struct {
	Serial  int64    `json:"serial"`
	Revoked []string `json:"revoked"`
}

// Signed is a payload with a signature over its exact bytes.
type Signed struct {
	Payload []byte `json:"payload"`
	Sig     []byte `json:"sig"`
}

// Bundle is manifest.json, published next to the files of a release.
type Bundle struct {
	Cert        Signed `json:"cert"`
	Revocations Signed `json:"revocations"`
	Manifest    Signed `json:"manifest"`
}

const (
	KindCert        = "htfi release cert v1\n"
	KindRevocations = "htfi release revocations v1\n"
	KindManifest    = "htfi release manifest v1\n"
)

func Sign(kind string, key ed25519.PrivateKey, v any) (Signed, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return Signed{}, err
	}
	return Signed{b, ed25519.Sign(key, append([]byte(kind), b...))}, nil
}

func (s Signed) open(kind string, key ed25519.PublicKey, v any) error {
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, append([]byte(kind), s.Payload...), s.Sig) {
		return errors.New("bad signature on the " + strings.Fields(kind)[2])
	}
	return json.Unmarshal(s.Payload, v)
}

func ParseKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("not an Ed25519 public key")
	}
	return b, nil
}

// OpenRevocations checks a revocation list against the root key.
func OpenRevocations(root ed25519.PublicKey, s Signed) (*Revocations, error) {
	var r Revocations
	return &r, s.open(KindRevocations, root, &r)
}

// Verify checks a bundle from the root key down. seen is the highest revocation serial this client has accepted.
func Verify(root ed25519.PublicKey, raw []byte, seen int64, now time.Time) (*Manifest, int64, error) {
	var b Bundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, 0, errors.New("the release manifest isn't signed or is malformed")
	}
	var c Cert
	if err := b.Cert.open(KindCert, root, &c); err != nil {
		return nil, 0, err
	}
	rev, err := OpenRevocations(root, b.Revocations)
	if err != nil {
		return nil, 0, err
	}
	if rev.Serial < seen {
		return nil, 0, errors.New("the release carries an older revocation list than one already seen")
	}
	if slices.Contains(rev.Revoked, c.ID) {
		return nil, rev.Serial, errors.New("the release was signed with a revoked key")
	}
	if now.After(c.NotAfter) {
		return nil, rev.Serial, errors.New("the key that signed this release has expired")
	}
	var m Manifest
	if err := b.Manifest.open(KindManifest, c.Key, &m); err != nil {
		return nil, rev.Serial, err
	}
	if _, err := parse(m.Version); err != nil {
		return nil, rev.Serial, err
	}
	return &m, rev.Serial, nil
}

func (m *Manifest) File(name string) (File, bool) {
	i := slices.IndexFunc(m.Files, func(f File) bool { return f.Name == name })
	if i < 0 {
		return File{}, false
	}
	return m.Files[i], true
}

func parse(v string) ([3]int, error) {
	var out [3]int
	p := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(p) != 3 || !strings.HasPrefix(v, "v") {
		return out, fmt.Errorf("%q isn't a version like v1.2.3", v)
	}
	for i, s := range p {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || strconv.Itoa(n) != s {
			return out, fmt.Errorf("%q isn't a version like v1.2.3", v)
		}
		out[i] = n
	}
	return out, nil
}

// Compare orders two versions: negative when a is older than b.
func Compare(a, b string) (int, error) {
	x, err := parse(a)
	if err != nil {
		return 0, err
	}
	y, err := parse(b)
	if err != nil {
		return 0, err
	}
	return slices.Compare(x[:], y[:]), nil
}
