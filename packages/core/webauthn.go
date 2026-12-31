package core

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
)

var B64 = base64.RawURLEncoding

// Purposes. Each has its own challenge prefix, so a signature made to sign in can
// never be reused as an approval, and a denial can never be reused as an approval.
const (
	PurposeEnrol   = "enrol"
	PurposeSignIn  = "signin"
	VerdictApprove = "approve"
	VerdictDeny    = "deny"
	VerdictReport  = "report"
)

func Challenge(purpose, value string) []byte {
	h := sha256.Sum256([]byte("countersign/v1/" + purpose + "\n" + value))
	return h[:]
}

type Site struct {
	Origin string `json:"origin"`
	RPID   string `json:"rp_id"`
}

type Assertion struct {
	CredentialID      string `json:"credential_id"`
	AuthenticatorData string `json:"authenticator_data"`
	ClientDataJSON    string `json:"client_data_json"`
	Signature         string `json:"signature"`
}

// KeyFingerprint identifies one approval key belonging to one person. The
// approval page shows it and the executor operator types it in, so the control
// server cannot swap the key in between.
func KeyFingerprint(person, credentialID, publicKey string) string {
	h := sha256.Sum256([]byte("countersign/v1/key\n" + person + "\n" + credentialID + "\n" + publicKey))
	return hex.EncodeToString(h[:])
}

func checkClientData(b64, wantType string, challenge []byte, site Site) ([]byte, error) {
	raw, err := B64.DecodeString(b64)
	if err != nil {
		return nil, errors.New("client data is not valid base64")
	}
	var c struct {
		Type        string `json:"type"`
		Challenge   string `json:"challenge"`
		Origin      string `json:"origin"`
		CrossOrigin bool   `json:"crossOrigin"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, errors.New("client data is not valid JSON")
	}
	got, err := B64.DecodeString(c.Challenge)
	switch {
	case c.Type != wantType:
		return nil, errors.New("wrong ceremony type")
	case err != nil || subtle.ConstantTimeCompare(got, challenge) != 1:
		return nil, errors.New("signature is for something else")
	case c.Origin != site.Origin:
		return nil, errors.New("signature was made on another site")
	case c.CrossOrigin:
		return nil, errors.New("signature was made inside another site")
	}
	return raw, nil
}

func checkAuthData(auth []byte, site Site) error {
	if len(auth) < 37 {
		return errors.New("authenticator data is too short")
	}
	rp := sha256.Sum256([]byte(site.RPID))
	if !bytes.Equal(auth[:32], rp[:]) {
		return errors.New("passkey belongs to another site")
	}
	if auth[32]&0x01 == 0 || auth[32]&0x04 == 0 {
		return errors.New("the person was not verified by their device")
	}
	return nil
}

func parseKey(publicKey string) (crypto.PublicKey, error) {
	der, err := B64.DecodeString(publicKey)
	if err != nil {
		return nil, errors.New("public key is not valid base64")
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, errors.New("public key is not valid")
	}
	switch p := k.(type) {
	case *ecdsa.PublicKey:
		if p.Curve == elliptic.P256() {
			return p, nil
		}
	case *rsa.PublicKey:
		if p.N.BitLen() >= 2048 {
			return p, nil
		}
	}
	return nil, errors.New("unsupported key type")
}

// CheckEnrolment validates a new passkey (no attestation is requested).
func CheckEnrolment(publicKey string, a Assertion, nonce string, site Site) error {
	if _, err := checkClientData(a.ClientDataJSON, "webauthn.create", Challenge(PurposeEnrol, nonce), site); err != nil {
		return err
	}
	auth, err := B64.DecodeString(a.AuthenticatorData)
	if err != nil {
		return errors.New("authenticator data is not valid base64")
	}
	if err := checkAuthData(auth, site); err != nil {
		return err
	}
	if auth[32]&0x40 == 0 || len(auth) < 55 {
		return errors.New("no credential in enrolment")
	}
	n := int(binary.BigEndian.Uint16(auth[53:55]))
	if n == 0 || len(auth) < 55+n || B64.EncodeToString(auth[55:55+n]) != a.CredentialID {
		return errors.New("credential does not match")
	}
	_, err = parseKey(publicKey)
	return err
}

// CheckAssertion verifies a passkey signature over Challenge(purpose, value).
func CheckAssertion(publicKey string, a Assertion, purpose, value string, site Site) error {
	client, err := checkClientData(a.ClientDataJSON, "webauthn.get", Challenge(purpose, value), site)
	if err != nil {
		return err
	}
	auth, err := B64.DecodeString(a.AuthenticatorData)
	if err != nil {
		return errors.New("authenticator data is not valid base64")
	}
	if err := checkAuthData(auth, site); err != nil {
		return err
	}
	sig, err := B64.DecodeString(a.Signature)
	if err != nil {
		return errors.New("signature is not valid base64")
	}
	key, err := parseKey(publicKey)
	if err != nil {
		return err
	}
	ch := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, auth...), ch[:]...))
	ok := false
	switch k := key.(type) {
	case *ecdsa.PublicKey:
		ok = ecdsa.VerifyASN1(k, digest[:], sig)
	case *rsa.PublicKey:
		ok = rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sig) == nil
	}
	if !ok {
		return errors.New("signature is not valid")
	}
	return nil
}
