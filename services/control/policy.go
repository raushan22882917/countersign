package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/types"

	"countersign/packages/catalog"
)

type Policy struct {
	Text    string
	Version string
	Rules   []PolicyRule
	set     *cedar.PolicySet
}

// PolicyRule is one statement of the policy file, in the order it was written.
type PolicyRule struct {
	Name      string   `json:"name"`
	Effect    string   `json:"effect"`
	Approvals int64    `json:"approvals"`
	Groups    []string `json:"groups"`
	Text      string   `json:"text"`
	line      int
}

type Rule struct {
	Name      string   `json:"name"`
	Approvals int64    `json:"approvals"`
	Groups    []string `json:"groups"`
}

func LoadPolicy(path string) (*Policy, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	set, err := cedar.NewPolicySetFromBytes(path, b)
	if err != nil {
		return nil, fmt.Errorf("policy file: %w", err)
	}
	rules := []PolicyRule{}
	for id, p := range set.All() {
		out := PolicyRule{Name: string(p.Annotations()["id"]), Effect: "forbid", Groups: []string{}, Text: string(p.MarshalCedar()), line: p.Position().Offset}
		if p.Effect() == cedar.Permit {
			r, err := ruleOf(p)
			if err != nil {
				return nil, fmt.Errorf("policy %s: %w", id, err)
			}
			out.Effect, out.Approvals, out.Groups = "permit", r.Approvals, r.Groups
		}
		rules = append(rules, out)
	}
	slices.SortFunc(rules, func(a, b PolicyRule) int { return a.line - b.line })
	h := sha256.Sum256(b)
	return &Policy{string(b), "sha256:" + hex.EncodeToString(h[:8]), rules, set}, nil
}

func ruleOf(p *cedar.Policy) (Rule, error) {
	a := p.Annotations()
	n, err := strconv.ParseInt(string(a["approvals"]), 10, 64)
	if err != nil || n < 1 {
		return Rule{}, fmt.Errorf("@approvals must be a number of at least 1")
	}
	if a["groups"] == "" {
		return Rule{}, fmt.Errorf("@groups is missing")
	}
	return Rule{string(a["id"]), n, strings.Split(string(a["groups"]), ",")}, nil
}

// Evaluate returns the strictest matching rule, or false if the policy refuses.
func (p *Policy) Evaluate(c *Caller, opType, account string, op catalog.Operation, params map[string]string) (Rule, bool) {
	pm := types.RecordMap{}
	for k, v := range params {
		pm[types.String(k)] = types.String(v)
	}
	kind, id := "Person", c.ID
	if c.Kind == "agent" {
		kind = "Agent"
	}
	decision, diag := cedar.Authorize(p.set, types.EntityMap{}, cedar.Request{
		Principal: types.NewEntityUID(types.EntityType(kind), types.String(id)),
		Action:    types.NewEntityUID("Action", types.String(opType)),
		Resource:  types.NewEntityUID("Account", types.String(account)),
		Context: types.NewRecord(types.RecordMap{
			"provider": types.String(op.Provider), "reversible": types.Boolean(op.Reversible), "parameters": types.NewRecord(pm)}),
	})
	// A rule that fails to evaluate might have been a forbid, so refuse.
	if decision != cedar.Allow || len(diag.Errors) > 0 {
		return Rule{}, false
	}
	var best Rule
	for _, r := range diag.Reasons {
		if x, err := ruleOf(p.set.Get(r.PolicyID)); err == nil && x.Approvals > best.Approvals {
			best = x
		}
	}
	return best, best.Approvals > 0
}
