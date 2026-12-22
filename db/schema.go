package db

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Server is what the connection's details show.
type Server struct {
	Version, Database, User string
	Size                    int64 // bytes
	ReadOnly                bool
}

func (s *Session) Server(ctx context.Context) (Server, error) {
	var v Server
	var ro string
	err := s.pool.QueryRow(ctx, `select current_setting('server_version'), current_database(), current_user,
		pg_database_size(current_database()), current_setting('default_transaction_read_only')`).
		Scan(&v.Version, &v.Database, &v.User, &v.Size, &ro)
	v.ReadOnly = ro == "on"
	return v, s.err(err)
}

// Database is one on the server, as the tree lists them.
type Database struct {
	Name, Owner, Encoding, Comment string
	Size                           int64 // bytes; -1 when the user may not connect
	CanConnect                     bool
}

// Databases are the server's databases a session can be opened on:
// templates and those closed to connections left out.
func (s *Session) Databases(ctx context.Context) ([]Database, error) {
	rows, err := s.pool.Query(ctx, `select datname, pg_get_userbyid(datdba), pg_encoding_to_char(encoding),
			coalesce(shobj_description(oid, 'pg_database'), ''),
			case when has_database_privilege(datname, 'CONNECT') then pg_database_size(datname) else -1 end,
			has_database_privilege(datname, 'CONNECT')
		from pg_database where datallowconn and not datistemplate order by datname`)
	if err != nil {
		return nil, s.err(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Database, error) {
		var d Database
		return d, r.Scan(&d.Name, &d.Owner, &d.Encoding, &d.Comment, &d.Size, &d.CanConnect)
	})
	return out, s.err(err)
}

// Schemas are the user's schemas: not pg_catalog, information_schema,
// pg_toast or the per-session temporary ones.
func (s *Session) Schemas(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `select nspname from pg_namespace
		where nspname not like 'pg\_%' and nspname <> 'information_schema' order by nspname`)
	if err != nil {
		return nil, s.err(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return out, s.err(err)
}

// Kind is what an object is.
type Kind string

const (
	Table        Kind = "table"
	Partitioned  Kind = "partitioned table"
	View         Kind = "view"
	MatView      Kind = "materialized view"
	ForeignTable Kind = "foreign table"
	Sequence     Kind = "sequence"
	Function     Kind = "function"
	Procedure    Kind = "procedure"
	Aggregate    Kind = "aggregate"
)

// Relation says whether the object has columns (tables and views).
func (k Kind) Relation() bool {
	switch k {
	case Table, Partitioned, View, MatView, ForeignTable:
		return true
	}
	return false
}

// Object is a table, view, sequence or function in a schema. Functions are
// named with their arguments, as overloads share a name.
type Object struct {
	OID     uint32
	Schema  string
	Name    string
	Kind    Kind
	Comment string
}

// Objects lists a schema's objects, by name within each kind. Partitions
// are left out, their parent stands for them, and so are identity columns'
// sequences, which are the column's.
func (s *Session) Objects(ctx context.Context, schema string) ([]Object, error) {
	rows, err := s.pool.Query(ctx, `
		select c.oid, c.relname, case c.relkind when 'r' then 'table' when 'p' then 'partitioned table'
			when 'v' then 'view' when 'm' then 'materialized view' when 'f' then 'foreign table' else 'sequence' end,
			coalesce(obj_description(c.oid, 'pg_class'), '')
		from pg_class c join pg_namespace n on n.oid = c.relnamespace
		where n.nspname = $1 and c.relkind in ('r', 'p', 'v', 'm', 'f', 'S') and not c.relispartition
			and not exists (select from pg_depend d where d.classid = 'pg_class'::regclass and d.objid = c.oid and d.deptype = 'i')
		union all
		select p.oid, p.proname || '(' || pg_get_function_identity_arguments(p.oid) || ')',
			case p.prokind when 'p' then 'procedure' when 'a' then 'aggregate' else 'function' end,
			coalesce(obj_description(p.oid, 'pg_proc'), '')
		from pg_proc p join pg_namespace n on n.oid = p.pronamespace
		where n.nspname = $1 and p.prokind <> 'w'
		order by 3, 2`, schema)
	if err != nil {
		return nil, s.err(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Object, error) {
		o := Object{Schema: schema}
		var k string
		err := r.Scan(&o.OID, &o.Name, &k, &o.Comment)
		o.Kind = Kind(k)
		return o, err
	})
	return out, s.err(err)
}

// Column is one column of a table or view.
type Column struct {
	Name, Type string
	NotNull    bool
	Default    string // or the generation expression, or "identity"
	Key        bool   // part of the primary key
	Comment    string
}

// Index is an index on a table, as CREATE INDEX reads.
type Index struct {
	Name, Def       string
	Primary, Unique bool
}

// Constraint is a foreign key, unique or check constraint, as its
// definition reads; for a reference to the table, From names the table
// that has it.
type Constraint struct {
	Name, Def, From string
	Kind            string // "foreign key", "unique", "check", "exclusion"
}

// Details are a table's or view's columns and what else the details show.
type Details struct {
	Columns      []Column
	Indexes      []Index
	Constraints  []Constraint
	ReferencedBy []Constraint
	Rows         int64  // estimate; -1 when never analysed
	Size         int64  // bytes, indexes and TOAST included
	Definition   string // a view's query, a function's source
}

func (s *Session) Details(ctx context.Context, o Object) (Details, error) {
	var d Details
	var err error
	switch {
	case o.Kind.Relation():
		err = s.relation(ctx, o, &d)
	case o.Kind == Function || o.Kind == Procedure:
		err = s.pool.QueryRow(ctx, `select pg_get_functiondef($1::oid)`, o.OID).Scan(&d.Definition)
	case o.Kind == Sequence:
		err = s.pool.QueryRow(ctx, `select format('%s, start %s, increment %s, %s to %s%s', format_type(seqtypid, null),
			seqstart, seqincrement, seqmin, seqmax, case when seqcycle then ', cycles' else '' end) from pg_sequence where seqrelid = $1`,
			o.OID).Scan(&d.Definition)
	}
	return d, s.err(err)
}

func (s *Session) relation(ctx context.Context, o Object, d *Details) error {
	rows, err := s.pool.Query(ctx, `
		select a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull,
			case when a.attidentity <> '' then 'identity' when a.attgenerated <> '' then 'generated as ' || pg_get_expr(ad.adbin, ad.adrelid)
				else coalesce(pg_get_expr(ad.adbin, ad.adrelid), '') end,
			coalesce(a.attnum = any(pk.indkey), false), coalesce(col_description(a.attrelid, a.attnum), '')
		from pg_attribute a
		left join pg_attrdef ad on ad.adrelid = a.attrelid and ad.adnum = a.attnum
		left join pg_index pk on pk.indrelid = a.attrelid and pk.indisprimary
		where a.attrelid = $1 and a.attnum > 0 and not a.attisdropped
		order by a.attnum`, o.OID)
	if err != nil {
		return err
	}
	if d.Columns, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Column, error) {
		var c Column
		return c, r.Scan(&c.Name, &c.Type, &c.NotNull, &c.Default, &c.Key, &c.Comment)
	}); err != nil {
		return err
	}
	if err := s.pool.QueryRow(ctx, `select reltuples::bigint, pg_total_relation_size(oid) from pg_class where oid = $1`,
		o.OID).Scan(&d.Rows, &d.Size); err != nil {
		return err
	}
	if o.Kind == View || o.Kind == MatView {
		if err := s.pool.QueryRow(ctx, `select pg_get_viewdef($1::oid, true)`, o.OID).Scan(&d.Definition); err != nil {
			return err
		}
	}
	if rows, err = s.pool.Query(ctx, `select c.relname, pg_get_indexdef(i.indexrelid), i.indisprimary, i.indisunique
		from pg_index i join pg_class c on c.oid = i.indexrelid where i.indrelid = $1
		order by not i.indisprimary, c.relname`, o.OID); err != nil {
		return err
	}
	if d.Indexes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Index, error) {
		var x Index
		return x, r.Scan(&x.Name, &x.Def, &x.Primary, &x.Unique)
	}); err != nil {
		return err
	}
	constraint := func(r pgx.CollectableRow) (Constraint, error) {
		var c Constraint
		return c, r.Scan(&c.Name, &c.Def, &c.From, &c.Kind)
	}
	const kind = `case contype when 'f' then 'foreign key' when 'u' then 'unique' when 'c' then 'check' else 'exclusion' end`
	if rows, err = s.pool.Query(ctx, `select conname, pg_get_constraintdef(oid), '', `+kind+`
		from pg_constraint where conrelid = $1 and contype in ('f', 'u', 'c', 'x') order by contype, conname`, o.OID); err != nil {
		return err
	}
	if d.Constraints, err = pgx.CollectRows(rows, constraint); err != nil {
		return err
	}
	if rows, err = s.pool.Query(ctx, `select conname, pg_get_constraintdef(oid), conrelid::regclass::text, 'foreign key'
		from pg_constraint where confrelid = $1 and contype = 'f' order by 3, 1`, o.OID); err != nil {
		return err
	}
	d.ReferencedBy, err = pgx.CollectRows(rows, constraint)
	return err
}
