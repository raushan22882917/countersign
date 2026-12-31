// Package softkey is a software passkey for automated tests. It is never
// imported by the control server or the executor.
package softkey

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"

	"countersign/packages/core"
)

type Key struct {
	priv      *ecdsa.PrivateKey
	id        []byte
	Site      core.Site
	PublicKey string
}

func New(site core.Site) *Key {
	p, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&p.PublicKey)
	id := make([]byte, 16)
	rand.Read(id)
	return &Key{p, id, site, core.B64.EncodeToString(der)}
}

func (k *Key) ID() string { return core.B64.EncodeToString(k.id) }

func (k *Key) client(kind, purpose, value string) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "origin": k.Site.Origin, "crossOrigin": false,
		"challenge": core.B64.EncodeToString(core.Challenge(purpose, value))})
	return b
}

func (k *Key) Enrol(nonce string) core.Assertion {
	rp := sha256.Sum256([]byte(k.Site.RPID))
	auth := append(rp[:], 0x45, 0, 0, 0, 0)
	auth = append(auth, make([]byte, 16)...)
	auth = append(auth, 0, byte(len(k.id)))
	auth = append(auth, k.id...)
	return core.Assertion{CredentialID: k.ID(), AuthenticatorData: core.B64.EncodeToString(auth),
		ClientDataJSON: core.B64.EncodeToString(k.client("webauthn.create", core.PurposeEnrol, nonce))}
}

func (k *Key) Sign(purpose, value string) core.Assertion {
	rp := sha256.Sum256([]byte(k.Site.RPID))
	auth := append(rp[:], 0x05, 0, 0, 0, 0)
	cd := k.client("webauthn.get", purpose, value)
	ch := sha256.Sum256(cd)
	d := sha256.Sum256(append(append([]byte{}, auth...), ch[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, k.priv, d[:])
	return core.Assertion{CredentialID: k.ID(), AuthenticatorData: core.B64.EncodeToString(auth),
		ClientDataJSON: core.B64.EncodeToString(cd), Signature: core.B64.EncodeToString(sig)}
}
