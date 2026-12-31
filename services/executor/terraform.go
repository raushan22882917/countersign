package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
)

// Terraform talks to HCP Terraform. It applies runs that already have a plan;
// it never makes a plan itself.
type Terraform struct{ *client }

func newTerraform(base string, c AccountCfg) (*Terraform, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	return &Terraform{newClient("HCP Terraform", base, c.TokenFile, map[string]string{"Accept": "application/vnd.api+json"})}, nil
}

func (t *Terraform) Check(ctx context.Context) error {
	_, err := t.call(ctx, http.MethodGet, "/account/details", nil, nil)
	return err
}

var tfID = regexp.MustCompile(`^(plan|ws)-[A-Za-z0-9]+$`)

type tfRef struct {
	Data struct{ ID string }
}

type tfWorkspace struct {
	Data struct {
		ID         string
		Attributes struct {
			Name      string
			Locked    bool
			Resources int    `json:"resource-count"`
			Mode      string `json:"execution-mode"`
			Created   string `json:"created-at"`
		}
		Relationships struct{ Organization tfRef }
	}
}

func (t *Terraform) workspace(ctx context.Context, id string) (w tfWorkspace, err error) {
	_, err = t.call(ctx, http.MethodGet, "/workspaces/"+id, nil, &w)
	if err == nil && (w.Data.ID != id || w.Data.Attributes.Name == "") {
		err = errors.New("HCP Terraform sent an answer that could not be read")
	}
	return
}

func (t *Terraform) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	yes := map[bool]string{true: "yes", false: "no"}
	switch op {
	case "terraform.workspace.lock", "terraform.workspace.delete":
		w, err := t.workspace(ctx, p["workspace_id"])
		if err != nil {
			return nil, err
		}
		a := w.Data.Attributes
		if a.Locked && op == "terraform.workspace.lock" {
			return nil, errors.New("this workspace is already locked")
		}
		return map[string]string{"Name": a.Name, "Organisation": orNone(w.Data.Relationships.Organization.Data.ID), "Locked": yes[a.Locked],
			"Things it manages": fmt.Sprint(a.Resources), "Runs in": orNone(a.Mode), "Created": orNone(a.Created)}, nil
	case "terraform.run.apply":
		var r struct {
			Data struct {
				ID         string
				Attributes struct {
					Status, Message string
					Destroy         bool   `json:"is-destroy"`
					Created         string `json:"created-at"`
					Actions         struct {
						Confirmable bool `json:"is-confirmable"`
					}
				}
				Relationships struct{ Plan, Workspace tfRef }
			}
		}
		if _, err := t.call(ctx, http.MethodGet, "/runs/"+p["run_id"], nil, &r); err != nil {
			return nil, err
		}
		a, rel := r.Data.Attributes, r.Data.Relationships
		if r.Data.ID != p["run_id"] || !tfID.MatchString(rel.Plan.Data.ID) || !tfID.MatchString(rel.Workspace.Data.ID) {
			return nil, errors.New("HCP Terraform sent an answer that could not be read")
		}
		if !a.Actions.Confirmable {
			return nil, fmt.Errorf("this run is not waiting for confirmation (%s)", orNone(a.Status))
		}
		var plan struct {
			Data struct {
				Attributes struct {
					Status  string
					Add     *int `json:"resource-additions"`
					Change  *int `json:"resource-changes"`
					Destroy *int `json:"resource-destructions"`
				}
			}
		}
		if _, err := t.call(ctx, http.MethodGet, "/plans/"+rel.Plan.Data.ID, nil, &plan); err != nil {
			return nil, err
		}
		n := plan.Data.Attributes
		if n.Status != "finished" || n.Add == nil || n.Change == nil || n.Destroy == nil {
			return nil, errors.New("this run's plan could not be read")
		}
		w, err := t.workspace(ctx, rel.Workspace.Data.ID)
		if err != nil {
			return nil, err
		}
		org := w.Data.Relationships.Organization.Data.ID
		return map[string]string{"Workspace": w.Data.Attributes.Name, "Organisation": orNone(org), "Adds": fmt.Sprint(*n.Add), "Changes": fmt.Sprint(*n.Change), "Destroys": fmt.Sprint(*n.Destroy),
			"Destroys everything": yes[a.Destroy], "Message": orNone(a.Message), "Created": orNone(a.Created),
			"Read the plan at": "https://app.terraform.io/app/" + org + "/workspaces/" + w.Data.Attributes.Name + "/runs/" + r.Data.ID}, nil
	}
	return nil, errors.New("operation not supported")
}

func (t *Terraform) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	switch op {
	case "terraform.run.apply":
		// HCP Terraform refuses with 409 if the run is no longer waiting.
		if _, err := t.call(ctx, http.MethodPost, "/runs/"+p["run_id"]+"/actions/apply", nil, nil); err != nil {
			return "", err
		}
		return "HCP Terraform accepted the run. Follow it there to see whether it finishes", nil
	case "terraform.workspace.lock":
		var w tfWorkspace
		if _, err := t.call(ctx, http.MethodPost, "/workspaces/"+p["workspace_id"]+"/actions/lock", nil, &w); err != nil {
			return "", err
		}
		if !w.Data.Attributes.Locked {
			return "", fmt.Errorf("%w: HCP Terraform did not confirm the lock", errUnknown)
		}
		return "Workspace locked", nil
	case "terraform.workspace.delete":
		if _, err := t.call(ctx, http.MethodPost, "/workspaces/"+p["workspace_id"]+"/actions/safe-delete", nil, nil); err != nil {
			return "", err
		}
		return "Workspace deleted", nil
	}
	return "", errors.New("operation not supported")
}
