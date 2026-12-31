package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

func TestGitHubAdapter(t *testing.T) {
	status := 204
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.EscapedPath())
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method != "GET":
			w.WriteHeader(status)
		case strings.HasSuffix(r.URL.Path, "/protection"):
			w.Write([]byte(`{"required_pull_request_reviews":{"required_approving_review_count":2},"enforce_admins":{"enabled":true}}`))
		case strings.HasSuffix(r.URL.Path, "/permission"):
			w.WriteHeader(404)
		case strings.HasPrefix(r.URL.Path, "/users/"):
			w.Write([]byte(`{"id":7}`))
		default:
			w.Write([]byte(`{"id":42,"full_name":"acme/pay","visibility":"private"}`))
		}
	}))
	defer srv.Close()
	f := t.TempDir() + "/token"
	os.WriteFile(f, []byte("test-token\n"), 0o600)
	g, ctx := newGitHub(srv.URL, f, []string{"Acme/pay"}), context.Background()
	p := map[string]string{"owner": "acme", "repo": "pay", "branch": "release/1"}
	facts, err := g.Inspect(ctx, "github.branch_protection.remove", p)
	if err != nil || facts["Required reviews"] != "2" || facts["Applies to admins"] != "yes" || facts["Repository ID"] != "42" {
		t.Fatal(facts, err)
	}
	if _, err := g.Execute(ctx, "github.branch_protection.remove", p); err != nil {
		t.Fatal(err)
	}
	if last := calls[len(calls)-1]; last != "DELETE /repos/acme/pay/branches/release%2F1/protection" {
		t.Fatal(last)
	}
	a := map[string]string{"owner": "acme", "repo": "pay", "username": "octo"}
	if facts, err = g.Inspect(ctx, "github.repository.add_admin", a); err != nil || facts["Current access"] != "none" {
		t.Fatal(facts, err)
	}
	n := len(calls)
	other := map[string]string{"owner": "acme", "repo": "payroll", "username": "octo"}
	if _, err := g.Inspect(ctx, "github.repository.add_admin", other); err == nil {
		t.Fatal("read a repository that is not listed")
	}
	if _, err := g.Execute(ctx, "github.repository.add_admin", other); err == nil || len(calls) != n {
		t.Fatal("touched a repository that is not listed")
	}
	status = 502
	if _, err := g.Execute(ctx, "github.repository.add_admin", a); !errors.Is(err, errUnknown) {
		t.Fatal("a server error must be unknown, got", err)
	}
	status = 403
	if _, err := g.Execute(ctx, "github.repository.add_admin", a); err == nil || errors.Is(err, errUnknown) {
		t.Fatal("a refusal must be a failure, got", err)
	}
}

func TestAWSCredentialsFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "k")
	os.WriteFile(f, []byte("AKIAEXAMPLE:abc/def+ghi\n"), 0o600)
	a, err := newAWS("123456789012", f)
	if err != nil {
		t.Fatal(err)
	}
	c, err := a.load(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Credentials.Retrieve(context.Background())
	if err != nil || got.AccessKeyID != "AKIAEXAMPLE" || got.SecretAccessKey != "abc/def+ghi" {
		t.Fatal("wrong credential", err)
	}
	os.WriteFile(f, []byte("damaged"), 0o600)
	if _, err := a.load(context.Background(), ""); err == nil {
		t.Fatal("a damaged file must not fall back to another identity")
	}
}

func TestAWSAdapter(t *testing.T) {
	account, deletes := "123456789012", 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		switch r.Form.Get("Action") {
		case "GetCallerIdentity":
			w.Write([]byte(`<GetCallerIdentityResponse><GetCallerIdentityResult><Account>` + account + `</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`))
		case "DescribeDBInstances":
			w.Write([]byte(`<DescribeDBInstancesResponse><DescribeDBInstancesResult><DBInstances><DBInstance><DbiResourceId>db-1</DbiResourceId><DBInstanceStatus>available</DBInstanceStatus><Engine>postgres</Engine><EngineVersion>17.2</EngineVersion><AllocatedStorage>100</AllocatedStorage><DeletionProtection>false</DeletionProtection></DBInstance></DBInstances></DescribeDBInstancesResult></DescribeDBInstancesResponse>`))
		case "DeleteDBInstance":
			if r.Form.Get("SkipFinalSnapshot") != "false" || r.Form.Get("FinalDBSnapshotIdentifier") != "final" {
				t.Error("the final snapshot was not requested")
			}
			if deletes++; deletes > 1 {
				w.WriteHeader(500)
				return
			}
			w.Write([]byte(`<DeleteDBInstanceResponse><DeleteDBInstanceResult/></DeleteDBInstanceResponse>`))
		}
	}))
	defer srv.Close()
	a, err := newAWS("123456789012", "")
	if err != nil {
		t.Fatal(err)
	}
	a.load = func(context.Context, string) (aws.Config, error) {
		return aws.Config{Region: "ap-south-1", BaseEndpoint: aws.String(srv.URL), RetryMaxAttempts: 1, Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")}, nil
	}
	ctx, p := context.Background(), map[string]string{"region": "ap-south-1", "db_instance_identifier": "orders", "final_snapshot_identifier": "final"}
	facts, err := a.Inspect(ctx, "aws.rds.delete_db_instance", p)
	if err != nil || facts["Storage"] != "100 GB" || facts["Resource ID"] != "db-1" {
		t.Fatal(facts, err)
	}
	if _, err := a.Execute(ctx, "aws.rds.delete_db_instance", p); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Execute(ctx, "aws.rds.delete_db_instance", p); !errors.Is(err, errUnknown) || deletes != 2 {
		t.Fatal("a server error must be unknown and not retried:", err, deletes)
	}
	account = "999999999999"
	if _, err := a.Execute(ctx, "aws.rds.delete_db_instance", p); err == nil || deletes != 2 {
		t.Fatal("ran in the wrong account")
	}
}
