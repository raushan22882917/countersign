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

-- What a signed-in device is, when it was used, and when its owner last used a passkey.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS device text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS created_at timestamptz;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS last_seen_at timestamptz;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS verified_at timestamptz;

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
-- A user's own computer that holds the keys, if it reports requests to Slack, and when it was removed.
ALTER TABLE executors ADD COLUMN IF NOT EXISTS own boolean NOT NULL DEFAULT false;
ALTER TABLE executors ADD COLUMN IF NOT EXISTS slack boolean NOT NULL DEFAULT false;
ALTER TABLE executors ADD COLUMN IF NOT EXISTS removed_at timestamptz;

CREATE TABLE IF NOT EXISTS executor_invites (
  token_hash bytea PRIMARY KEY,
  name text NOT NULL,
  created_by text NOT NULL REFERENCES principals(id),
  expires_at timestamptz NOT NULL,
  used_at timestamptz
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
CREATE INDEX IF NOT EXISTS evidence_request ON evidence_log (((payload::jsonb)->>'request'));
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

-- Things that went wrong or need a look, and what was done about them.
CREATE TABLE IF NOT EXISTS incidents (
  id text PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('manual','reported','locked','stopped','unknown','refused','timeout')),
  title text NOT NULL,
  detail text NOT NULL DEFAULT '',
  severity text NOT NULL CHECK (severity IN ('low','medium','high')),
  state text NOT NULL DEFAULT 'open' CHECK (state IN ('open','investigating','resolved')),
  principal_id text REFERENCES principals(id),
  request_id text REFERENCES requests(id),
  opened_by text REFERENCES principals(id),
  opened_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS incidents_opened ON incidents(opened_at DESC);
CREATE TABLE IF NOT EXISTS incident_notes (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  incident_id text NOT NULL REFERENCES incidents(id),
  person_id text NOT NULL REFERENCES principals(id),
  state text NOT NULL,
  note text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);

-- An emergency stop for the whole company. At most one is on at a time.
CREATE TABLE IF NOT EXISTS stops (
  id text PRIMARY KEY,
  reason text NOT NULL,
  started_by text NOT NULL REFERENCES principals(id),
  started_at timestamptz NOT NULL DEFAULT now(),
  lifted_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS one_open_stop ON stops((true)) WHERE lifted_at IS NULL;
CREATE TABLE IF NOT EXISTS stop_lifts (
  stop_id text NOT NULL REFERENCES stops(id),
  person_id text NOT NULL REFERENCES principals(id),
  PRIMARY KEY (stop_id, person_id)
);

ALTER TABLE principals ADD COLUMN IF NOT EXISTS notices_seen_at timestamptz;
ALTER TABLE principals ADD COLUMN IF NOT EXISTS paused_until timestamptz;

-- Software the company pays for, as an administrator typed it in. Nothing about how it is paid.
CREATE TABLE IF NOT EXISTS subscriptions (
  id text PRIMARY KEY,
  name text NOT NULL,
  provider text NOT NULL DEFAULT '',
  plan text NOT NULL DEFAULT '',
  price numeric(12,2) NOT NULL CHECK (price >= 0),
  currency text NOT NULL,
  months int NOT NULL CHECK (months IN (1,12)),
  renews_on date NOT NULL,
  owner_id text NOT NULL REFERENCES principals(id),
  removed_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
-- The first renewal from today on, counted from a renewal date that may be long past.
CREATE OR REPLACE FUNCTION next_renewal(first date, step int) RETURNS date LANGUAGE sql STABLE AS $$
  SELECT min(d) FROM (SELECT (first + make_interval(months => step * n))::date AS d
    FROM generate_series(0, greatest(0, (current_date - first) / (step * 28)) + 1) n) x WHERE d >= current_date $$;

-- When each key's name first appeared on a computer, and when an agent's token was made and used.
CREATE TABLE IF NOT EXISTS executor_accounts (
  executor_id text NOT NULL REFERENCES executors(id),
  account text NOT NULL,
  since timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (executor_id, account)
);
ALTER TABLE principals ADD COLUMN IF NOT EXISTS token_at timestamptz;
ALTER TABLE principals ADD COLUMN IF NOT EXISTS token_used_at timestamptz;

-- On, off or unknown for each check, only if the computer's owner turned this on there.
ALTER TABLE executors ADD COLUMN IF NOT EXISTS health jsonb;
ALTER TABLE incidents DROP CONSTRAINT IF EXISTS incidents_kind_check;
ALTER TABLE incidents ADD CONSTRAINT incidents_kind_check CHECK (kind IN ('manual','reported','locked','stopped','unknown','refused','timeout','health'));

-- An agent's own token: the public key that may renew it, whether it is frozen, and what it may ask for.
ALTER TABLE principals ADD COLUMN IF NOT EXISTS renew_key text;
ALTER TABLE principals ADD COLUMN IF NOT EXISTS renewed_ms bigint NOT NULL DEFAULT 0;
ALTER TABLE principals ADD COLUMN IF NOT EXISTS frozen_at timestamptz;
ALTER TABLE principals ADD COLUMN IF NOT EXISTS limits jsonb;
CREATE TABLE IF NOT EXISTS agent_codes (
  token_hash bytea PRIMARY KEY,
  name text NOT NULL,
  owner_id text NOT NULL REFERENCES principals(id),
  created_by text NOT NULL REFERENCES principals(id),
  expires_at timestamptz NOT NULL,
  used_at timestamptz
);
-- Programs that use the key gate on someone's computer: names and counts, never a key.
CREATE TABLE IF NOT EXISTS gate_bots (
  executor_id text NOT NULL REFERENCES executors(id),
  name text NOT NULL,
  about jsonb NOT NULL,
  frozen_at timestamptz,
  gone boolean NOT NULL DEFAULT false,
  PRIMARY KEY (executor_id, name)
);
-- True while an agent's token is accepted. One that can renew itself also gets too old.
CREATE OR REPLACE FUNCTION token_live(p principals) RETURNS boolean LANGUAGE sql STABLE AS $$
  SELECT p.token_hash IS NOT NULL AND (p.renew_key IS NULL OR COALESCE((SELECT value::int FROM settings WHERE key='agent_key_days'),0)=0
    OR COALESCE(p.token_at,p.created_at) > now()-make_interval(days => (SELECT value::int FROM settings WHERE key='agent_key_days'))) $$;
ALTER TABLE incidents DROP CONSTRAINT IF EXISTS incidents_kind_check;
ALTER TABLE incidents ADD CONSTRAINT incidents_kind_check CHECK (kind IN ('manual','reported','locked','stopped','unknown','refused','timeout','health','copied'));
