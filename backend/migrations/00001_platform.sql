-- +goose Up
CREATE TABLE users (
  user_id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL,
  token_sha256 BLOB NOT NULL UNIQUE CHECK(length(token_sha256) = 32),
  is_platform_admin INTEGER NOT NULL DEFAULT 0 CHECK(is_platform_admin IN (0,1))
) STRICT;

CREATE TABLE tenants (
  tenant_id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  namespace TEXT NOT NULL UNIQUE
) STRICT;

CREATE TABLE memberships (
  user_id TEXT NOT NULL REFERENCES users,
  tenant_id TEXT NOT NULL REFERENCES tenants,
  PRIMARY KEY (user_id, tenant_id)
) STRICT;

CREATE TABLE cluster_capacity (
  singleton INTEGER PRIMARY KEY CHECK(singleton = 1),
  total_slots INTEGER NOT NULL CHECK(total_slots >= 0),
  version INTEGER NOT NULL CHECK(version >= 1)
) STRICT;

CREATE TABLE tenant_allocations (
  tenant_id TEXT PRIMARY KEY REFERENCES tenants,
  held_slots INTEGER NOT NULL DEFAULT 0 CHECK(held_slots >= 0),
  target_slots INTEGER NOT NULL DEFAULT 0 CHECK(target_slots BETWEEN 0 AND held_slots)
) STRICT;

CREATE TABLE tasks (
  task_id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants,
  created_by TEXT NOT NULL REFERENCES users,
  idempotency_key TEXT NOT NULL,
  request_sha256 BLOB NOT NULL CHECK(length(request_sha256) = 32),
  name TEXT NOT NULL,
  template TEXT NOT NULL,
  parameters_json TEXT NOT NULL CHECK(json_valid(parameters_json)),
  cpu_m INTEGER NOT NULL CHECK(cpu_m > 0),
  memory_mib INTEGER NOT NULL CHECK(memory_mib > 0),
  gpu_count INTEGER NOT NULL CHECK(gpu_count >= 0),
  priority INTEGER NOT NULL CHECK(priority IN (0,1,2)),
  created_at INTEGER NOT NULL,
  UNIQUE (tenant_id, idempotency_key)
) STRICT;

CREATE TABLE attempts (
  attempt_id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id TEXT NOT NULL REFERENCES tasks,
  attempt_no INTEGER NOT NULL CHECK(attempt_no >= 1),
  state TEXT NOT NULL CHECK(state IN
    ('Queued','Dispatching','Pending','Running','Succeeded','Failed','Cancelled')),
  queued_at INTEGER NOT NULL,
  reserved_at INTEGER,
  released_at INTEGER,
  started_at INTEGER,
  finished_at INTEGER,
  observed_at INTEGER,
  namespace TEXT NOT NULL,
  job_name TEXT NOT NULL,
  job_uid TEXT,
  pod_name TEXT,
  node_name TEXT,
  exit_code INTEGER,
  reason TEXT,
  result_status TEXT NOT NULL DEFAULT 'pending'
    CHECK(result_status IN ('pending','collected','missing','error','skipped')),
  result_json TEXT CHECK(result_json IS NULL OR json_valid(result_json)),
  result_error TEXT,
  UNIQUE (task_id, attempt_no),
  UNIQUE (namespace, job_name),
  CHECK ((result_status = 'collected') = (result_json IS NOT NULL)),
  CHECK (
    (state = 'Queued' AND reserved_at IS NULL AND released_at IS NULL AND finished_at IS NULL)
    OR (state = 'Cancelled' AND reserved_at IS NULL AND released_at IS NULL AND finished_at IS NOT NULL)
    OR (state IN ('Dispatching','Pending','Running') AND reserved_at IS NOT NULL AND released_at IS NULL AND finished_at IS NULL)
    OR (state IN ('Succeeded','Failed') AND reserved_at IS NOT NULL AND released_at IS NOT NULL AND finished_at IS NOT NULL)
  )
) STRICT;

CREATE TABLE attempt_events (
  event_id INTEGER PRIMARY KEY,
  attempt_id INTEGER NOT NULL REFERENCES attempts,
  observed_at INTEGER NOT NULL,
  source TEXT NOT NULL,
  reason TEXT NOT NULL,
  message TEXT NOT NULL,
  observation_key TEXT NOT NULL,
  UNIQUE (attempt_id, observation_key)
) STRICT;

CREATE TABLE capacity_changes (
  version INTEGER PRIMARY KEY CHECK(version >= 1),
  changed_at INTEGER NOT NULL,
  tenant_id TEXT REFERENCES tenants,
  actor_id TEXT REFERENCES users,
  trigger_attempt_id INTEGER REFERENCES attempts,
  source TEXT NOT NULL CHECK(source IN ('install','admin','drain')),
  before_json TEXT CHECK(before_json IS NULL OR json_valid(before_json)),
  after_json TEXT NOT NULL CHECK(json_valid(after_json)),
  CHECK (source <> 'admin' OR actor_id IS NOT NULL),
  CHECK (source <> 'drain' OR (trigger_attempt_id IS NOT NULL AND tenant_id IS NOT NULL))
) STRICT;

CREATE INDEX tasks_list ON tasks(tenant_id, created_at DESC, task_id);
CREATE INDEX tasks_priority ON tasks(tenant_id, priority DESC, task_id);
CREATE INDEX attempts_queue ON attempts(task_id, attempt_id) WHERE state = 'Queued';
CREATE UNIQUE INDEX attempts_one_open ON attempts(task_id)
  WHERE state IN ('Queued','Dispatching','Pending','Running');
CREATE INDEX attempts_reserved ON attempts(task_id)
  WHERE reserved_at IS NOT NULL AND released_at IS NULL;
CREATE INDEX events_timeline ON attempt_events(attempt_id, event_id);
