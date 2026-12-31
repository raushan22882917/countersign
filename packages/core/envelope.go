package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"countersign/packages/catalog"
)

const EnvelopeVersion = 1

type Requester struct {
	Person     string `json:"person"`
	PersonName string `json:"person_name"`
	Agent      string `json:"agent"`
	AgentName  string `json:"agent_name"`
}

// Envelope is the exact operation. Approvers sign its digest, so changing any
// field makes every approval worthless.
type Envelope struct {
	V             int64             `json:"v"`
	Org           string            `json:"org"`
	Executor      string            `json:"executor"`
	Type          string            `json:"type"`
	TypeVersion   int64             `json:"type_version"`
	Account       string            `json:"account"`
	Parameters    map[string]string `json:"parameters"`
	Target        map[string]string `json:"target"` // facts read by the executor; read again before running
	Requester     Requester         `json:"requester"`
	Justification string            `json:"justification"`
	PolicyVersion string            `json:"policy_version"`
	Approvals     int64             `json:"approvals_required"`
	Groups        []string          `json:"approver_groups"`
	Nonce         string            `json:"nonce"`
	CreatedAt     string            `json:"created_at"`
	DecideBy      string            `json:"decide_by"`
	ExecuteBy     string            `json:"execute_by"`
}

func (e Envelope) Seal() (raw []byte, digest string, err error) {
	if raw, err = Canonical(e); err != nil {
		return nil, "", err
	}
	return raw, Digest(raw), nil
}

func Digest(raw []byte) string {
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// OpenEnvelope accepts only bytes that are already canonical, contain no unknown
// field, and describe a valid catalogue operation.
func OpenEnvelope(raw []byte) (Envelope, string, error) {
	var e Envelope
	canon, err := Canonicalize(raw)
	if err != nil {
		return e, "", err
	}
	if !bytes.Equal(canon, raw) {
		return e, "", errors.New("envelope is not in canonical form")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&e); err != nil {
		return e, "", err
	}
	// Re-sealing catches missing fields and Go's case-insensitive field matching.
	again, _, err := e.Seal()
	if err != nil || !bytes.Equal(again, raw) {
		return e, "", errors.New("envelope has missing or altered fields")
	}
	if e.V != EnvelopeVersion {
		return e, "", fmt.Errorf("unsupported envelope version %d", e.V)
	}
	op, err := catalog.Validate(e.Type, e.Parameters)
	if err != nil {
		return e, "", err
	}
	if op.Version != e.TypeVersion {
		return e, "", errors.New("operation version does not match")
	}
	return e, Digest(raw), nil
}

func Stamp(t time.Time) string { return t.UTC().Truncate(time.Second).Format(time.RFC3339) }

// Receipt is signed by the executor after it acts, or refuses to.
type Receipt struct {
	RequestID  string `json:"request_id"`
	Digest     string `json:"digest"`
	State      string `json:"state"` // succeeded, failed, refused, unknown
	Detail     string `json:"detail"`
	FinishedAt string `json:"finished_at"`
}

// ExecutorMessage is what an executor signs on every call to the control server.
// JoinMessage is signed by a computer that registers itself, to show it holds the private key.
func JoinMessage(code, publicKey string) []byte {
	return []byte("countersign/v1/join\n" + code + "\n" + publicKey)
}

func ExecutorMessage(method, uri, timestamp, nonce string, body []byte) []byte {
	return []byte("countersign/v1/executor\n" + method + "\n" + uri + "\n" + timestamp + "\n" + nonce + "\n" + Digest(body))
}
