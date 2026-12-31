CREATE TABLE IF NOT EXISTS settings (key text PRIMARY KEY, value text NOT NULL);

CREATE TABLE IF NOT EXISTS principals (
  id text PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('person','agent')),
  name text NOT NULL,
  email text UNIQUE,
  owner_id text REFERENCES principals(id),
  groups text[] NOT NULL DEFAULT '{}',
  is_admin boolean NOT NULL DEFAULT false,
  token_hash bytea UNIQUE,
  disabled boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (kind = 'person' OR owner_id IS NOT NULL),
  CHECK (kind = 'agent' OR token_hash IS NULL)
);

CREATE TABLE IF NOT EXISTS invites (
  token_hash bytea PRIMARY KEY,
  principal_id text NOT NULL REFERENCES principals(id),
  site text NOT NULL CHECK (site IN ('dashboard','approver')),
  expires_at timestamptz NOT NULL,
  used_at timestamptz
);

CREATE TABLE IF NOT EXISTS authenticators (
  credential_id text PRIMARY KEY,
  principal_id text NOT NULL REFERENCES principals(id),
  site text NOT NULL CHECK (site IN ('dashboard','approver')),
  public_key text NOT NULL,
  fingerprint text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz
);

CREATE TABLE IF NOT EXISTS auth_nonces (nonce text PRIMARY KEY, purpose text NOT NULL, site text NOT NULL, expires_at timestamptz NOT NULL);

CREATE TABLE IF NOT EXISTS sessions (
  token_hash bytea PRIMARY KEY,
  principal_id text NOT NULL REFERENCES principals(id),
  site text NOT NULL,
  expires_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS executors (
  id text PRIMARY KEY,
  name text NOT NULL,
  public_key text NOT NULL,
  accounts jsonb NOT NULL DEFAULT '{}',
  trust_hash text NOT NULL DEFAULT '',
  trusted_keys int NOT NULL DEFAULT 0,
  version text NOT NULL DEFAULT '',
  last_seen_at timestamptz
);

CREATE TABLE IF NOT EXISTS requests (
  id text PRIMARY KEY,
  requester_id text NOT NULL REFERENCES principals(id),
  person_id text NOT NULL REFERENCES principals(id),
  executor_id text NOT NULL REFERENCES executors(id),
  type text NOT NULL,
  account text NOT NULL,
  parameters jsonb NOT NULL,
  justification text NOT NULL,
  rule jsonb NOT NULL,
  policy_version text NOT NULL,
  state text NOT NULL CHECK (state IN ('preparing','pending','approved','executing','succeeded','failed','unknown','denied','expired','cancelled')),
  detail text NOT NULL DEFAULT '',
  envelope text,
  digest text UNIQUE,
  decide_by timestamptz,
  execute_by timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS requests_state ON requests(state, created_at DESC);

CREATE TABLE IF NOT EXISTS approvals (
  request_id text NOT NULL REFERENCES requests(id),
  person_id text NOT NULL REFERENCES principals(id),
  verdict text NOT NULL CHECK (verdict IN ('approve','deny','report')),
  assertion jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (request_id, person_id)
);

CREATE TABLE IF NOT EXISTS permits (
  id text PRIMARY KEY,
  request_id text NOT NULL UNIQUE REFERENCES requests(id),
  executor_id text NOT NULL REFERENCES executors(id),
  expires_at timestamptz NOT NULL,
  consumed_at timestamptz
);

CREATE TABLE IF NOT EXISTS executions (
  request_id text PRIMARY KEY REFERENCES requests(id),
  receipt text NOT NULL,
  signature text NOT NULL,
  received_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS lockdowns (
  id text PRIMARY KEY,
  principal_id text NOT NULL REFERENCES principals(id),
  reason text NOT NULL,
  started_by text NOT NULL REFERENCES principals(id),
  started_at timestamptz NOT NULL DEFAULT now(),
  lifted_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS one_open_lockdown ON lockdowns(principal_id) WHERE lifted_at IS NULL;
CREATE TABLE IF NOT EXISTS lockdown_lifts (
  lockdown_id text NOT NULL REFERENCES lockdowns(id),
  person_id text NOT NULL REFERENCES principals(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (lockdown_id, person_id)
);

CREATE TABLE IF NOT EXISTS evidence_log (
  seq bigint PRIMARY KEY,
  at text NOT NULL,
  type text NOT NULL,
  payload text NOT NULL,
  previous_hash text NOT NULL,
  hash text NOT NULL
);
CREATE OR REPLACE FUNCTION evidence_is_insert_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'evidence_log is insert only'; END $$;
DROP TRIGGER IF EXISTS evidence_insert_only ON evidence_log;
CREATE TRIGGER evidence_insert_only BEFORE UPDATE OR DELETE OR TRUNCATE ON evidence_log
  FOR EACH STATEMENT EXECUTE FUNCTION evidence_is_insert_only();

-- Phones and browsers that asked to be told about new requests.
CREATE TABLE IF NOT EXISTS push_devices (
  endpoint text PRIMARY KEY,
  principal_id text NOT NULL REFERENCES principals(id),
  p256dh bytea NOT NULL,
  auth bytea NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

-- Which coding agents have been set up with which token, and when last heard from.
CREATE TABLE IF NOT EXISTS agent_clients (
  principal_id text NOT NULL REFERENCES principals(id),
  client text NOT NULL,
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (principal_id, client)
);
