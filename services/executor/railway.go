package main

import (
	"context"
	"errors"
	"fmt"
)

// Railway uses a project token, which reaches one environment of one project.
type Railway struct{ *client }

func newRailway(base, tokenFile string) *Railway {
	c := newClient("Railway", base, tokenFile, nil)
	c.keyHeader = "Project-Access-Token"
	return &Railway{c}
}

// query sends GraphQL. Railway reports failures inside a 200 answer, and a
// failed change does not prove that nothing happened.
func (r *Railway) query(ctx context.Context, q string, vars map[string]any, out any, change bool) error {
	res := struct {
		Data   any
		Errors []struct{ Message string }
	}{Data: out}
	if _, err := r.send(ctx, "POST", "", map[string]any{"query": q, "variables": vars}, &res, change); err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		if change {
			return fmt.Errorf("%w: Railway reported an error", errUnknown)
		}
		return errors.New("Railway refused: " + res.Errors[0].Message)
	}
	return nil
}

type railwayPlace struct {
	ProjectID     string `json:"projectId"`
	EnvironmentID string `json:"environmentId"`
	Project       struct{ Name string }
	Environment   struct{ Name string }
}

func (r *Railway) place(ctx context.Context) (railwayPlace, error) {
	var out struct{ ProjectToken railwayPlace }
	err := r.query(ctx, "query{projectToken{projectId environmentId project{name} environment{name}}}", nil, &out, false)
	if err == nil && (out.ProjectToken.EnvironmentID == "" || out.ProjectToken.ProjectID == "") {
		err = errors.New("Railway did not say which environment this key belongs to")
	}
	return out.ProjectToken, err
}

func (r *Railway) Check(ctx context.Context) error {
	_, err := r.place(ctx)
	return err
}

func (r *Railway) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	if op != "railway.service.delete" {
		return nil, errors.New("operation not supported")
	}
	at, err := r.place(ctx)
	if err != nil {
		return nil, err
	}
	var out struct {
		ServiceInstance *struct{ ServiceName, ServiceID, EnvironmentID, CreatedAt string }
	}
	if err := r.query(ctx, "query($e:String!,$s:String!){serviceInstance(environmentId:$e,serviceId:$s){serviceName serviceId environmentId createdAt}}",
		map[string]any{"e": at.EnvironmentID, "s": p["service_id"]}, &out, false); err != nil {
		return nil, err
	}
	s := out.ServiceInstance
	if s == nil || s.ServiceID != p["service_id"] || s.EnvironmentID != at.EnvironmentID {
		return nil, errors.New("this service is not in the connected environment")
	}
	return map[string]string{"Name": s.ServiceName, "Project": at.Project.Name, "Project ID": at.ProjectID,
		"Environment": at.Environment.Name, "Environment ID": at.EnvironmentID, "Created": s.CreatedAt}, nil
}

func (r *Railway) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	if op != "railway.service.delete" {
		return "", errors.New("operation not supported")
	}
	// Without an environment Railway deletes the service everywhere, so never omit it.
	at, err := r.place(ctx)
	if err != nil {
		return "", err
	}
	var out struct{ ServiceDelete bool }
	if err := r.query(ctx, "mutation($e:String!,$s:String!){serviceDelete(environmentId:$e,id:$s)}",
		map[string]any{"e": at.EnvironmentID, "s": p["service_id"]}, &out, true); err != nil {
		return "", err
	}
	if !out.ServiceDelete {
		return "", fmt.Errorf("%w: Railway did not confirm the deletion", errUnknown)
	}
	return "Service deleted from " + at.Environment.Name, nil
}
