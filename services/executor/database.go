package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Database empties or drops one table in the database its address names.
type Database struct{ kind, file string }

func newDatabase(c AccountCfg) (*Database, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	return &Database{c.Provider, c.TokenFile}, nil
}

var errPlain = errors.New("this address does not encrypt the connection. Add sslmode=verify-full for PostgreSQL or tls=true for MySQL")

// nearby reports whether an unencrypted connection would stay on this machine
// or a private network.
func nearby(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return !strings.Contains(host, ".") || strings.HasPrefix(host, "/")
}

func (d *Database) address() (string, error) {
	b, err := os.ReadFile(d.file)
	if err != nil {
		return "", errors.New("the database address file cannot be read")
	}
	return strings.TrimSpace(string(b)), nil
}

func postgresConfig(address string) (*pgx.ConnConfig, error) {
	c, err := pgx.ParseConfig(address)
	if err != nil || !strings.HasPrefix(address, "postgres://") && !strings.HasPrefix(address, "postgresql://") {
		return nil, errors.New("the PostgreSQL address is not valid") // the reason could show the password
	}
	if u, err := url.Parse(address); err != nil || strings.Trim(u.Path, "/") == "" {
		return nil, errors.New("the PostgreSQL address does not name a database")
	}
	if c.TLSConfig == nil && !nearby(c.Host) {
		return nil, errPlain
	}
	for _, f := range c.Fallbacks {
		if f.TLSConfig == nil && !nearby(f.Host) {
			return nil, errPlain
		}
	}
	c.ConnectTimeout = 15 * time.Second
	return c, nil
}

func mysqlConfig(address string) (*mysql.Config, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "mysql" || u.Hostname() == "" || u.User == nil {
		return nil, errors.New("the MySQL address is not valid")
	}
	c := mysql.NewConfig()
	c.User, c.Net, c.DBName = u.User.Username(), "tcp", strings.Trim(u.Path, "/")
	c.Passwd, _ = u.User.Password()
	port := u.Port()
	if port == "" {
		port = "3306"
	}
	c.Addr = net.JoinHostPort(u.Hostname(), port)
	if c.DBName == "" {
		return nil, errors.New("the MySQL address does not name a database")
	}
	q := u.Query()
	c.TLSConfig = "true"
	if q.Has("tls") {
		c.TLSConfig = q.Get("tls")
	}
	switch c.TLSConfig {
	case "true", "skip-verify":
	case "false":
		if !nearby(u.Hostname()) {
			return nil, errPlain
		}
	default:
		return nil, errors.New("tls must be true, skip-verify or false")
	}
	c.Timeout, c.ReadTimeout, c.WriteTimeout = 15*time.Second, 2*time.Minute, 30*time.Second
	return c, nil
}

// explain keeps what the database said and drops anything that could hold the
// address. known is false if the database itself did not answer.
func explain(err error) (msg string, known bool) {
	var p *pgconn.PgError
	var m *mysql.MySQLError
	switch {
	case errors.As(err, &p):
		return "PostgreSQL refused: " + p.Message, true
	case errors.As(err, &m):
		return "MySQL refused: " + m.Message, true
	}
	return "the database did not answer", false
}

func (d *Database) postgres(ctx context.Context, f func(*pgx.Conn) error) error {
	a, err := d.address()
	if err != nil {
		return err
	}
	cfg, err := postgresConfig(a)
	if err != nil {
		return err
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		msg, _ := explain(err)
		return errors.New(msg)
	}
	defer c.Close(context.WithoutCancel(ctx))
	return f(c)
}

func (d *Database) mysql(ctx context.Context, f func(*sql.Conn) error) error {
	a, err := d.address()
	if err != nil {
		return err
	}
	cfg, err := mysqlConfig(a)
	if err != nil {
		return err
	}
	k, err := mysql.NewConnector(cfg)
	if err != nil {
		return errors.New("the MySQL address is not valid")
	}
	db := sql.OpenDB(k)
	defer db.Close()
	c, err := db.Conn(ctx) // one connection, so nothing is sent twice
	if err != nil {
		msg, _ := explain(err)
		return errors.New(msg)
	}
	defer c.Close()
	return f(c)
}

func (d *Database) Check(ctx context.Context) error {
	if d.kind == "postgres" {
		return d.postgres(ctx, func(c *pgx.Conn) error { return c.Ping(ctx) })
	}
	return d.mysql(ctx, func(c *sql.Conn) error { return c.PingContext(ctx) })
}

// roughly gives a size that does not change with every new row, because a
// changed fact stops the operation.
func roughly(bytes int64) string {
	for _, s := range []struct {
		n    int64
		text string
	}{{1 << 20, "under 1 MB"}, {100 << 20, "1 to 100 MB"}, {1 << 30, "100 MB to 1 GB"}, {10 << 30, "1 to 10 GB"}, {100 << 30, "10 to 100 GB"}} {
		if bytes < s.n {
			return s.text
		}
	}
	return "over 100 GB"
}

const postgresTable = `select c.oid::text, pg_get_userbyid(c.relowner)::text,
	coalesce((select sum(pg_total_relation_size(relid)) from pg_partition_tree(c.oid)), pg_total_relation_size(c.oid))::bigint,
	(select count(*) from pg_inherits i where i.inhparent = c.oid),
	coalesce((select string_agg(distinct f.conrelid::regclass::text, ', ' order by f.conrelid::regclass::text) from pg_constraint f where f.contype = 'f' and f.confrelid = c.oid and f.conrelid <> c.oid), 'none'),
	coalesce((select string_agg(distinct r.ev_class::regclass::text, ', ' order by r.ev_class::regclass::text) from pg_depend x join pg_rewrite r on r.oid = x.objid where x.classid = 'pg_rewrite'::regclass and x.refclassid = 'pg_class'::regclass and x.refobjid = c.oid and r.ev_class <> c.oid), 'none'),
	pg_has_role(c.relowner, 'USAGE'), has_table_privilege(c.oid, 'TRUNCATE')
	from pg_class c join pg_namespace n on n.oid = c.relnamespace where n.nspname = $1 and c.relname = $2 and c.relkind in ('r', 'p')`

func (d *Database) Inspect(ctx context.Context, op string, p map[string]string) (facts map[string]string, err error) {
	missing := errors.New("there is no such table, or this login cannot see it")
	failed := func(err error) error { msg, _ := explain(err); return errors.New(msg) }
	switch op {
	case "postgres.table.truncate", "postgres.table.drop":
		err = d.postgres(ctx, func(c *pgx.Conn) error {
			var id, owner, tables, views string
			var size, parts int64
			var owns, empties bool
			err := c.QueryRow(ctx, postgresTable, p["schema"], p["table"]).Scan(&id, &owner, &size, &parts, &tables, &views, &owns, &empties)
			if errors.Is(err, pgx.ErrNoRows) {
				return missing
			}
			if err != nil {
				return failed(err)
			}
			if op == "postgres.table.drop" && !owns || !empties {
				return errors.New("this login is not allowed to do that to this table")
			}
			facts = map[string]string{"Database": c.Config().Database, "Host": c.Config().Host, "Table ID": id, "Owner": owner, "Size": roughly(size),
				"Partitions that go with it": strconv.FormatInt(parts, 10), "Tables that point to it": tables, "Views that use it": views}
			return nil
		})
	case "mysql.table.truncate", "mysql.table.drop":
		err = d.mysql(ctx, func(c *sql.Conn) error {
			var db, engine, created, tables string
			var size int64
			err := c.QueryRowContext(ctx, `select t.table_schema, coalesce(t.engine, 'none'), coalesce(date_format(t.create_time, '%Y-%m-%d %H:%i:%s'), 'none'), coalesce(t.data_length + t.index_length, 0),
				coalesce((select group_concat(distinct k.table_name order by k.table_name separator ', ') from information_schema.key_column_usage k
					where k.referenced_table_schema = t.table_schema and k.referenced_table_name = t.table_name and k.table_name <> t.table_name), 'none')
				from information_schema.tables t where t.table_schema = database() and t.table_name = ? and t.table_type = 'BASE TABLE'`, p["table"]).Scan(&db, &engine, &created, &size, &tables)
			if errors.Is(err, sql.ErrNoRows) {
				return missing
			}
			if err != nil {
				return failed(err)
			}
			a, _ := d.address()
			u, _ := url.Parse(a)
			facts = map[string]string{"Database": db, "Host": u.Hostname(), "Engine": engine, "Size": roughly(size), "Tables that point to it": tables, "Created": created}
			return nil
		})
	default:
		return nil, errors.New("operation not supported")
	}
	return facts, err
}

func (d *Database) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	verb, done := "drop table ", "Table deleted"
	if strings.HasSuffix(op, ".truncate") {
		verb, done = "truncate table ", "Table emptied"
	}
	outcome := func(err error) error {
		msg, known := explain(err)
		if known {
			return errors.New(msg)
		}
		return fmt.Errorf("%w: %s", errUnknown, msg)
	}
	var err error
	switch op {
	case "postgres.table.truncate", "postgres.table.drop":
		err = d.postgres(ctx, func(c *pgx.Conn) error {
			// In a transaction, a refusal at any point leaves everything as it was.
			tx, err := c.Begin(ctx)
			if err != nil {
				return errors.New("the database did not answer")
			}
			defer tx.Rollback(context.WithoutCancel(ctx))
			// Waiting for a busy table would also block everyone behind us.
			if _, err := tx.Exec(ctx, "set local lock_timeout = '10s'"); err != nil {
				return errors.New("the database did not answer")
			}
			if _, err := tx.Exec(ctx, verb+pgx.Identifier{p["schema"], p["table"]}.Sanitize()); err != nil {
				msg, _ := explain(err)
				return errors.New(msg) // never committed, so nothing changed
			}
			if err := tx.Commit(ctx); err != nil {
				return outcome(err)
			}
			return nil
		})
	case "mysql.table.truncate", "mysql.table.drop":
		err = d.mysql(ctx, func(c *sql.Conn) error {
			if _, err := c.ExecContext(ctx, "set session lock_wait_timeout = 10"); err != nil {
				return errors.New("the database did not answer")
			}
			if _, err := c.ExecContext(ctx, verb+"`"+strings.ReplaceAll(p["table"], "`", "``")+"`"); err != nil {
				return outcome(err)
			}
			return nil
		})
	default:
		return "", errors.New("operation not supported")
	}
	if err != nil {
		return "", err
	}
	return done, nil
}
