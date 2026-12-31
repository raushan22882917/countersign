package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// Provider performs catalogue operations on one connected account.
//
// Inspect reads facts about the target. Approvers see those facts, and the
// executor reads them again right before running: any difference stops the
// operation. Return only facts that matter and do not change on their own.
type Provider interface {
	Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error)
	Execute(ctx context.Context, op string, p map[string]string) (string, error)
}

// errUnknown marks an outcome that cannot be determined from here.
var errUnknown = errors.New("outcome unknown")

func openProvider(c AccountCfg, dir string) (Provider, error) {
	switch c.Provider {
	case "sandbox":
		return openSandbox(dir)
	case "github":
		if len(c.Repositories) == 0 {
			return nil, errors.New("a GitHub account needs a list of repositories")
		}
		return newGitHub(githubBase, c.TokenFile, c.Repositories), nil
	case "aws":
		return newAWS(c.AccountID, c.CredentialsFile)
	case "stripe":
		return newStripe("https://api.stripe.com", c)
	case "postgres", "mysql":
		return newDatabase(c)
	case "mongodb":
		return newMongo(c)
	case "kubernetes":
		return newKubernetes(c)
	case "slackworkspace":
		return newSlack("https://slack.com/api", c)
	case "notion":
		return newNotion("https://api.notion.com", c)
	case "salesforce":
		return newSalesforce(c)
	case "dockerhub":
		return newDockerHub(c)
	case "zohobooks":
		return newZoho(c)
	case "xero":
		return newXero(c)
	case "quickbooks":
		return newQuickBooks(c, dir)
	case "canva":
		return newCanva(c, dir)
	case "openai":
		return newOpenAI(c)
	case "anthropic":
		return newAnthropic(c)
	case "bamboohr":
		return newBambooHR(c)
	case "razorpay":
		return newRazorpay("https://api.razorpay.com", c)
	case "paypal":
		return newPayPal(c)
	case "okta":
		return newOkta(c)
	case "entra":
		return newEntra(c)
	case "googleworkspace":
		return newWorkspace(c)
	case "terraform":
		return newTerraform("https://app.terraform.io/api/v2", c)
	case "railway":
		if c.TokenFile == "" {
			return nil, errors.New("token_file is missing")
		}
		return newRailway("https://backboard.railway.com/graphql/v2", c.TokenFile), nil
	}
	if s, ok := services[c.Provider]; ok {
		return newREST(s, c)
	}
	return nil, fmt.Errorf("unknown provider %q", c.Provider)
}

// Sandbox is a practice provider backed by one local file.
type Sandbox struct {
	mu   sync.Mutex
	path string
}

type sandboxState struct {
	Databases map[string]struct {
		SizeGB int    `json:"size_gb"`
		UsedBy string `json:"used_by"`
	} `json:"databases"`
	Services map[string]string `json:"services"`
}

const sandboxSeed = `{"databases":{"orders-test":{"size_gb":12,"used_by":"checkout"},"reports-old":{"size_gb":3,"used_by":"nothing"},"customers-test":{"size_gb":48,"used_by":"checkout, support"}},"services":{"checkout":"2.3.1","support":"1.8.0"}}`

func openSandbox(dir string) (*Sandbox, error) {
	s := &Sandbox{path: filepath.Join(dir, "sandbox.json")}
	if _, err := os.Stat(s.path); errors.Is(err, os.ErrNotExist) {
		return s, writeFile(s.path, []byte(sandboxSeed))
	}
	return s, nil
}

func (s *Sandbox) load() (st sandboxState, err error) {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(b, &st)
}

func (s *Sandbox) Inspect(_ context.Context, op string, p map[string]string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return nil, err
	}
	switch op {
	case "demo.database.delete":
		if d, ok := st.Databases[p["database"]]; ok {
			return map[string]string{"Size": strconv.Itoa(d.SizeGB) + " GB", "Used by": d.UsedBy}, nil
		}
		return nil, fmt.Errorf("there is no sandbox database named %q", p["database"])
	case "demo.service.deploy":
		if v, ok := st.Services[p["service"]]; ok {
			return map[string]string{"Current version": v}, nil
		}
		return nil, fmt.Errorf("there is no sandbox service named %q", p["service"])
	}
	return nil, errors.New("operation not supported")
}

func (s *Sandbox) Execute(_ context.Context, op string, p map[string]string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return "", err
	}
	msg := ""
	switch op {
	case "demo.database.delete":
		delete(st.Databases, p["database"])
		msg = "Deleted sandbox database " + p["database"]
	case "demo.service.deploy":
		st.Services[p["service"]] = p["version"]
		msg = "Deployed " + p["service"] + " " + p["version"]
	default:
		return "", errors.New("operation not supported")
	}
	b, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	return msg, writeFile(s.path, b)
}
