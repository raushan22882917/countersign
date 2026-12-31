// Package catalog holds the fixed list of operations the platform understands.
// The same JSON file is compiled into the control server, the executor and the
// approval page, so none of them has to trust another for its meaning.
package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

//go:embed catalog.json
var Raw []byte

type Parameter struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Pattern string `json:"pattern"`
	Example string `json:"example"`
	re      *regexp.Regexp
}

type Operation struct {
	Version    int64       `json:"version"`
	Provider   string      `json:"provider"`
	Title      string      `json:"title"`
	Effect     string      `json:"effect"`
	Reversible bool        `json:"reversible"`
	Parameters []Parameter `json:"parameters"`
}

var All = load()

func load() map[string]Operation {
	var m map[string]Operation
	if err := json.Unmarshal(Raw, &m); err != nil {
		panic(err)
	}
	for _, op := range m {
		for i := range op.Parameters {
			op.Parameters[i].re = regexp.MustCompile(op.Parameters[i].Pattern)
		}
	}
	return m
}

// Validate requires exactly the declared parameters, each matching its pattern.
func Validate(opType string, params map[string]string) (Operation, error) {
	op, ok := All[opType]
	if !ok {
		return op, fmt.Errorf("unknown operation %q", opType)
	}
	for _, p := range op.Parameters {
		v, ok := params[p.Name]
		if !ok {
			return op, fmt.Errorf("missing parameter %q", p.Name)
		}
		// "..", which would change the meaning of a URL path, is never valid.
		if strings.HasSuffix(v, "\n") || !p.re.MatchString(v) || strings.Contains(v, "..") {
			return op, fmt.Errorf("parameter %q is not valid", p.Name)
		}
	}
	if len(params) != len(op.Parameters) {
		return op, fmt.Errorf("unexpected extra parameter")
	}
	return op, nil
}
