# Deploy and operate

## Deploy or update

```bash
deploy/deploy.sh root@SERVER DASHBOARD_HOST APPROVER_HOST EDGE_NETWORK
```

Everything lives in `/opt/countersign`. `EDGE_NETWORK` is the Docker network of the reverse proxy. The proxy must send each host to its container and set the real client address:

```
DASHBOARD_HOST {
	reverse_proxy countersign-control:8080 {
		header_up X-Real-IP {remote_host}
	}
}
APPROVER_HOST {
	reverse_proxy countersign-pages:8081
}
```

Passkeys belong to an address. If you change either host, everyone enrols again, and `executor-config/executor.json` must name the new approval address.

## On the server, in /opt/countersign

Get a new sign-in link for someone:

```bash
docker compose exec countersign-control /control invite --email EMAIL
```

Accept an approver's key. Compare the fingerprint with the one on their own screen, not with one sent by the control server:

```bash
docker compose exec countersign-executor /executor trust add --fingerprint FINGERPRINT --name NAME --groups approvers
```

`trust list` and `trust remove --fingerprint F` work the same way. Removing a key takes effect immediately.

Raise a practice request:

```bash
./demo.sh orders-test
```

Back up the database (evidence, people, requests) and `executor-data` (its identity, trusted keys and used-approval ledger). Restoring an old ledger could let a recent approval run again until it expires, so wait ten minutes before starting a restored executor.

## Connect a real system

The dashboard's Connect page has a step-by-step guide for each system. They all end with one command, which asks for the key, tests it, and puts the old settings back if the test fails:

```bash
ssh -t root@SERVER /opt/countersign/connect.sh github OWNER/REPO
```

```bash
ssh -t root@SERVER /opt/countersign/connect.sh aws ACCOUNT_ID
```

```bash
ssh -t root@SERVER /opt/countersign/connect.sh slack
```

For the other providers, choose a short name for the connection:

```sh
ssh -t root@SERVER /opt/countersign/connect.sh digitalocean|vercel|railway|render NAME
ssh -t root@SERVER /opt/countersign/connect.sh supabase NAME PROJECT_ID
ssh -t root@SERVER /opt/countersign/connect.sh cloudflare NAME ZONE_ID
ssh root@SERVER /opt/countersign/connect.sh googlecloud|firebase PROJECT < KEYFILE.json
ssh -t root@SERVER /opt/countersign/connect.sh azure SUBSCRIPTION TENANT APP
ssh -t root@SERVER /opt/countersign/connect.sh stripe|postgres|mysql|mongodb|heroku|terraform|slackworkspace|notion|hubspot NAME
ssh -t root@SERVER /opt/countersign/connect.sh salesforce NAME ACME.my.salesforce.com
ssh -t root@SERVER /opt/countersign/connect.sh razorpay NAME
ssh -t root@SERVER /opt/countersign/connect.sh paypal NAME sandbox|live
ssh -t root@SERVER /opt/countersign/connect.sh okta NAME ACME.okta.com
ssh -t root@SERVER /opt/countersign/connect.sh entra TENANT APP
ssh root@SERVER /opt/countersign/connect.sh googleworkspace NAME ADMIN_EMAIL < KEYFILE.json
ssh -t root@SERVER /opt/countersign/connect.sh dockerhub ORGANISATION
ssh -t root@SERVER /opt/countersign/connect.sh zohobooks ORGANISATION com|eu|in|com.au|jp
ssh -t root@SERVER /opt/countersign/connect.sh xero NAME
ssh -t root@SERVER /opt/countersign/connect.sh quickbooks COMPANY sandbox|live
ssh -t root@SERVER /opt/countersign/connect.sh canva NAME
ssh -t root@SERVER /opt/countersign/connect.sh gitlab NAME PROJECT_ID
ssh -t root@SERVER /opt/countersign/connect.sh netlify NAME SITE_ID
ssh root@SERVER /opt/countersign/connect.sh kubernetes NAME < KEY.json   # {"server","ca","token"}, see the guide
```

These follow each provider's API documentation and were tested against stand-ins, not real accounts. PostgreSQL, MySQL and MongoDB were tested on local PostgreSQL, MariaDB and MongoDB servers (`TEST_PG_URL`, `TEST_MYSQL_URL` and `TEST_MONGO_URL` name throwaway databases for `go test ./services/executor`). Guides are on the dashboard's Connect page. Supabase, Cloudflare and Railway connections reach one project, domain or environment. A GitLab or Netlify connection is limited to one project or site by the executor, although a Netlify key itself reaches the whole account. A DigitalOcean, Render, Heroku or Terraform key reaches everything its team or account can, and a Kubernetes key reaches every namespace. A Notion key reaches only the pages shared with it. Slack, HubSpot and Salesforce keys reach the whole workspace, account or organisation, within the scopes and the user you give them. Razorpay documents no way to limit a key, so treat one as full access. An Entra, Okta or Google Workspace key that may grant roles can make anyone an administrator, so the server that holds it needs the same care as an administrator account.

QuickBooks and Canva replace their key at each sign-in. The executor keeps the newest one in
`executor-data/signins`, so treat that folder as a secret, and connect again after restoring an old copy of it. `executor rules PROVIDER` prints the approval rules it starts with; rules already in `executor.json` are kept.

`connect.sh list` shows what is connected and `connect.sh remove NAME` disconnects it.

To do it by hand, edit `executor-config/executor.json`: add an account and a rule for each operation you want, then run `docker compose restart countersign-executor`.

```json
{
  "accounts": {
    "github:acme": {"provider": "github", "token_file": "/config/github.key", "repositories": ["acme/payments"]},
    "aws:prod": {"provider": "aws", "account_id": "123456789012"}
  },
  "rules": {
    "github.branch_protection.remove": {"min_approvals": 2, "groups": ["approvers"]},
    "aws.s3.delete_bucket": {"min_approvals": 2, "groups": ["approvers"]}
  }
}
```

Files in `executor-config` must be readable by user 65532. For AWS, name a `credentials_file` holding `ID:SECRET`, or leave it out to use the machine's own identity, which is safer on an AWS server.

Before you rely on it, take the same permission away from everyone else. Otherwise the approval can simply be skipped.

## Emergency access

If this system is down, nothing runs through it. Keep one sealed administrator login for each provider, stored offline, needing two people to open, with an alert when it is used.

## What sharing one server means

The control server, approval page and executor are meant to be separate, so that breaking into one is not enough. On a single server, its root user controls all three. That is fine for practice and not for production credentials.
