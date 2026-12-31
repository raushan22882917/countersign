package core

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

type Approval struct {
	Person    string    `json:"person"`
	Verdict   string    `json:"verdict"`
	Assertion Assertion `json:"assertion"`
}

// TrustedKey is an approver key the executor's own operator has accepted.
type TrustedKey struct {
	Person       string   `json:"person"`
	Name         string   `json:"name"`
	CredentialID string   `json:"credential_id"`
	PublicKey    string   `json:"public_key"`
	Groups       []string `json:"groups"`
}

// Rule is the executor's local minimum. The control server can ask for more
// approvals than this, never fewer.
type Rule struct {
	MinApprovals int64    `json:"min_approvals"`
	Groups       []string `json:"groups"`
}

// Authorize is the decision that protects the credential. It uses only local
// configuration and signatures, and trusts nothing the control server claims.
func Authorize(e Envelope, digest string, approvals []Approval, keys []TrustedKey, rule Rule, site Site, now time.Time) error {
	by, err := time.Parse(time.RFC3339, e.ExecuteBy)
	if err != nil || !now.Before(by) {
		return errors.New("the approval has expired")
	}
	need := max(e.Approvals, rule.MinApprovals, 1)
	people := map[string]bool{}
	var last error
	for _, a := range approvals {
		if a.Verdict != VerdictApprove {
			continue
		}
		i := slices.IndexFunc(keys, func(k TrustedKey) bool {
			return k.CredentialID == a.Assertion.CredentialID && k.Person == a.Person
		})
		if i < 0 {
			last = errors.New("an approval used a key this executor does not trust")
			continue
		}
		k := keys[i]
		if k.Person == e.Requester.Person {
			last = errors.New("the requester cannot approve their own request")
			continue
		}
		if !overlap(k.Groups, rule.Groups) || !overlap(k.Groups, e.Groups) {
			last = fmt.Errorf("%s is not in a group that can approve this", k.Name)
			continue
		}
		if err := CheckAssertion(k.PublicKey, a.Assertion, VerdictApprove, digest, site); err != nil {
			last = err
			continue
		}
		people[k.Person] = true
	}
	if int64(len(people)) < need {
		if last != nil {
			return fmt.Errorf("%d of %d approvals are valid: %w", len(people), need, last)
		}
		return fmt.Errorf("%d of %d approvals are valid", len(people), need)
	}
	return nil
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(x string) bool { return slices.Contains(b, x) })
}
