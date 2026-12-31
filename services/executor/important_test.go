package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"countersign/packages/catalog"
)

func TestGitHubRepositoryChanges(t *testing.T) {
	var last string
	private, status, patched := "true", 204, `{"private":false}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = r.Method + " " + r.URL.Path
		switch {
		case r.Method == "PATCH":
			w.Write([]byte(patched))
		case r.Method != "GET":
			w.WriteHeader(status)
		case strings.HasSuffix(r.URL.Path, "/permission"):
			w.Write([]byte(`{"permission":"write"}`))
		case strings.HasPrefix(r.URL.Path, "/users/"):
			w.Write([]byte(`{"id":7}`))
		default:
			w.Write([]byte(`{"id":42,"full_name":"acme/pay","visibility":"private","private":` + private + `,"default_branch":"main","pushed_at":"2026-12-01T10:00:00Z"}`))
		}
	}))
	defer srv.Close()
	f := t.TempDir() + "/token"
	os.WriteFile(f, []byte("test-token\n"), 0o600)
	g, ctx := newGitHub(srv.URL, f, []string{"acme/pay"}), context.Background()
	p := map[string]string{"owner": "acme", "repo": "pay"}
	facts, err := g.Inspect(ctx, "github.repository.delete", p)
	if err != nil || facts["Last push"] != "2026-12-01T10:00:00Z" || facts["Archived"] != "no" {
		t.Fatal(facts, err)
	}
	if _, err := g.Execute(ctx, "github.repository.delete", p); err != nil || last != "DELETE /repos/acme/pay" {
		t.Fatal(last, err)
	}
	last = ""
	if _, err := g.Execute(ctx, "github.repository.delete", map[string]string{"owner": "acme", "repo": "other"}); err == nil || last != "" {
		t.Fatal("touched a repository that is not listed")
	}
	status = 500
	if _, err := g.Execute(ctx, "github.repository.delete", p); !errors.Is(err, errUnknown) {
		t.Fatal("a server error must be unknown:", err)
	}
	status = 204
	if _, err := g.Execute(ctx, "github.repository.make_public", p); err != nil || last != "PATCH /repos/acme/pay" {
		t.Fatal(last, err)
	}
	patched = `{"private":true}`
	if _, err := g.Execute(ctx, "github.repository.make_public", p); !errors.Is(err, errUnknown) {
		t.Fatal("an unconfirmed change must be unknown:", err)
	}
	private = "false"
	if _, err := g.Inspect(ctx, "github.repository.make_public", p); err == nil {
		t.Fatal("the repository is already public")
	}
	u := map[string]string{"owner": "acme", "repo": "pay", "username": "octo"}
	if facts, err = g.Inspect(ctx, "github.repository.remove_collaborator", u); err != nil || facts["Current access"] != "write" {
		t.Fatal(facts, err)
	}
	if _, err := g.Execute(ctx, "github.repository.remove_collaborator", u); err != nil || last != "DELETE /repos/acme/pay/collaborators/octo" {
		t.Fatal(last, err)
	}
}

func TestAWSServersAndKeys(t *testing.T) {
	id, state, locked, changed, port := "i-0a1b2c3d4e5f60718", "running", "false", "i-0a1b2c3d4e5f60718", ""
	writes := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		a := r.Form.Get("Action")
		if !strings.HasPrefix(a, "Describe") && !strings.HasPrefix(a, "Get") && !strings.HasPrefix(a, "List") {
			writes = append(writes, a)
		}
		switch a {
		case "GetCallerIdentity":
			w.Write([]byte(`<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`))
		case "DescribeInstances":
			w.Write([]byte(`<DescribeInstancesResponse><reservationSet><item><instancesSet><item><instanceId>` + id + `</instanceId><instanceState><code>16</code><name>` + state + `</name></instanceState><instanceType>t3.small</instanceType><launchTime>2026-01-02T03:04:05.000Z</launchTime><privateIpAddress>10.0.0.4</privateIpAddress><tagSet><item><key>Name</key><value>web-1</value></item></tagSet><blockDeviceMapping><item><deviceName>/dev/xvda</deviceName><ebs><volumeId>vol-1</volumeId><deleteOnTermination>true</deleteOnTermination></ebs></item><item><deviceName>/dev/sdb</deviceName><ebs><volumeId>vol-2</volumeId><deleteOnTermination>false</deleteOnTermination></ebs></item></blockDeviceMapping></item></instancesSet></item></reservationSet></DescribeInstancesResponse>`))
		case "DescribeInstanceAttribute":
			w.Write([]byte(`<DescribeInstanceAttributeResponse><instanceId>` + id + `</instanceId><disableApiTermination><value>` + locked + `</value></disableApiTermination></DescribeInstanceAttributeResponse>`))
		case "StopInstances", "TerminateInstances":
			w.Write([]byte(`<` + a + `Response><instancesSet><item><instanceId>` + changed + `</instanceId></item></instancesSet></` + a + `Response>`))
		case "DescribeSecurityGroups":
			w.Write([]byte(`<DescribeSecurityGroupsResponse><securityGroupInfo><item><groupId>sg-0a1b2c3d4e5f60718</groupId><groupName>web</groupName><vpcId>vpc-1</vpcId></item></securityGroupInfo></DescribeSecurityGroupsResponse>`))
		case "AuthorizeSecurityGroupIngress":
			port = r.Form.Get("IpPermissions.1.IpProtocol") + " " + r.Form.Get("IpPermissions.1.FromPort") + "-" + r.Form.Get("IpPermissions.1.ToPort") + " " + r.Form.Get("IpPermissions.1.IpRanges.1.CidrIp")
			w.Write([]byte(`<AuthorizeSecurityGroupIngressResponse><return>true</return></AuthorizeSecurityGroupIngressResponse>`))
		case "ListAccessKeys":
			w.Write([]byte(`<ListAccessKeysResponse><ListAccessKeysResult><IsTruncated>false</IsTruncated><AccessKeyMetadata><member><UserName>ci</UserName><AccessKeyId>AKIAIOSFODNN7EXAMPLE</AccessKeyId><Status>Active</Status><CreateDate>2026-01-02T03:04:05Z</CreateDate></member></AccessKeyMetadata></ListAccessKeysResult></ListAccessKeysResponse>`))
		case "UpdateAccessKey":
			if r.Form.Get("Status") != "Inactive" || r.Form.Get("UserName") != "ci" {
				t.Error("wrong change:", r.Form)
			}
			w.Write([]byte(`<UpdateAccessKeyResponse/>`))
		}
	}))
	defer srv.Close()
	a, err := newAWS("123456789012", "")
	if err != nil {
		t.Fatal(err)
	}
	a.load = func(context.Context, string) (aws.Config, error) {
		return aws.Config{Region: "ap-south-1", BaseEndpoint: aws.String(srv.URL), RetryMaxAttempts: 1, Credentials: credentials.NewStaticCredentialsProvider("AKIAOWNKEYOWNKEY1234", "test", "")}, nil
	}
	ctx, p := context.Background(), map[string]string{"region": "ap-south-1", "instance_id": id}
	f, err := a.Inspect(ctx, "aws.ec2.stop_instance", p)
	if err != nil || f["Name"] != "web-1" || f["State"] != "running" {
		t.Fatal(f, err)
	}
	f, err = a.Inspect(ctx, "aws.ec2.terminate_instance", p)
	if err != nil || f["Disks deleted with it"] != "vol-1" || f["Disks kept"] != "vol-2" {
		t.Fatal(f, err)
	}
	for _, op := range []string{"aws.ec2.stop_instance", "aws.ec2.terminate_instance"} {
		if _, err := a.Execute(ctx, op, p); err != nil {
			t.Fatal(op, err)
		}
	}
	changed = "i-0ffffffffffffffff"
	if _, err := a.Execute(ctx, "aws.ec2.terminate_instance", p); !errors.Is(err, errUnknown) {
		t.Fatal("an answer about another server must be unknown:", err)
	}
	locked = "true"
	if _, err := a.Inspect(ctx, "aws.ec2.terminate_instance", p); err == nil || !strings.Contains(err.Error(), "protection") {
		t.Fatal("ignored termination protection:", err)
	}
	state = "stopped"
	if _, err := a.Inspect(ctx, "aws.ec2.stop_instance", p); err == nil {
		t.Fatal("the server is not running")
	}
	g := map[string]string{"region": "ap-south-1", "group_id": "sg-0a1b2c3d4e5f60718", "protocol": "tcp", "port": "22", "source": "0.0.0.0/0"}
	if f, err = a.Inspect(ctx, "aws.ec2.open_port", g); err != nil || f["Who gets in"] != "anyone on the internet" {
		t.Fatal(f, err)
	}
	if _, err := a.Execute(ctx, "aws.ec2.open_port", g); err != nil || port != "tcp 22-22 0.0.0.0/0" {
		t.Fatal(port, err)
	}
	k := map[string]string{"user_name": "ci", "access_key_id": "AKIAIOSFODNN7EXAMPLE"}
	if f, err = a.Inspect(ctx, "aws.iam.disable_access_key", k); err != nil || f["User"] != "ci" {
		t.Fatal(f, err)
	}
	if _, err := a.Execute(ctx, "aws.iam.disable_access_key", k); err != nil {
		t.Fatal(err)
	}
	n := len(writes)
	k["access_key_id"] = "AKIAOWNKEYOWNKEY1234"
	if _, err := a.Execute(ctx, "aws.iam.disable_access_key", k); err == nil || len(writes) != n {
		t.Fatal("turned off its own key")
	}
	for field, bad := range map[string]string{"port": "65536", "source": "0.0.0.0", "protocol": "-1", "group_id": "sg-1"} {
		q := map[string]string{}
		for a, b := range g {
			q[a] = b
		}
		q[field] = bad
		if _, err := catalog.Validate("aws.ec2.open_port", q); err == nil {
			t.Fatal("accepted", field, bad)
		}
	}
}

func TestCloudflareDomainStaysInScope(t *testing.T) {
	zone, last, answer := "023e105f4ecef8ad9ca31a8372d0c353", "", `{"success":true,"result":{"id":"023e105f4ecef8ad9ca31a8372d0c353","name":"example.com","status":"active","account":{"name":"Acme"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = r.Method + " " + r.URL.Path
		w.Write([]byte(answer))
	}))
	defer srv.Close()
	r, err := newREST(services["cloudflare"], AccountCfg{TokenFile: keyFile(t), Scope: zone})
	if err != nil {
		t.Fatal(err)
	}
	r.base = srv.URL
	ctx, op, p := context.Background(), "cloudflare.zone.delete", map[string]string{"zone_id": zone}
	if f, err := r.Inspect(ctx, op, p); err != nil || f["Domain"] != "example.com" || f["Account"] != "Acme" {
		t.Fatal(f, err)
	}
	if _, err := r.Execute(ctx, op, p); err != nil || last != "DELETE /zones/"+zone {
		t.Fatal(last, err)
	}
	last = ""
	if _, err := r.Execute(ctx, op, map[string]string{"zone_id": strings.Repeat("a", 32)}); err == nil || last != "" {
		t.Fatal("touched a domain outside this connection")
	}
	answer = `{"success":false,"result":null}`
	if _, err := r.Execute(ctx, op, p); !errors.Is(err, errUnknown) {
		t.Fatal("an unconfirmed deletion must be unknown:", err)
	}
}
