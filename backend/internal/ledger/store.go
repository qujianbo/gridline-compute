package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	"github.com/pressly/goose/v3"
	"gridline/platform/migrations"
	_ "modernc.org/sqlite"
)

type Store struct{ DB *sql.DB }
type Tenant struct {
	ID     string `json:"tenant_id"`
	Name   string `json:"name"`
	Held   int64  `json:"held_slots"`
	Target int64  `json:"target_slots"`
	Used   int64  `json:"used_slots"`
}
type Snapshot struct {
	Version  int64    `json:"version"`
	Capacity int64    `json:"total_slots"`
	Free     int64    `json:"unallocated_slots"`
	Tenants  []Tenant `json:"tenants"`
}
type User struct {
	Executor string   `json:"executor"`
	ID       string   `json:"user_id"`
	Name     string   `json:"display_name"`
	Admin    bool     `json:"is_platform_admin"`
	Tenants  []string `json:"tenant_ids"`
}

var ErrVersion = errors.New("VERSION_CONFLICT")
var ErrBalance = errors.New("INSUFFICIENT_UNALLOCATED")
var ErrCapacity = errors.New("CAPACITY_BELOW_ALLOCATED")

func Open(ctx context.Context, path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: abs, RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(3000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations.Files)
	if err == nil {
		_, err = provider.Up(ctx)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

// Bootstrap is explicit and atomic. Serving never resets accounts or allocations.
func (s *Store) Bootstrap(ctx context.Context, admin, member string, slots int64) error {
	if len(admin) < 32 || len(member) < 32 || admin == member || slots < 0 {
		return errors.New("use distinct tokens of at least 32 characters and nonnegative capacity")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	a, m := sha256.Sum256([]byte(admin)), sha256.Sum256([]byte(member))
	if _, err = tx.ExecContext(ctx, "INSERT INTO cluster_capacity VALUES(1,?,1)", slots); err != nil {
		return fmt.Errorf("initialize empty ledger: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO users VALUES ('admin','平台管理员',?,1),('member','算法研发组成员',?,0)`, a[:], m[:]); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tenants VALUES('alpha','算法研发组','gridline-alpha'),('beta','平台工程组','gridline-beta');
 INSERT INTO memberships VALUES('admin','alpha'),('admin','beta'),('member','alpha');
 INSERT INTO tenant_allocations(tenant_id) SELECT tenant_id FROM tenants`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO capacity_changes(version,changed_at,source,after_json) VALUES(1,?,'install',json_object('total_slots',?))", time.Now().UnixMilli(), slots); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Authenticate(ctx context.Context, token string) (User, error) {
	var u User
	hash := sha256.Sum256([]byte(token))
	err := s.DB.QueryRowContext(ctx, "SELECT user_id,display_name,is_platform_admin FROM users WHERE token_sha256=?", hash[:]).Scan(&u.ID, &u.Name, &u.Admin)
	if err != nil {
		return u, err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT tenant_id FROM memberships WHERE user_id=? ORDER BY tenant_id", u.ID)
	if err != nil {
		return u, err
	}
	defer rows.Close()
	u.Tenants = []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return u, err
		}
		u.Tenants = append(u.Tenants, id)
	}
	return u, rows.Err()
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// A single SELECT gives capacity, allocations and reservations the same read snapshot.
func snapshot(ctx context.Context, q queryer) (Snapshot, error) {
	rows, err := q.QueryContext(ctx, `WITH usage AS (
 SELECT t.tenant_id,SUM(t.gpu_count) used FROM attempts a JOIN tasks t USING(task_id)
 WHERE a.reserved_at IS NOT NULL AND a.released_at IS NULL GROUP BY t.tenant_id)
 SELECT c.total_slots,c.version,t.tenant_id,t.name,q.held_slots,q.target_slots,COALESCE(u.used,0)
 FROM cluster_capacity c CROSS JOIN tenant_allocations q JOIN tenants t USING(tenant_id)
 LEFT JOIN usage u USING(tenant_id) ORDER BY t.tenant_id`)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	var v Snapshot
	for rows.Next() {
		var t Tenant
		if err = rows.Scan(&v.Capacity, &v.Version, &t.ID, &t.Name, &t.Held, &t.Target, &t.Used); err != nil {
			return v, err
		}
		v.Tenants = append(v.Tenants, t)
		v.Free -= t.Held
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	if v.Version == 0 {
		return v, sql.ErrNoRows
	}
	v.Free += v.Capacity
	return v, nil
}
func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) { return snapshot(ctx, s.DB) }
func (s Snapshot) Tenant(id string) (Tenant, bool) {
	for _, t := range s.Tenants {
		if t.ID == id {
			return t, true
		}
	}
	return Tenant{}, false
}

func (s *Store) Set(ctx context.Context, actor, id string, version, target int64) (Snapshot, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	v, err := snapshot(ctx, tx)
	if err != nil {
		return v, err
	}
	if version != v.Version {
		return v, ErrVersion
	}
	var before, after any
	var tenant any
	if id == "" {
		if target < v.Capacity-v.Free {
			return v, ErrCapacity
		}
		if target == v.Capacity {
			return v, nil
		}
		before = map[string]int64{"total_slots": v.Capacity}
		after = map[string]int64{"total_slots": target}
		_, err = tx.ExecContext(ctx, "UPDATE cluster_capacity SET total_slots=? WHERE singleton=1", target)
	} else {
		t, ok := v.Tenant(id)
		if !ok {
			return v, sql.ErrNoRows
		}
		if target > t.Held+v.Free {
			return v, ErrBalance
		}
		if target == t.Target {
			return v, nil
		}
		tenant = id
		before = t
		t.Target = target
		t.Held = max(target, t.Used)
		after = t
		_, err = tx.ExecContext(ctx, "UPDATE tenant_allocations SET held_slots=?,target_slots=? WHERE tenant_id=?", t.Held, t.Target, id)
	}
	if err != nil {
		return v, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE cluster_capacity SET version=version+1 WHERE singleton=1"); err != nil {
		return v, err
	}
	old, _ := json.Marshal(before)
	next, _ := json.Marshal(after)
	_, err = tx.ExecContext(ctx, `INSERT INTO capacity_changes(version,changed_at,tenant_id,actor_id,source,before_json,after_json) VALUES(?,?,?,?,'admin',?,?)`, v.Version+1, time.Now().UnixMilli(), tenant, actor, string(old), string(next))
	if err != nil {
		return v, err
	}
	v, err = snapshot(ctx, tx)
	if err != nil {
		return v, err
	}
	return v, tx.Commit()
}
