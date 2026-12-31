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

This server never holds a key. Its own executor runs only the practice system, and `PRACTICE_ONLY` in `compose.yml` stops it from starting if someone adds an account with a key.

Keys stay on a computer that belongs to the user, in the program `worlo-keys`. It is the same executor. It only calls out over HTTPS, so nothing has to be opened on that computer. The dashboard's Connect page, under Your computer, gives a one-use code and the commands:

```sh
./worlo-keys join --url https://DASHBOARD --code CODE
~/.worlo-keys/bin/worlo-keys connect github OWNER/REPO
~/.worlo-keys/bin/worlo-keys trust add --fingerprint FINGERPRINT --name NAME --groups approvers
~/.worlo-keys/bin/worlo-keys list
~/.worlo-keys/bin/worlo-keys remove NAME
```

`worlo-keys connect` lists what follows each provider's name. It tests a key before saving anything. Everything is in `~/.worlo-keys`, readable only by that user: settings and rules in `config.json`, keys in `keys`, and the identity, trusted approvers and used approvals in `data`. Rules changed by hand in `config.json` are kept and picked up at once. For AWS, leave out `credentials_file` to use the machine's own identity.

A computer's protection status (page Computers) is off until that computer's user turns it on with the program's `health` command. It then reports the system version, and whether disk encryption, the firewall, the screen lock and automatic updates are on. The computer reports this itself, so it is a reminder and not proof.

That computer must be on and online for its operations to run. Use one where no coding agent runs: an agent working as the same user can read the keys.

These follow each provider's API documentation and were tested against stand-ins, not real accounts. PostgreSQL, MySQL and MongoDB were tested on local PostgreSQL, MariaDB and MongoDB servers (`TEST_PG_URL`, `TEST_MYSQL_URL` and `TEST_MONGO_URL` name throwaway databases for `go test ./services/executor`). Guides are on the dashboard's Connect page. Supabase, Cloudflare and Railway connections reach one project, domain or environment. A GitLab or Netlify connection is limited to one project or site by the executor, although a Netlify key itself reaches the whole account. A DigitalOcean, Render, Heroku or Terraform key reaches everything its team or account can, and a Kubernetes key reaches every namespace. A Notion key reaches only the pages shared with it. Slack, HubSpot and Salesforce keys reach the whole workspace, account or organisation, within the scopes and the user you give them. Razorpay documents no way to limit a key, so treat one as full access. An Entra, Okta or Google Workspace key that may grant roles can make anyone an administrator, so the computer that holds it needs the same care as an administrator account. The same goes for an OpenAI or Claude admin key, which reaches the whole organisation, and a BambooHR key reaches every employee its owner can change.

QuickBooks and Canva replace their key at each sign-in. The newest one is in `~/.worlo-keys/data/signins`, so connect again after restoring an old copy of that folder.

Before you rely on it, take the same permission away from everyone else. Otherwise the approval can simply be skipped.

## Emergency access

If this system is down, nothing runs through it. Keep one sealed administrator login for each provider, stored offline, needing two people to open, with an alert when it is used.

## What sharing one server means

The control server and the approval page share this server, so its root user controls both. That user could show approvers a false page, but cannot reach the keys, which are on the users' own computers. For stronger separation, run the approval page on a machine someone else administers.

## Backups

The `countersign-backup` container saves the database every day to `/opt/countersign/backups` and keeps the newest 14 copies. They are on the same disk as the database, so copy them to another machine too. `executor-data` and `executor-config` hold the practice executor's own key and settings, and are not in these copies.

Restore one, after stopping everything that writes:

```bash
docker compose stop countersign-control countersign-executor
```

```bash
docker compose exec -T countersign-db pg_restore -U countersign -d countersign --clean --if-exists < backups/FILE.dump
```

A restored copy holds older agent keys. Afterwards, open Agent safety and choose "Change every key" before anyone uses an agent. Otherwise an agent that renewed since the copy looks like a stolen one and is stopped.

```bash
docker compose up -d
```

`/status/` shows anyone whether the website, database, approval page and executor work.
