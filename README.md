# Plystra Data

Plystra Data is an independent repository for Data-specific product behavior.

This repository owns Data domain models, persistence semantics, migrations,
Resource providers, and Data application code. The Core repositories remain
generic:

- `github.com/plystra/kernel` owns generic runtime, lifecycle, configuration,
  and public host contracts.
- `github.com/plystra/cli` owns Project discovery, validation, generation, and
  developer commands.
- `github.com/plystra/data` consumes those public contracts; Core does not
  import this repository or contain Data product code.

The repository contains the first independently verifiable Data verticals:
the shared PostgreSQL Resource and the immutable migration planner. Backend
providers own execution; the planner validates migration identity, predecessor
ordering, applied-history drift, and a canonical plan digest without opening a
database connection. PostgreSQL also exposes explicit `MigrationPlan` and
`ApplyMigrations` operations. Apply requires the exact plan digest, takes a
target-scoped transaction lock, records append-only history, and never retries
an indeterminate commit implicitly.
Fresh history is detected through a read-only catalog check, so planning never
creates schema and applying a fresh plan does not abort its transaction on a
missing history table. The approved digest is rechecked under the target lock
before creating history or running artifacts. Artifact and history writes
commit together; a failed artifact leaves neither partial schema nor history.

The `declaration` package provides the first compiler-facing logical model:
typed `Member[Access]` roots, tables, columns, constraints, indexes, queries,
atomic plans, migrations, and explicit references. `Normalize` validates the
closed model and returns a stable sorted copy; `Digest` binds that normalized
logical model without including the access Resource value or runtime secrets.
Queries and plans may name an explicit exported Go access `Method`. The
normalized model and digest preserve that mapping, and duplicate or invalid
method names fail declaration analysis. The `Method` field alone supplies
identity: Data requires exact name coverage against a type-checked authored
access Resource before accepting its analysis result, including embedded
methods; unmatched, unexported, and lifecycle methods are rejected. The access
Resource must be defined in an importable library package. A Resource defined
in `package main` is rejected during analysis with an access-contract diagnostic,
because a generated provider cannot import a Go executable. A main package may
still declare members using an imported library Resource or `declaration.NoAccess`.
A directly callable SELECT query additionally declares `Cardinality`
(`exactly_one`, `zero_or_one`, or `many`) and maps each parameter and typed result through an
exported `GoField`.
Its authored method has the shape
`Method(context.Context, Request) (Row, error)`, `(*Row, error)`, or
`([]Row, error)` respectively. `Request` and `Row` are exported named structs
whose fields exactly match the explicit mappings; nullable result fields are
`*T`. The Resource, Request and Row may be defined in separate public packages;
generated imports retain their full type identities, including packages with
the same Go package name. A directly callable `INSERT`, `UPDATE`, or `DELETE`
with explicit `RETURNING` projections and complete typed result mappings uses the same
cardinality and typed request/row shapes. Its cardinality constrains returned
rows. Without `RETURNING`, a directly callable mutation declares
`Cardinality: none` and has the exact method shape
`Method(context.Context, Request) (uint64, error)`; the `uint64` is the
affected-row count, and there is no typed row mapping. The initial validated
access scalar subset is `bool`, `[]byte`, `float64`, `int64`, `uint64`, `string`,
UUID as `[16]byte`, and timestamp as `time.Time`.
Nullable timestamp results use `*time.Time`. The PostgreSQL `TIMESTAMPTZ`
codec stores instants at microsecond precision: inputs discard sub-microsecond
digits without rounding, and returned values use UTC. The original timezone
and Go monotonic clock reading are not stored. Zero `time.Time` remains a
finite present value distinct from SQL NULL. Queries and atomic-plan inputs,
outputs, and earlier-result bindings share this codec. Infinite PostgreSQL
timestamps fail decoding and roll back without publishing partial results.
Static text defaults and literals require valid UTF-8 without NUL in current
tables, queries, CHECKs, atomic-plan bindings, frozen migration snapshots and
added columns. Invalid text fails normalization and source analysis before
emission. Empty strings, quotes, backslashes and other valid UTF-8 remain
supported; binary values continue to preserve zero bytes through the bytes codec.
Current table defaults and query literals also reject payload fields from a
different scalar kind, invalid hexadecimal bytes, and non-finite floats during
normalization and source analysis. Zero and empty scalar values remain present.
Each present current-table default must also have the column's exact scalar
kind; mismatches wrap `ErrInvalidSchema` and `ErrTypeMismatch` and produce a
type-check diagnostic before a normalized model or digest is accepted. Frozen
snapshot defaults retain their authored identity; fresh PostgreSQL lowering
independently checks each emitted default against its target column type.
`declaration.Value.ValidateLiteral` exposes the same closed-literal validation
to programmatic callers; parameter references are not literals.
Runtime `database.Argument` and `database.Value` JSON encode a nonzero
`Timestamp` as `{"seconds": -1, "nanoseconds": 123456000}`, using signed Unix
seconds and nanoseconds in `[0, 999999999]`. Both integer fields are required;
unknown fields and malformed components fail decoding. Decoding returns UTC.
Zero time omits the payload while `Kind: "timestamp"` preserves its presence.
This representation also preserves valid authored instants whose UTC year is
outside 0000-9999 across plan digests, artifacts and compiler protocol frames.
Nullable UUID results use `*[16]byte`; PostgreSQL's
native `UUID` type preserves all 16 bytes, including the all-zero UUID as a
present value distinct from SQL NULL. Generated query and atomic-plan
arguments, results, and earlier-result bindings use this same binary shape
without a UUID library dependency. UUID defaults and literals use
`declaration.Value{Kind: declaration.TypeUUID, Set: true, String: "01234567-89ab-cdef-0123-456789abcdef"}`.
The string must have the hyphenated 8-4-4-4-12 hexadecimal form; upper- and
lower-case digits are accepted, including the all-zero UUID and every bit
pattern. PostgreSQL emission uses lower-case text with an explicit `::uuid`
cast. Defaults, assignments, predicates, CHECKs, migrations and atomic plans
share this literal form. Programmatic Go callers may use `declaration.UUID`,
but helper calls remain forbidden inside authored declaration roots.
Timestamp defaults and literals use
`declaration.Value{Kind: declaration.TypeTimestamp, Set: true, String: "2026-10-25T12:34:56.123456789+09:00"}`.
The string is parsed with Go's `time.Parse(time.RFC3339Nano, ...)`, requires an
explicit timezone, and represents a finite instant. Relative values such as
`now`, infinite values, date-only text and invalid dates are rejected.
PostgreSQL emission converts to UTC, truncates to microseconds without
rounding, and adds an explicit `::timestamptz` cast. Zero time remains a
present value distinct from NULL. The authored text remains part of the
logical model and digest. Programmatic callers may use `declaration.Timestamp`;
authored roots still require keyed values and cannot call helpers.
PostgreSQL stores `uint64` as `NUMERIC(20,0)` and preserves its full
range from zero through 18446744073709551615 without floating-point conversion.
Nullable uint64 results use `*uint64`. Generated requests, rows, and atomic-plan
result bindings use the same codec. Negative, fractional, non-finite, or
out-of-range numeric results fail decoding and roll back the transaction
without publishing partial results.
Every parameter of a directly callable query must be used by an assignment,
predicate, aggregate `HAVING` expression, `LimitParameter`, or `OffsetParameter`; unused request
fields fail analysis.
Callable atomic plans accept 1-64 ordered local or explicitly imported SELECT,
INSERT, UPDATE, or DELETE query references on the same named database Resource.
`Plan.Parameters []Parameter` declares typed inputs;
each callable plan parameter maps to a unique exported request `GoField`.
Every query parameter must be used by its query and bound exactly once through
`PlanStatement.Bindings []PlanBinding`. A binding names its target `Parameter`
and supplies exactly one source: `FromParameter`, a closed literal `Value`, or
both `FromStatement` and `FromResult`. For example,
`PlanBinding{Parameter: "status", Value: Value{Kind: TypeString, Set: true, String: "active"}}`
binds a statement constant while reusing the declared parameterized query.
Literals support all eight scalars above, including zero and empty values;
`Set: true` distinguishes a present literal from an absent source. NULL,
parameter references inside `Value`, ignored payloads and mixed sources are
rejected. Bytes use hexadecimal text, floats must be finite, and strings must
be valid UTF-8 without NUL, matching the closed CHECK literal subset.
All plan parameters must be used, and source and target scalar types must
match exactly. A result binding must name a non-null result from a strictly
earlier `exactly_one` statement. Missing, duplicate, mixed, forward, self,
nullable, and type-mismatched bindings fail validation. Normalization validates
local query descriptors and the closed structure of imported references;
analysis resolves imported query descriptors before validating complete bindings,
assertions, outputs and Go method shapes. Programmatic callers can complete this
check with `Plan.ValidateQueries` using exact `declaration.Ref` keys and normalized
queries. Query-embedded `Value` literals remain supported.
Normalization sorts plan parameters and bindings while preserving statement
and output order; the logical digest binds the complete parameter/binding model.

Each SELECT statement requires explicit row cardinality and no affected-row
assertion; callable SELECTs also require explicit projections and complete
typed results. Every mutation requires an explicit `Affected` interval with
`Set: true`. A mutation with `RETURNING` additionally requires row cardinality;
without `RETURNING`, its cardinality is `none`. Callable plan methods have the
exact signature `Method(context.Context, Request) (Result, error)`, with
exported named non-generic structs. Request fields exactly match plan parameter
`GoField` mappings. `PlanOutput` mappings may select a subset of typed results
across named `exactly_one` statements into unique result fields; nullable
outputs use `*T`. Zero outputs require an empty named result struct. Unsupported
signatures and field mappings fail analysis. Accepted query and plan method
type identities are bound to the analyze result.

`postgres/compiler.CompilePlans` lowers these bindings and assertions into
typed atomic plan templates. PostgreSQL provider generation supports the
directly callable SELECTs, INSERT/UPDATE/DELETE mutations, and callable atomic
plans described below. First installation and regeneration are described below.
The `postgres/compiler.CompileSchema` lowerer turns normalized models assigned to one
database Resource into deterministic PostgreSQL schema DDL, including scalar
types, defaults, constraints, indexes, and same-Resource foreign keys; it
rejects cross-Resource foreign keys before any backend operation.
Each table may have at most one primary-key constraint, including frozen
migration tables. Multiple primary keys fail declaration normalization and
source analysis before emission. A primary key may contain multiple columns;
its authored column order is preserved. Every primary-key and UNIQUE constraint
must list distinct columns. Repeated key columns fail the same validation for
current tables and local/imported frozen migration tables before emission.
Keyless tables, additional UNIQUE constraints and repeated index columns remain
supported.
Every current primary-key column must explicitly be non-nullable, including
every component of a composite key. Nullable primary keys fail normalization
and source analysis without a model or digest; nullable UNIQUE and non-key
columns remain supported. Fresh CREATE TABLE migration lowering checks the
same requirement for emitted local/imported tables. Historical snapshot
nullability, logical digests and verified retained SQL/compiler identities stay
exact, including earlier SQL where PostgreSQL implicitly made a primary key
NOT NULL. Correct current declarations independently; additive migrations can
still use the old frozen tables as evidence without recreating them.
PostgreSQL table, column, constraint and index names, plus SELECT and RETURNING
output aliases, are limited to 63 bytes. Compilation rejects longer physical
names before returning artifacts; it never relies on PostgreSQL truncation.
Logical query, result and migration IDs retain the declaration's 128-byte limit.
Tables, explicit indexes and primary-key/unique-constraint backing indexes
share a schema-wide relation namespace, so their names cannot collide.
CHECK and foreign-key constraint names remain local to each table; indexes
with the same name in different schemas are valid.
PostgreSQL reserves `tableoid`, `xmin`, `cmin`, `xmax`, `cmax` and `ctid` for
implicit system columns. Lowering rejects these names in current column
definitions and fresh CREATE TABLE/ADD COLUMN migrations before returning any
artifacts. The restriction applies to column definitions: table, index,
constraint and query output names remain valid, as do ordinary columns such
as `oid` and `xmin-value`. Unused frozen snapshot names and retained migration
artifacts are unchanged.
PostgreSQL reserves schema names beginning with `pg_`. Backend compilation
rejects current member namespaces with that prefix and fresh `CREATE SCHEMA`
definitions from frozen migrations before returning artifacts. Logical source
analysis is unchanged. Names such as `pg`, `pgrecords`, `app_pg`, `pgx_records`
and `public` remain valid; exact retained migration artifacts are unchanged.
Each foreign key must reference exactly the columns of a primary key, unique
constraint, or unique index. Column order may differ from the target key;
subsets, supersets, repeated target columns, and ordinary indexes do not qualify.
Analysis checks that the source and target lists have the same length and each
paired column has the same declared scalar type, including imported targets.
PostgreSQL lowering repeats this type check. Different nullability is allowed;
implicit numeric conversions do not replace the exact Data type contract. Frozen
migration snapshots already enforce the same column-count and scalar rules.
Schema DDL creates all tables and indexes before adding foreign keys, including
keys backed by indexes in another active member.
Table constraints also accept `Constraint{ID: "amount-positive", Kind:
ConstraintCheck, Check: Predicate{Kind: PredicateGreater, Left:
ColumnRef{Column: "amount"}, Value: Int64(0)}}`. CHECK reuses the existing typed
predicate grammar: comparisons against a same-type column of the same table or
a closed literal, nested AND/OR, and IS NULL/IS NOT NULL. It rejects parameters,
cross-table/member references, empty expressions, ignored fields, and authored
SQL before lowering. Literals support bool, bytes (hex), finite float64, int64,
uint64, UUID and timestamp in the forms above, and UTF-8 text without NUL.
Expression depth and node counts are bounded, and normalized expressions are
deep copies included in logical digests. This is a bounded CHECK subset:
functions, arithmetic, regex, subqueries, and arbitrary SQL are not accepted.
PostgreSQL CHECK accepts TRUE or UNKNOWN, so `amount > 0` allows NULL on a
nullable column. Use `Nullable: false` for NOT NULL, or an explicit IS NOT NULL
predicate when that is the intended CHECK rule.
`postgres/compiler.CompileQueries` emits deterministic SQL for `SELECT`, `INSERT`,
`UPDATE`, and `DELETE` intent. `INSERT` may target a named primary-key or unique
table constraint on a local or explicitly imported same-Resource table. Its
closed conflict action is `do-nothing` or `do-update`. `do-update` requires a
nonempty explicit `Conflict.UpdateColumns` list; each named column must exist on
the target table and have an explicit insert assignment. The compiler emits
`ON CONFLICT ON CONSTRAINT ... DO UPDATE SET "column" = EXCLUDED."column"` only
for those columns. Cross-Resource and index targets remain unsupported.
A target table named `excluded` remains valid: `do-update` SQL aliases that
target as `target`, keeping PostgreSQL's `EXCLUDED` proposed row unambiguous.
Other target names, ordinary inserts and `do-nothing` retain their SQL form.
Every explicit `SELECT` projection requires one typed `Results` mapping per
output. A `SELECT` without an explicit projection retains its existing `*`
output and has no typed result mapping. Query predicates support comparisons,
`IS NULL`, `IS NOT NULL`, `AND`, and `OR`. Each kind has a closed field shape,
and an absent predicate cannot carry operands or nested items. An absent
predicate is valid only at the query root to omit filtering; every AND/OR
operand must be nonempty, including inside NOT. Empty children fail normalization
and source analysis with no normalized model, logical digest or emit preparation.
Invalid shapes are rejected before SQL emission.
Comparison operands use explicit `ColumnRef` values and accept either an
introduced column or a declared typed parameter/literal. Assignments accept
declared typed parameters or closed literal values. `Member.Normalize` and
`Member.Digest` validate local assignment targets before returning a model or
digest. A missing column wraps `declaration.ErrReference`; a scalar or target
nullability mismatch wraps both `declaration.ErrInvalidSchema` and
`declaration.ErrTypeMismatch`. Rejected declarations return a zero model or
empty digest. Mixed assignment forms remain schema-shape errors. Imported
target checks require resolved analysis; analysis and PostgreSQL lowering
validate both local and imported targets independently.
An `INSERT` or `UPDATE`
assignment may use `SetNull: true` to write SQL NULL to a nullable column of
any supported scalar type. It requires empty `Value`, `Increment` and
`ReplacePrefix` fields. Analysis validates local and imported target nullability;
PostgreSQL lowering repeats that check and emits literal `NULL`. For INSERT,
this overrides a column default, while omitting the assignment keeps the
default. For UPDATE, it clears the stored value. Empty text and scalar zero
values remain present values. Nullable RETURNING mappings, explicit conflict
updates through `EXCLUDED`, affected-row counts and atomic plans use the same
form. Query and plan inputs retain their non-null scalar contracts.
An `UPDATE` assignment
may instead increment a non-null `int64` target column by one, with no value
operand; `INSERT` cannot use this form. Analysis checks assignment columns
and value or increment types against local or imported target tables.
An `UPDATE` assignment may instead use
`ReplacePrefix: declaration.PrefixReplacement{Prefix: prefix, With: replacement}`
on a string column. Both operands are closed string literals or existing typed
string parameters, with `Set: true`; `Value` and `Increment` must be absent.
Only a leading match is replaced. Matching is case-sensitive, preserves Unicode
without normalization, and treats percent signs, underscores and backslashes
literally. An empty prefix prepends the replacement; unmatched values and NULL
remain unchanged. PostgreSQL lowers this form to a `CASE` with
`pg_catalog.starts_with`, `substr` and character `length`.
Every row selected by `WHERE` still counts as an UPDATE, even if its prefix
does not match. Add an explicit `PredicateStartsWith` filter when only matching
rows should be updated. The form composes with revision increments, RETURNING,
and atomic plans using input, literal or earlier-result parameter bindings.
Application code owns scope, tree invariants and authorization.
Projections, ordering, limit, offset, and cross-Resource references are
validated before lowering. Analysis checks scalar types across local and
imported predicate columns, literals, and named parameters before backend
selection; PostgreSQL lowering repeats the check before emitting SQL.
`declaration.PredicateStartsWith` (`starts-with`) filters one introduced text
column by a text literal or existing string parameter. `Right` must be empty
and `Items` absent. PostgreSQL emits `pg_catalog.starts_with(column, prefix)`;
percent signs, underscores and backslashes are literal characters. Matching is
case-sensitive and does not normalize Unicode. An empty prefix matches every
non-null text value, including empty text; a NULL column remains SQL unknown
and does not pass this filter. It composes with existing AND/OR predicates,
joins and SELECT pagination, and can filter UPDATE or DELETE targets. CHECK
and HAVING do not accept this predicate. Tree delimiters, scope and authority
remain application-owned; a prefix alone does not establish subtree access.
`declaration.PredicateContains` (`contains`) uses the same closed text-column
and literal/parameter shape to match a complete substring at any position.
PostgreSQL emits `(pg_catalog.strpos(column, needle) > 0)`. Percent signs,
underscores, backslashes and quotes retain their literal meanings; matching
is case-sensitive without Unicode normalization. An empty needle matches all
non-null text, including empty text. A NULL input remains SQL unknown, even
with an empty needle, and does not pass WHERE. Imported and joined columns,
AND/OR, SELECT pagination, UPDATE/DELETE and atomic plans use the same form;
CHECK and HAVING reject it. Protocol parsing, attribute mapping, case
preparation, scope and authority remain application-owned.
`declaration.PredicateNot` (`not`) negates exactly one nonempty query predicate
in `Items`; `Left`, `Right` and `Value` must be entirely empty. It composes with
comparisons, null checks, all text matches, AND/OR and nested NOT, preserving
the child's typed parameters and introduced-column validation. PostgreSQL emits
`(NOT (<child SQL>))` without simplifying or coercing NULL: TRUE becomes FALSE,
FALSE becomes TRUE, and UNKNOWN remains UNKNOWN. WHERE retains only TRUE.
It supports joins, pagination, UPDATE/DELETE and atomic plans. CHECK and HAVING
reject NOT, including when nested. Protocol missing-value and case rules remain
domain-owned; this primitive alone does not establish protocol conformance.
`declaration.PredicateEndsWith` (`ends-with`) uses the same closed text operand
shape to match a complete suffix, including a whole-value match. PostgreSQL
emits `(pg_catalog.right(column, pg_catalog.length(suffix)) = suffix)`, reusing
the same typed parameter placeholder at both occurrences. Length and slicing
use characters, preserving multibyte text. Matching is case-sensitive without
Unicode normalization or wildcard interpretation. An empty suffix matches
every non-null string, including empty text; NULL remains SQL unknown and is
excluded by WHERE. It composes with AND/OR, imported and joined columns,
pagination, mutations and atomic plans. CHECK and HAVING reject it. Domain
adapters own protocol parsing, case preparation, scope and authority.
Ordinary `Ordering.Column` names a source column, even when a projected output
has the same name. Without joins, lowering qualifies a shadowed source column
with its table name so PostgreSQL cannot sort by a different output value.
Queries without that collision retain their SQL form. Grouped ordering continues
to name projected outputs under the separate grouped-query rules.
`Query.Distinct: true` is SELECT-only and removes duplicate complete projected
rows before ordering, limit and offset. It uses PostgreSQL's equality and NULL
semantics: repeated NULL outputs collapse, while NULL and empty text differ.
Joining several matching rows can therefore return one projected record without
shrinking a page after generation. Projecting a joined value keeps rows whose
complete outputs differ. For an ordinary explicitly projected DISTINCT query,
each ordering source column must also be projected; aliases do not change that
source-column rule. Grouped ordering retains its existing output-name rules.
`Query.Distinct` applies to final aggregate output rows and does not deduplicate
aggregate inputs. Aggregate-input DISTINCT uses the projection form below;
`DISTINCT ON` remains unsupported.
Logical `SELECT DISTINCT *` remains supported without typed access or plan
acceptance; joined queries project only the base table's columns and can order
only by those columns. False is omitted from model JSON and query metadata;
existing queries retain their SQL and digest form.
`SELECT` queries can declare ordered `INNER` and `LEFT` equality joins through
`Query.Joins`. Each join names one new table and requires one equality in `On`.
Optional `And: []declaration.JoinCondition{...}` adds equality conditions to
that same `ON` clause in authored order. For every pair, `Left.Table` explicitly
names the base table or a prior join, and `Right.Table` explicitly names the
new table. Columns must exist and have matching scalar types; all referenced
members must use the same selected database Resource. For example, join on
record ID in `On` and add tenant and zone equalities in `And` to match a
composite association. Keeping those conditions in `ON` preserves unmatched
base rows under a `LEFT JOIN`; putting them in `WHERE` can remove those rows.
Normal SQL equality applies: NULL does not match NULL. An unmatched LEFT JOIN
still yields nullable joined outputs. Normalization copies the condition slice,
counts its nodes toward the existing limit and binds it to the logical digest.
An empty `And` is omitted from JSON and retains the existing single-key SQL form.
SELECT projections and
ordering may explicitly name the base table or an already introduced join
table; the SQL lowerer uses stable aliases and qualifies those columns
deterministically. Predicates may compare columns from the base or an already
introduced join table, or compare an introduced column with a typed value;
each closed `COUNT` output may project `*` or an introduced column with an
explicit alias and one required non-null `int64` result mapping. Each closed
`MIN` or `MAX` output projects one introduced `int64` column with an explicit
alias and one required nullable `int64` result mapping. These
inputs are checked during analysis even when the column belongs to an imported
member; PostgreSQL lowering repeats the type check before emission. The
closed `SUM` output accepts one introduced `float64` column with an explicit
alias and required nullable `float64` result mapping; integer `SUM` is not
supported because PostgreSQL widens `bigint` sums to `numeric`. Its input is
checked during analysis and again during PostgreSQL lowering. The ungrouped
forms may combine one or more aggregate outputs with no ordinary
projection, aggregate ordering, limit, or offset. A bounded grouped SELECT
may project one or more columns from the base or introduced `INNER`/`LEFT`
join tables, named by matching `GroupBy` columns, plus one or more `COUNT`,
`MIN`, `MAX`, or `SUM` outputs. It emits deterministic ordered `GROUP BY` columns
and matching typed result mappings. Explicitly imported join tables must use
the same selected database Resource. A grouping output from the nullable side
of a `LEFT JOIN` remains nullable even when `HAVING IS NOT NULL` filters rows.
Grouped ordering names only projected output names without table qualifiers;
PostgreSQL emits an alias-qualified grouping column for joined queries, a
base-table-qualified column without joins, or an aggregate expression. Grouped
queries may use literal or parameterized `LIMIT` and `OFFSET` when
ordering includes every projected grouping key; an aggregate output may precede
those keys. Explicit
zero bounds are allowed. Values without their presence flag or beyond
PostgreSQL's signed 64-bit range are rejected before SQL emission. An ungrouped
aggregate query still cannot use ordering, limit, or offset. A grouped query may
filter its projected grouping columns or any aggregate output through
`Having`, using the closed comparison, `IS NULL`,
`IS NOT NULL`, `AND`, and `OR` predicate forms. HAVING references are
unqualified output names; the lowerer substitutes the validated column or
aggregate expression rather than relying on PostgreSQL SELECT aliases in the
HAVING clause. Literal and named parameter operands must match the referenced
output's scalar type; analysis checks grouped output comparisons before backend
selection, and PostgreSQL lowering repeats the check. A comparison against
another output requires an entirely empty `Value`; null checks require empty
`Right` and `Value` fields. Even a value with `Set: false` cannot carry an
ignored parameter, scalar kind or payload. This applies inside nested Boolean
predicates and prevents discarded operands from counting as used request fields.
An ungrouped aggregate SELECT may use the same HAVING forms over its projected
aggregate outputs. It produces one row only when HAVING is TRUE; FALSE and SQL
UNKNOWN remove that row. `COUNT(*) = expected` can therefore check an empty
input with expected zero. The same predicate over grouped input would have no
group to retain. Result scalar types and nullability remain unchanged; HAVING
does not make nullable MIN/MAX/SUM results non-null. Ungrouped aggregates still
reject ordering, limits and offsets. Ordinary non-aggregate queries and
mutations reject HAVING.
An exactly-one atomic-plan statement can use this aggregate condition as a
count guard: a mismatch aborts the transaction and rolls back earlier writes
without publishing partial output. Matching counts alone do not establish
unchanged row identities or revisions; the application must cover those facts
explicitly in its predicates and plan.
`COUNT(column)` ignores NULL values, including unmatched LEFT JOIN rows;
`COUNT(*)` counts joined rows. `MIN`, `MAX`, and `SUM` are nullable because an
empty input (or no non-null values) produces SQL NULL. Other aggregate functions
remain unsupported. `COUNT(*)` cannot name a table; count an
introduced column to exclude unmatched LEFT JOIN rows. Queries without joins
retain their existing SQL bytes.

An explicit `COUNT` column projection may set `Distinct: true`, for example
`declaration.Projection{Aggregate: declaration.AggregateCount, Distinct: true, Column: "member-id", Alias: "members"}`.
It emits `COUNT(DISTINCT column)` and returns a non-null `int64`, including
zero for empty or all-NULL input. PostgreSQL equality deduplicates non-null
values; zero and empty text remain present, and NULL is excluded. Count an
entity's identifying column within the query's explicit scope to avoid counting
the same entity repeatedly through joined associations. The flag supports all
eight column scalars, local or explicitly imported same-Resource tables,
joins, grouped and ungrouped HAVING, grouped ordering/pagination and atomic
plans. It is rejected on `COUNT(*)`, ordinary projections, other aggregates and
mutation outputs. It counts one column, not tuples or complete rows. Absent or
false omits the flag from model and artifact JSON and preserves ordinary COUNT.

A SELECT may declare `LimitParameter: "page-size"` to use one existing named
`int64` parameter as its row limit. That parameter maps to an authored `int64`
request field and may also appear in predicates. `LimitParameter` is exclusive
with `HasLimit` and a nonzero literal `Limit`; it is not an expression or a
separate parameter inventory. PostgreSQL emits the parameter's existing
positional placeholder. Zero returns no rows; positive values through
9223372036854775807 are accepted. The existing grouped ordering requirements
still apply, and ungrouped aggregates and mutations cannot use this bound.
`OffsetParameter: "skip"` likewise names one existing `int64` parameter and
is exclusive with `HasOffset` and a nonzero literal `Offset`. Zero skips no
rows; positive values through 9223372036854775807 skip that many ordered result
rows before applying LIMIT. It can be used without LIMIT, with a literal LIMIT,
or with `LimitParameter`; both may reference the same existing parameter.
The existing grouped ordering requirements apply, and mutations and ungrouped
aggregates reject this bound. Applications own stable ordering and protocol
index conversion; Data neither interprets one-based indices nor clamps values.

Atomic plans can bind either bound through a plan input, a closed `int64` literal,
or an earlier non-null `int64` result from an `exactly_one` statement under the
existing binding rules. A statically negative plan literal fails resolved
declaration validation. PostgreSQL rejects a negative live input or earlier
result during execution; the Resource returns `database.ErrInvalidPlan`,
publishes no partial results, and rolls back earlier statements. It does not
clamp or retry the request. Query metadata retains `limit_parameter` and
`offset_parameter` when set; absent fields preserve earlier SQL and metadata.
`postgres/compiler.CompileMigrations(members, compiler, history)` lowers
immutable migration operations into planner-validated SQL artifacts with logical
and compiled digests, predecessor identity, compiler identity, and PostgreSQL
backend identity. Every authored migration requires its own `Snapshot` of
`MigrationSchema` values: the namespace and table definitions used by that
migration, including referenced foreign-key tables. Empty `Member` names the
owning member; other members must be explicit imports assigned to the same
database Resource. These definitions are independent of today's `Model.Tables`
and namespace. A later column addition cannot change an earlier CREATE TABLE.
Create-table includes the snapshot table's constraints and indexes; add-column
uses a snapshot of the table before that addition; create-index validates its
columns against that migration's snapshot. Operations execute in authored order.
New create-table SQL emits its indexes before foreign keys, so a unique index
can support a self-reference. Foreign-key target keys come from frozen snapshot
tables or an explicit preceding create-index operation in the same migration;
today's model and later operations cannot supply missing historical keys.
Fresh migration lowering validates only the physical names emitted or referenced
by its operations, and rejects duplicate relations emitted within that artifact.
Unused snapshot names and target-key evidence IDs are not emitted SQL names.
Fresh SQL lowering validates each emitted default as a closed scalar literal
after retained-artifact verification and reuse. Historical snapshots keep their
authored payload fields and logical digests, including fields an earlier compiler
ignored; this does not permit those fields in current defaults or new SQL.
Retained migration SQL and its original compiler identity remain unchanged.
Snapshot tables, namespaces, imported references, and operation fields are
validated and included in the immutable logical migration digest.

`MigrationOperation{Kind: MigrationAddConstraint, Table: Ref{Symbol: "records"},
Constraint: ...}` adds a named CHECK using that same typed constraint. This
operation currently supports CHECK only and validates against the frozen table
snapshot before the addition; columns introduced by another operation are not
implicitly added to that snapshot. It emits immediate `ADD CONSTRAINT ... CHECK`
validation, without `NOT VALID`. Existing violating rows abort the complete
transactional apply, including earlier DDL and migration-history writes. Repair
the rows and retry the unchanged artifact with a freshly verified plan approval.
Existing snapshots and applied artifacts must never be edited to retrofit a
CHECK: append a new migration (for example, migration 2 after an initial schema).
Absent CHECK/add-constraint fields retain the previous JSON representation and
therefore do not change earlier logical digests.

`compiler.MigrationHistory` carries retained exact SQL artifacts and the observed
applied prefix. Use an empty value only for a target with no observed history.
Each applied identity requires a retained artifact; missing, corrupt, duplicate,
deleted, or changed historical evidence blocks compilation. Retained definitions
must match the authored identity, version, predecessors, and logical snapshot
digest, and their SQL must match the original artifact checksum. The compiler
reuses their exact bytes and original compiler identity while compiling new
migrations with the selected compiler. The planner compares each history entry
with that artifact's original compiler, and approval still binds the currently
selected compiler. Callers must read the target's current history and supply
the retained artifacts; filesystem history storage and command orchestration
remain incomplete. The backend re-reads current history under its apply lock.
`postgres/compiler.CompilePlans` lowers ordered local or imported SELECT and mutation
queries into `PlanArtifact` values. Each artifact includes the normalized plan
`Definition` and an unbound runtime `Plan`. Query parameters follow normalized
PostgreSQL placeholder order; bindings become typed literal arguments, named
input references or typed references to an earlier result's projected column, including `RETURNING`
aliases. Mutations preserve their affected-row intervals independently of row
cardinality. SELECT and RETURNING results retain width, scalar kind and
nullability for validation inside the transaction. The eight access scalars are
supported; other scalar codecs are rejected. Imported queries require an active,
explicitly imported member assigned to the same database Resource. Query symbols
remain scoped to their owning members, and earlier results remain scoped to
their statements even when queries reuse the same result IDs with different types.
The artifact digest binds the complete normalized declaration and runtime
template, including request fields, output mappings, bindings and assertions.
Compilation validates templates with temporary typed probes but returns no
invented input values. Callers must bind every declared request input before execution.
Literal bindings remain driver parameters; they are never interpolated into
query SQL. Generated methods construct the same typed arguments directly in
Go, including fresh byte slices and the existing UTC microsecond timestamp codec.
Generated plan methods bind these templates through authored access contracts.
Data-owned installation and regeneration are described below.

The runtime `database.Plan` can bind an argument to a prior result with
`database.ResultArgument(kind, statementID, zeroBasedColumn)`. Validation
requires an earlier exactly-one row-producing statement, an explicit matching
non-null result-column contract, and no simultaneous literal payload. Forward,
self, missing, nullable, multi-row and type-mismatched references fail before
pool acquisition. PostgreSQL resolves these values only within that one
SERIALIZABLE transaction. A row-producing mutation may also carry its explicit
affected-row assertion; both returned-row cardinality and the backend command
count must pass before commit. Any downstream statement, decode, assertion or
cancellation failure rolls back all prior effects and publishes no result.
These runtime result references do not activate Data members or install Project
artifacts; explicit member imports and compiler-owned composition are separate.
Named request values can be bound with `database.InputArgument(kind, inputID)`
and `Plan.Inputs`. Every supplied input must be a closed, non-null scalar of the
expected kind and be referenced; missing, unused, nested, mixed-source or excess
inputs fail before pool acquisition. Inputs remain driver parameters and may
be reused across statements. A parameterized template with no bound inputs is
not executable. Compiled templates must never contain actual request secrets.
Mutation queries may additionally declare explicit `Returning` projections and
typed `Results` mappings. Data analysis validates returned columns and result
scalar types and nullability, including imported tables. The lowerer emits
deterministic PostgreSQL `RETURNING` clauses and rejects result sources whose
scalar type or nullability does not match the selected table column. Result
mappings also drive the typed mutation access providers described below.
Staged query artifacts and their manifest entries include the declaring query
operation, group-by, optional HAVING, and projection aggregate descriptors,
parameters in PostgreSQL positional order, and typed result metadata.
The `analyzer` package statically discovers directive-bound declaration roots
from a caller-supplied, module-relative source snapshot. Every package has a
required closed `root_eligibility` value: `eligible` packages may contribute
roots, while `support` packages provide declarations and imports for type
checking but cannot contribute roots, even if they contain Data directives.
The marker is part of the snapshot and analyze input digests. The analyzer
type-checks the snapshot without executing package initialization, accepts
only the closed literal grammar, records deterministic source provenance,
validates discovered Resource or `NoAccess` types, decodes and normalizes the
complete member model, validates imported member targets, reference kinds, and
acyclic member imports, and checks explicit `SELECT` result scalar types and
nullability against local and imported projections, including `LEFT JOIN`
outputs. For callable plans, it decodes parameters and statement bindings,
validates binding sources and assertions, and matches request fields and
outputs against the authored method's named structs. Output types are resolved
by both statement and result identity, so different statements may reuse a
result name. It returns bounded structured diagnostics. It does not
read the host filesystem, import the Core CLI, or write generated
artifacts. The packages are Data-owned and have no dependency on Core CLI
implementation packages.

The pure `postgres/compiler` package owns SQL lowering and does not import the
runtime `postgres` provider. The public compiler command's build dependency
closure excludes Kernel and CLI. It installs both from the checkout with
`GOWORK=off`, `GOPROXY=off`, and an empty module cache, and from a versioned
module archive through a file proxy with no source checkout and an empty module
cache. The runtime `postgres.New` provider remains a separate consumer of
Kernel's Secret contract; these are local publication-consumption checks, not
remote publication or stable-release evidence.

The `database` package exposes bounded backend errors for not-found,
uniqueness or exclusion conflict, foreign-key violation, concurrent mutation,
unavailability, timeout, resource exhaustion, indeterminate commit outcome,
and internal backend failure. The PostgreSQL provider maps SQLSTATE and context
failures to these categories without exposing SQL text, DSNs, driver messages,
or backend payloads. A commit acknowledgement failure remains
identifiable through `errors.Is(err, database.ErrResultUnknown)` and carries
Kernel's `invocation.NewResultUnknown` runtime marker, including through
`invocation.NewSemanticError`. It is never silently converted into a confirmed
rollback or retried by the provider. An exactly-one lookup with no rows
preserves `ErrNotFound`; a server-confirmed rollback is a known failure.

Execution-stage statement failures carry `*database.StatementError` with the
exact declared `StatementID` and normalized `Err`. Use `errors.As` to identify
the failed guard and `errors.Is` to inspect its category, including after domain
semantic translation. Error text retains the existing safe category without
rendering the statement ID or backend payload. Direct query calls use the query
ID; atomic plans use the authored plan statement ID. Validation, pool
acquisition, transaction start and commit failures remain plan-level errors.
A statement ID does not imply a known rollback: `ErrResultUnknown` still retains
the Kernel completion marker and must not be relabeled as retry-safe.

For example, a plan can insert a receipt, look up the target, conditionally
advance its revision, and finalize the receipt. Both missing-target and stale
revision paths retain `ErrNotFound`, but the caller can map only the failed
revision statement to its own `revision_changed` semantic code. Earlier writes
roll back and no provisional result is returned. Data does not infer that
business meaning from the column name or retry either failure.

`database.Plan.Validate` accepts only the closed query cardinalities and
argument kinds (including explicit `ValueNull`). PostgreSQL validates these
inputs before acquiring a connection or beginning a transaction; unknown or
empty argument kinds cannot silently become SQL NULL. Direct `Statement.Args`
literals, like `Plan.Inputs`, may carry only their selected scalar payload;
other nonzero fields or an unrelated non-nil byte slice are rejected with
`ErrInvalidPlan`. Explicit NULL carries no payload and remains distinct from
present zero/empty scalars. NULL is still forbidden in `Plan.Inputs`.
A malformed later argument rejects the complete plan before any earlier
statement runs, returns no result and has no `StatementError` provenance.

The `protocol` package and `cmd/plystra-data-compiler` provide the bounded
`plystra.data-analyze/v1` phase. Requests carry an exact compiler identity,
including the selected Go Module `h1:` checksum and raw distribution-manifest
digest, Go build context, limits, and an input digest binding both the build context
and a private source-snapshot manifest. The manifest names one private root
and carries package eligibility, module-relative file paths, byte counts,
content digests, selected standard-library export identities, Resource
contracts, and analysis limits; source and export bytes stay out
of the protocol frame. `protocol.WriteSnapshot` stages a validated in-memory
inventory into a new private root, and the compiler rechecks every listed file
before analysis. Symlinks, changed bytes, unsafe paths, and out-of-bounds
snapshots are rejected. The published bounds allow at most 4,096 source files,
64 MiB total source bytes, 4 MiB per source file, and 512 bytes per source path.
Standard-library `gc` export inputs have separate bounds of 1,024 packages,
128 MiB total, and 16 MiB each. The analyzer resolves standard imports only
from verified staged exports, handles `unsafe` intrinsically, applies target
architecture sizes, and rejects reached cgo packages without a supported type
input. It never uses ambient package type lookup.
Responses contain normalized member models with their roots, provenance,
diagnostics, and output digests. `project.StageAnalyzeInput` obtains the
Go-selected source closure and standard-library `gc` exports for the selected
Project toolchain, target build context, and tags, then verifies their private
snapshot without compiling authored packages. It discovers Resource directive
identities only from selected Plystra Project modules in that source closure
and includes them in the snapshot digest; the analyzer checks the referenced
Go access type. This does not yet establish complete Core Resource contract
compatibility or generate an access provider.
`project.AnalyzeCurrentProject` builds the verified versioned compiler from the
Project module graph with
`GOWORK=off`, sends one bounded analyze frame, validates the response, and
rechecks compiler selection and source inputs before returning. It does not
compile authored packages or install Project artifacts. Authored access
Resource members can now be analyzed. The separate emit phase stages supported
query and atomic plan providers. `project.PlanCurrentProject` orchestrates read-only
analysis and emission. First installation and read-only drift checks are described below.

The compiler command writes no generated files and emits no non-protocol
stdout. The distribution contract is recorded in
`plystra-data-compiler.json`.

The command also implements `plystra.data-emit/v1` for the currently supported
PostgreSQL schema, query, and migration SQL and bounded typed query/plan access
providers. An emit request carries the accepted
analyze-result digest, the frozen Data generation-input digest, and explicit active
member assignments to selected `data.database/v1` Resource instances and
`postgres/v1` backends. Optional `migration_history` entries bind retained
artifacts and observed history to one selected Resource. Their artifact
inventory is canonicalized while applied-history order is preserved; both are
bound into the input digest. The input digest binds these facts to the exact
compiler identity and Go build context. For each selected instance, the compiler returns
in-memory staged `schema/schema.sql`, query SQL, immutable migration SQL,
`providers/<member-id>/provider.go` for each supported access Resource, and a
`manifest.json` under its allowed `dataaccess/<instance>/` root. Every
artifact includes mode, bytes, SHA-256 digest, owning members, Resource,
provider, backend, compiler, and frozen-model provenance. Each migration SQL
artifact also carries its immutable Definition: member-local identity, version,
predecessors, logical declaration digest, compiled artifact digest, compiler,
and backend. The manifest binds logical member digests and the instance's
artifact inventory, including each migration Definition. The response validator
compares staged migration Definitions with the accepted analyzed member models
and verified retained history, preserving historical SQL and compiler identity
rather than recompiling it. The staging envelope records the current emit
compiler separately from the migration Definition's original compiler. The
validator independently recompiles expected schema and query SQL
digests and generated provider source from those models, accepted access type
identities, and active Resource assignments, requires migration
SQL bytes to match their accepted compiled artifact digests, rejects migration
metadata on other artifacts, and checks identity, output digest, paths,
ownership, byte digests, and manifest consistency before any caller installs
output. Each plan artifact must decode as exactly one closed JSON document
matching the accepted plan metadata. Unknown fields, malformed scalar payloads
and trailing JSON or garbage are rejected even if every byte and manifest digest
has been recomputed.
Frames are limited to
16 MiB, with at most 4,096 artifacts, 4 MiB per artifact, and 512 bytes per
artifact path. The compiler does not read source files or write generated files
during emit.

`postgres/compiler.CompileAccessProviders(members, acceptedRoots)` is the pure
Go provider generator used by emit. It returns deterministic source, path,
owning member, and byte digest. Every provider includes a compile-time
assignment to its authored access Resource and an ordinary directive-bound
`New(database database.Resource) (*Provider, error)` constructor. It borrows
the existing Resource without acquiring a pool or owning lifecycle hooks.
Generated query methods submit single-statement `database.Plan` values with literal
compiled SQL, parameters in normalized PostgreSQL placeholder order, complete
result-column contracts, and explicit cardinality. They preserve backend
errors and decode fields by projection source and explicit `GoField`, checking
statement count, row width, scalar kinds, nullability, and cardinality before
publishing typed results. Byte parameters and results are copied; zero-length
`ValueBytes` is non-null bytea, while SQL NULL requires `ValueNull`.

The supported generated methods are parameterized or parameter-free SELECTs
and INSERT/UPDATE/DELETE mutations. Explicit SELECT or `RETURNING` projections
use `exactly_one`, `zero_or_one`, or `many` cardinality with typed `Row`, `*Row`,
or `[]Row` returns and the five validated access scalars (`bool`, `[]byte`,
`float64`, `int64`, `string`), including `*T` nullable fields. Mutations without
`RETURNING` use `none` cardinality and return the actual `uint64` affected count;
the generated statement accepts every count including zero and rejects backend
row output. Direct mutations add no implicit restrictive affected-row assertion.
Callable plan methods submit every ordered SELECT/mutation statement in one
`Exec`, binding copied request inputs and earlier results.
They preserve all cardinality, typed-column and independent affected-row
assertions, decode named outputs across statements (including nullable and
byte results), and support named empty result structs for no-output plans.
Backend failures, including indeterminate commits, propagate without partial
typed output or retries. Provider-side validation rejects malformed result
inventories; the PostgreSQL Resource enforces result/assertion contracts before
commit. Named generated-public-contract tests run normal/race, and disposable
PostgreSQL tests exercise generated mutations, zero/multiple affected counts,
RETURNING cardinality rollback, and plan commit and later-conflict rollback.
An ordinary downstream integration member may explicitly import multiple visible
members and declare its own queries against their tables, including typed joins.
A callable atomic plan may reference local or explicitly imported queries;
it cannot call another plan. Every imported member requires explicit activation on the same
named database Resource. Tables retain their upstream owners. Named public
compiler/provider regressions cover two independent upstream members, a joined
read, and a two-table plan whose final-statement conflict rolls back the earlier
insert on real PostgreSQL. Missing imports, invisible members, inactive imports,
cross-Resource assignments, and restricted access-type paths are rejected.
An import grants no business authorization or implicit activation; downstream
code remains responsible for its domain's permitted access and predicates.
A Resource containing incomplete accepted method metadata rejects the whole
emit result; generation never silently omits a method. Emit validates generated source
against accepted intent even when a changed artifact, manifest, and response
are rehashed consistently.

Access contracts and their named request/row types must use public import
paths. This portable-provider subset rejects an exact `internal` or `vendor`
path segment before successful emit, even when that package is importable by
the authored member. Emit has no consumer package identity and cannot assume
that downstream `dataaccess/` output has the same visibility. Move these
public types to an ordinary public package; similarly spelled public segments
such as `internalized` remain supported.

Emit itself writes no application files. The Data-owned `generate` command
provides first installation, verified updates and read-only drift checks outside
the generic Core CLI. Installed migration definitions and SQL are retained
without inferring database application history. This
bounded provider subset does not complete AuthN/AuthZ persistence or their
domain-specific security workflows.

The independent `plystra-data inspect compiler --project DIR` command selects
the exact `github.com/plystra/data` version from the Project's Go module graph
with `GOWORK=off`. It rejects Data module replacements, verifies the selected
module source against the full `h1:` checksum recorded in the Project's
`go.sum`, validates the distribution manifest, and reports the raw manifest
digest and Project-selected Go toolchain. `--format json`
emits `plystra.data-compiler-inspection/v1`; `--offline` requires a warm module
cache and never uses the network. A Project without the selected version's
full-module `go.sum` entry must first acquire that checksum through Go's module
workflow. Inspection does not invoke the compiler, analyze declarations,
generate providers, or modify Project files.

The Data-owned `project.ParseAssignments` parser accepts the closed
`plystra.data.yaml` `data.members` mapping with exact versioned member IDs,
database Resource instance names, and optional access Resource instance names.
`plystra-data inspect assignments --project DIR` reads that document without
changing Project files and lists assignments in member-ID order. Use
`--format json` for a `plystra.data-assignments/v1` result. Duplicate keys,
unknown fields, invalid names, duplicate access names, and access names that
collide with an assigned database Resource are rejected. Assignment inspection
does not analyze declarations, select a compiler, activate members, generate
providers, or install artifacts; use the separate Data-owned analysis and
planning commands for validated in-memory output and `generate` for first installation.

`plystra-data inspect sources --project DIR` reads the selected Go module graph
and reports Go-selected authored files in packages with active `//plystra:data`
directives across the current and dependency Plystra Projects. It excludes
generated output, `dataaccess/`, vendor, test, fixtures, hidden, and
nested-module trees;
the selected package files follow ordinary build constraints without requiring
a successful build or a prior generated provider. Applicable `go.work`
selection and `GOFLAGS` build tags are honored; `--tags` overrides the latter.
Go source overlays, alternate module files, and `-toolexec` supplied through
`GOFLAGS` are rejected because they would bypass the recorded source snapshot.
The command checks every versioned Project module source against a complete
`h1:` entry in Project `go.sum` or applicable `go.work.sum` before inspecting
it. Local replacements and workspace modules retain their source origin.
Text and `plystra.data-source-inventory/v1` JSON output contain module version,
replacement and checksum provenance, selected paths, sizes, digests, and Go
build context, never source bytes. `--offline` requires the relevant module
sources to be cached. The scan also rejects authored packages that import
`dataaccess/` even when they contain no Data directive. Default inspection
reports declaration packages only; it does not validate authored access
Resource contracts, invoke the selected compiler, or install Data output.

`inspect sources --closure` additionally follows the Go-selected imports of
each Data root package and reports non-standard dependencies as `support`
packages. Those packages cannot contribute Data roots; selected source bytes
and versioned module identities are checked under the combined source-snapshot
bounds. The output is a read-only source inventory, not yet a compiler-ready
analyze request: selected-toolchain standard-library type data, cgo input, and
compiler invocation are not supplied by this command.

`plystra-data inspect inputs --project DIR` obtains the selected source closure
and its standard-library exports, stages and verifies a private snapshot, and
removes that temporary snapshot after inspection. `--tags` and `--offline`
follow source inspection. Text reports selected input counts;
`plystra.data-input-inspection/v1` JSON also lists standard export and selected
Resource contract identities and the build context. Both include the Go
toolchain, source-package count, and root-independent snapshot digest without
exposing source bytes, export bytes, private paths, or build-cache paths. An authored
package need not build for this type-input acquisition to succeed. This
inspection does not select or invoke the exact Data compiler, accept a member
model, or install generated access.

`plystra-data analyze --project DIR` selects the exact Project-pinned Data
compiler, stages selected source and standard type inputs, and returns a
validated analysis result. `--format json` emits
`plystra.data-analysis/v1`; `--tags` and `--offline` follow input inspection.
The selected Data module's full checksum must be present in Project `go.sum`.
Accepting a digested analysis result reopens the retained private snapshot,
verifies its source and selected standard exports, and repeats static analysis
for the recorded target architecture. Returned roots, including normalized
models, declaration provenance and exact query/plan method types, must match
the source-derived roots; source errors cannot be reported as success by
dropping diagnostics and recomputing a digest. Duplicate and over-limit roots
are discovered in package-path order, preserving deterministic rejection.
Callers of `protocol.ValidateAnalyzeResponse` must keep the snapshot available
until validation finishes. The command owns that lifetime and still executes
no authored initialization or application tests.
The command leaves Project files unchanged and does not emit or install
generated access, activate members, or alter Core selection.

`plystra-data check assignments --project DIR` reads the closed
`plystra.data.yaml` document and invokes that same selected analyzer before
validating explicit member activation. It requires each assigned member to
have an accepted root, enforces access-instance and per-database namespace
ownership, and requires every import of an active member to have its own
assignment to the same database Resource. Visible unassigned roots remain
dormant. `--format json` emits `plystra.data-activation-check/v1` with sorted
active members and their logical-model digests; `--tags` and `--offline` have
the same meaning as for `analyze`. The check is read-only and does not verify
that named database instances exist, select a backend, generate a Resource
provider, or install Data artifacts.
The `project.ValidateDatabaseSelections` API accepts the Core CLI's generic
configured-Resource facts after active-member validation. It requires each
assigned database instance to have a visible `data.database/v1` provider at
`github.com/plystra/data/postgres.New` and selects `postgres/v1`; an invisible
generated access provider remains permitted. This API does not invoke the CLI,
validate the complete application graph, or install files.

`plystra-data check resources --project DIR` runs the selected Data analyzer,
validates explicit member activation, and invokes the installed `plystra`
command's generic configured-Resource inspection. Every assigned database must
select the visible `github.com/plystra/data/postgres.New` provider for
`data.database/v1`; absent generated access providers do not block this check.
The command uses the default Core configuration selection and current Go build
environment, with `--offline` restricting both processes to cached inputs.
`--format json` emits `plystra.data-resource-check/v1` with active members and
name-sorted database selections. It is read-only and does not validate full
access method shapes, generate access, or install output. Install a compatible
Core CLI as `plystra` on `PATH` before using this command.

`plystra-data plan --project DIR [--format text|json] [--offline]` produces a
validated in-memory Data artifact plan, including when `dataaccess/` is absent.
It reads the same default Core configured-Resource facts, exact Project-selected
compiler, authored declarations, and `plystra.data.yaml` assignments. It builds
the verified compiler once and invokes its analyze and emit phases; it never
uses a compiler from `PATH`, compiles authored packages, runs application tests,
or executes authored initialization. `--offline` requires cached module and
toolchain inputs for both Data and Core inspection. A compatible `plystra` must
be on `PATH`.

`project.PrepareEmitRequest` validates accepted analysis, active-member closure,
and PostgreSQL database selections before building the emit request. The frozen
generation-input digest binds the Project module, source/type snapshot, analyze
result, exact compiler, Go build context, active access-instance assignments,
and configured Resource provenance. Unassigned declarations remain dormant.
`project.PlanCurrentProject` validates the complete compiler response and
rechecks compiler, source/type, module, workspace, and assignment inputs. The
command also rechecks Core configured-Resource facts before returning output;
changed inputs or rejected analysis/emission return no artifact plan.

JSON output has schema `plystra.data-emit-plan/v1` with the validated `request`
and `response`, including artifact bytes and provenance; text lists artifact
paths and digests. Planning changes no Project files, selects or binds no Core
Resource, and installs nothing. It validates existing per-Resource manifests
and the complete installed tree before supplying exact migration definitions
and SQL to the selected emitter. Retained migrations preserve their original
compiler identity; removing, changing or moving their authored ownership fails.
The frozen request includes all emitted migrations, including newly compiled
ones, so a fresh replan has the same identity after installation. It does not
inspect a database, observe applied history, or approve/apply a migration.
This is a generation artifact plan, separate from migration planning.

`plystra-data generate --project DIR [--format text|json] [--offline]` installs
the complete validated artifact set into `dataaccess/`. It uses
the selected compiler's `PlanCurrentProject` flow and reconstructs the frozen
input identity immediately before installation, rechecking selected compiler,
source/type snapshot, build context, module/workspace inputs, Data assignments,
Project configuration bytes, and the complete Core configured-Resource facts.
Runtime configuration bytes are retained only for in-memory comparison and are
never recorded in a digest or manifest. `plan` and `generate` use
`project.GenerationResourceInputs` to preserve Resource choices and provenance
while excluding visibility of this Project's own generated providers; installing
a provider therefore cannot change its own generation input identity. Selected
database provider visibility, contract and backend checks remain mandatory.

All artifacts are written and verified in one private staging directory beneath
the Project, on the destination volume. One directory rename publishes the
whole tree during first installation and never replaces a destination created
concurrently. An already identical tree succeeds without a write. For an update,
the command independently validates the old per-Resource ownership manifests,
every inventoried file, and the absence of extra entries. It stages the new
tree, rechecks inputs and old output, moves the old tree to a private backup,
then publishes the staged tree with another no-replace rename. This update is
not one atomic exchange: the destination is briefly absent between renames.
Only unchanged previously owned projections can be replaced or removed;
retained migration SQL and definitions must remain exact. Removing the last
assignment without migrations removes its verified tree; an empty first
generation creates no directory. Unknown, edited, extra or missing entries
block generation without repair. Symlinks, Windows reparse points, unsafe paths,
and mode changes are rejected. The filesystem checks compare every artifact's
bytes, digest, compiler-validated ownership/provenance, and effective native
mode; Windows checks the read-only attribute because it does not represent
POSIX owner/group permission bits. The no-replace commit is implemented on
Windows and Linux; other platforms reject writes before staging.
Windows binds rename to the already opened and verified staging directory,
rather than reopening its mutable Project-relative name. On both platforms,
success additionally requires that the installed directory retains that exact
identity, its complete artifact tree still matches, and the Project root still
has its original identity at the requested path.

Linux `renameat2` cannot atomically assert a source inode while renaming a name.
A concurrent staging replacement or Project-root move can therefore publish
output, potentially briefly visible, before the final checks detect it. A
detected identity or tree inconsistency returns an explicit indeterminate
installation, never success or a claimed rollback. The command
preserves installed, staged, and moved evidence and reports the staging name
for inspection before retrying; it does not remove or restore user directories.
During updates, a confirmed failure before publication restores the exact old
directory only while the backup and staging still match and the destination is
absent. A changed destination, uncertain move, post-publication verification
failure or failed cleanup preserves the remaining evidence and reports both
staging and backup names. A leftover update backup blocks further planning or
installation until it is inspected; no automatic crash recovery is claimed.
Package callers can identify this outcome with `ErrInstallationIndeterminate`;
the public command exits with an error and performs no automatic retry.
The identity, tree and root checks run sequentially rather than observing one
atomic filesystem snapshot. Transient replacements or changes after an entry
was checked can escape detection. These checks do not prevent later changes by
other filesystem writers. This is not an inode-conditional Linux commit or
filesystem isolation guarantee.

`generate --check` performs the same fresh planning and input rechecks, then
compares the whole existing tree without changing Project files. It rejects
every extra file or directory and never repairs drift. Both commands support
JSON schema `plystra.data-generation/v1`, reporting `check`, `installed`, artifact
count, input digest and output digest. Neither command executes application
initialization or tests, alters Core selections/bindings, or contacts a database.
Cancellation or failure before a native rename attempt checks staging ownership
before cleanup and publishes no partial output. Cleanup deletes by name after
that check; it requires a stable staging namespace and does not exclude a
hostile replacement between verification and deletion. An uncertain native outcome or
any failed post-rename identity/tree/root verification preserves evidence and
reports an indeterminate installation. This includes cancellation that prevents
post-commit verification; it never claims rollback. A hard process kill or power
loss may retain private staging; this is not a crash-recovery or durability protocol.
Backend and provider switches, online planning against applied migration history,
and migration approval and execution are separate operations. A filesystem
installation or drift check establishes the state of the generated artifacts.

## Module

The module path is `github.com/plystra/data`.

## Local verification

Use ordinary Go Module resolution with `GOWORK=off` when validating this
repository. Keep Data validation and release state independent from the local
`core-workspace/go.work` convenience workspace.

Local assignment normalization and public compiler diagnostics have named
checks for all scalar kinds, literal and parameter values, missing columns,
NULL, increments, prefix replacement and deferred imported targets:

```powershell
go test ./declaration ./cmd/plystra-data-compiler -run '^(TestNormalizeRejectsMissingLocalAssignmentColumns|TestNormalizeValidatesLocalAssignmentScalarTypes|TestNormalizeValidatesLocalAssignmentForms|TestNormalizeDefersImportedAssignmentTargets|TestCompilerCommandValidatesLocalAssignmentTargets|TestCompilerCommandValidatesNullAssignments|TestCompilerCommandValidatesPrefixReplacement)$' -count=1
```

Public generation acceptance against a real compatible Core CLI is available
on Windows and Linux. Set `PLYSTRA_TEST_CORE_CLI` to the absolute `plystra`
executable (`plystra.exe` on Windows), then run:

```powershell
go test -tags=integration ./cmd/plystra-data -run '^TestPublicGenerateWithCoreCLI$' -count=1 -timeout=1200s
```

This test serves the current Data source through a disposable versioned file
proxy and an isolated Module Cache, without a consumer `replace`. It runs the
public Data command and real Core Resource inspection from an absent
`dataaccess/` tree, checks DISTINCT, NOT and named LIMIT/OFFSET SQL, verifies
the generated provider and database contracts are discovered, and Go-builds the
installed provider, with ordinary and race-instrumented Data commands and
provider builds in separate subtests. It then changes current schema/query
intent, adds a migration, verifies read-only stale detection, installs the
update and verifies obsolete query removal and exact old migration retention.
Fresh replans and checks remain stable after both installations. Idempotent
generation, `generate --check` and extra-file drift refusals preserve inventory,
contents, identities, modification times and modes. Authored initialization and malformed
application tests never execute. This is generation/discovery acceptance;
it does not contact PostgreSQL or establish application runtime or release
consumption from a public module proxy.

Installed migration upgrade acceptance runs separately:

```powershell
go test -tags=integration ./project -run '^TestGeneratedUpdatePreservesAppliedMigrationPostgres$' -count=1
```

With `PLYSTRA_RUN_POSTGRES_INTEGRATION=1` and `PLYSTRA_TEST_DATABASE_URL`, it
creates an isolated test database, installs and applies an initial migration,
and seeds through emitted SQL. It then updates generated output under a new
compiler identity, verifies the original definition and SQL remain exact,
applies only the added migration, and reads the existing row through the
updated emitted query. The observed original database-history entry remains
unchanged. The same named test supports `-race`.

Generated SELECT, mutation and atomic-plan consumer checks compile the emitted
provider and call its public Resource contract in normal and race modes:

```powershell
go test ./postgres/compiler -run '^(TestCompileAccessProvidersGeneratedPublicContract|TestCompileMutationAccessProvidersPublicContract|TestCompilePlanAccessProvidersPublicContract)$' -count=1
```

The corresponding `PostgresIntegration` tests execute the generated providers
against the disposable database configured by `PLYSTRA_TEST_DATABASE_URL`, with
`PLYSTRA_RUN_POSTGRES_INTEGRATION=1` and `-tags=integration`. They also run named
normal and race consumer checks. Mutation coverage includes all eight scalars,
nullable results, every result cardinality, affected-row counts, conflict/no-row
outcomes and rollback after cardinality failure. These checks run only the
selected consumer tests and never invoke the full local suite.

The aggregate access acceptance fixture stages real authored sources and type
exports, validates framed analysis/emission, and compiles the emitted provider.
It rejects wrong nullable result fields, wrong HAVING request types or ignored operands,
cross-Resource imports and unsupported selected providers before generation:

```powershell
go test ./postgres/compiler -run '^(TestGeneratedAggregateAccessBuildsFromSource|TestGeneratedAggregateAccessRejectsWrongContracts|TestGeneratedAggregateAccessRejectsIgnoredHavingOperands|TestGroupedHavingRejectsIgnoredValues|TestGroupedHavingPreservesValidOperands)$' -count=1
```

`TestGeneratedAggregateAccessPostgres` (with the same integration environment
and build tag) calls the generated public Resource in normal and race modes.
It verifies imported LEFT JOINs, grouped and ungrouped COUNT/MIN/MAX/SUM,
parameterized HAVING, and pagination ordered by every grouping key. Empty input,
unmatched joins, matched all-null values and present zero values have separate
assertions. Schema migrations and seed inserts use public compiler APIs; only
test database creation/removal uses handwritten SQL. This bounded fixture does
not establish the complete generated-contract or backend compatibility gate.

Composite-join acceptance validates local/imported INNER/LEFT joins, ordered
conditions, declaration limits, invalid references/types, framed analysis and
emission, and compilation of the generated provider:

```powershell
go test ./declaration ./postgres/compiler ./cmd/plystra-data-compiler -run '^(TestNormalizeCompositeJoinCopiesConditions|TestCompositeJoinConditionsCountTowardNodeLimit|TestCompileCompositeEqualityJoin|TestCompositeEqualityJoinRejectsInvalidConditions|TestCompositeEqualityJoinCanUseEarlierJoinKeys|TestGeneratedCompositeJoin(BuildsFromSource|RejectsInvalidSource)|TestCompilerCommandValidatesCompositeJoin)$' -count=1
```

`TestGeneratedCompositeJoinPostgres` uses the same integration environment and
runs its generated public consumer normally and with race instrumentation.
It verifies composite tenant/ID/zone associations, unmatched base rows, NULL
versus empty text, cursor pages with typed row limits, DISTINCT, aggregate
counts and a joined guard that rolls back an earlier insert without publishing
partial output. Domain authority remains application-owned.

Ungrouped-HAVING acceptance runs named compiler and real-source checks:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesUngroupedHaving.*|TestGeneratedUngroupedHaving(BuildsFromSource|RejectsInvalidSource))$' -count=1
```

`TestGeneratedUngroupedHavingPostgres` uses the same integration environment
and runs its generated public consumer normally and with race instrumentation.
It verifies zero and nonzero count guards, all three result cardinalities,
empty/all-null inputs, present zero values, imported LEFT JOINs, composed HAVING
predicates, result bindings and rollback of a write preceding a failed guard.

Parameterized-limit acceptance stages real sources, validates framed
analysis/emission and builds the generated access provider:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesParameterLimit|TestParameterLimitRejectsInvalidDeclarations|TestParameterLimitPlanLiteralBounds|TestParameterLimitImportedPlanLiteralBounds|TestCompileQueriesParameterLimitGroupedJoin|TestGeneratedParameterLimitBuildsFromSource|TestGeneratedParameterLimitRejectsInvalidSource)$' -count=1
```

`TestGeneratedParameterLimitPostgres` uses the same integration environment and
build tag. Its named generated consumer runs normally and with race
instrumentation, covering zero, changing and maximum signed limits, cursor
filtering, imported tables, grouped limits, all three plan-binding sources,
negative-limit error normalization, rollback and a valid subsequent invocation.

Text-prefix acceptance stages real sources, validates framed analysis/emission
and builds the generated public Resource provider:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesTextPrefix|TestTextPrefixRejectsInvalidIntent|TestTextPrefixRejectsCheckAndHaving|TestGeneratedTextPrefixBuildsFromSource|TestGeneratedTextPrefixRejectsInvalidSource)$' -count=1
go test ./cmd/plystra-data-compiler -run '^TestCompilerCommandValidatesTextPrefix$' -count=1
```

`TestGeneratedTextPrefixPostgres` uses the same integration configuration and
runs only its named generated consumer in normal and race modes. It verifies
delimiter-aware subtree paging with explicit scope and anchor predicates,
literal special characters, Unicode, empty versus NULL text, imported tables,
LEFT JOIN filters and scoped UPDATE/DELETE affected rows. This is a generic
text operation; it does not implement AuthZ authority or a tree data model.

Text-contains acceptance covers deterministic SQL/digests, closed intent,
real-source framed analysis/emission and compilation of the generated provider:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesTextContains|TestTextContainsRejectsInvalidIntent|TestTextContainsRejectsCheckAndHaving|TestGeneratedTextContainsBuildsFromSource|TestGeneratedTextContainsRejectsInvalidSource)$' -count=1
go test ./cmd/plystra-data-compiler -run '^TestCompilerCommandValidatesTextContains$' -count=1
```

`TestGeneratedTextContainsPostgres` uses the same integration environment and
runs its named generated public consumer normally and with race instrumentation.
It verifies beginning/interior/ending/full matches, literal special characters,
Unicode without normalization, empty versus NULL text, imported tables, LEFT
JOIN filters, cursor pages, scoped UPDATE/DELETE counts and atomic-plan rollback
without partial output. Protocol conformance and domain authority require
application-owned behavior.

Parameterized-offset acceptance derives authored sources from the existing
limit fixture, adds joined windows and DISTINCT category pages, validates
framed analysis/emission and builds the generated public Resource:

```powershell
go test ./postgres/compiler ./protocol ./cmd/plystra-data-compiler -run '^(TestCompileQueriesParameterOffset|TestParameterOffsetDeterminismAndLiteralControl|TestParameterOffsetRejectsInvalidDeclarations|TestParameterOffsetPlanLiteralBounds|TestCompileQueriesParameterOffsetGroupedJoin|TestGeneratedParameterOffsetBuildsFromSource|TestGeneratedParameterOffsetRejectsInvalidSource|TestEmitOffsetParameterMetadataAndTamperValidation|TestCompilerCommandValidatesParameterOffset)$' -count=1
```

`TestGeneratedParameterOffsetPostgres` uses the same integration environment
and runs its named generated consumer normally and with race instrumentation.
It verifies empty and exhausted input, zero through maximum offsets, filters,
ordered grouped results, imported LEFT JOIN windows with independent LIMIT,
DISTINCT before pagination, all three atomic-plan binding sources, negative
runtime error categories and rollback without partial output. Protocol parsing,
index normalization and response metadata remain application-owned.

Logical-negation acceptance stages authored source, validates framed
analysis/emission and builds its generated public Resource:

```powershell
go test ./declaration -run '^(TestNotNormalizationCopiesAndBindsIntent|TestNotUsesExistingNestingAndNodeBounds)$' -count=1
go test ./postgres/compiler ./cmd/plystra-data-compiler -run '^(TestCompileQueriesNot|TestNotRejectsInvalidIntent|TestNotTextLiteralsAndContextBoundaries|TestGeneratedNotBuildsFromSource|TestGeneratedNotRejectsInvalidSource|TestCompilerCommandValidatesNot)$' -count=1
```

`TestGeneratedNotPostgres` uses the same integration environment and runs its
named consumer normally and with race instrumentation. It verifies negated
contains, prefix, suffix and null filters, double negation, nested AND truth
combinations and OR before cursor pagination, literal special characters and
Unicode values, and imported LEFT JOIN NULLs. Empty text remains present while
negating a predicate on NULL retains UNKNOWN. Joined controls also retain the
NULL row when `NOT(UNKNOWN AND FALSE)` is TRUE and reject it when the combined
condition remains UNKNOWN. A plan writes one row and checks
another existing NULL row: that UNKNOWN guard returns no partial output and
rolls back the write, as does a FALSE guard on the changed row. The corresponding
TRUE guard commits. Scoped mutation counts also pass. Domain protocol behavior
remains separate acceptance work.

Text-suffix acceptance reuses real authored text-query sources, stages the
suffix variant, validates framed analysis/emission and builds the provider:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesTextSuffix|TestTextSuffixRejectsInvalidIntent|TestTextSuffixRejectsCheckAndHaving|TestGeneratedTextSuffixBuildsFromSource|TestGeneratedTextSuffixRejectsInvalidSource)$' -count=1
go test ./cmd/plystra-data-compiler -run '^TestCompilerCommandValidatesTextSuffix$' -count=1
```

`TestGeneratedTextSuffixPostgres` uses the same integration environment and
runs its named generated public consumer normally and with race instrumentation.
It verifies suffix versus interior matches, whole-value and longer-suffix
cases, literal special characters, multibyte and combining Unicode, case,
empty versus NULL text, imported LEFT JOIN filters, cursor pages, scoped
UPDATE/DELETE counts and atomic-plan rollback without partial output.

DISTINCT acceptance stages real sources, validates framed analysis/emission,
and builds the generated public Resource provider:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesDistinct|TestDistinctOrderingUsesProjectedSources|TestDistinctRejectsMutationAndUnprojectedOrdering|TestDistinctComposesWithStarAndAggregates|TestDistinctStarRejectsJoinedOrdering|TestGeneratedDistinctBuildsFromSource|TestGeneratedDistinctRejectsInvalidSource)$' -count=1
go test ./protocol ./cmd/plystra-data-compiler -run '^(TestEmitDistinctMetadataAndTamperValidation|TestCompilerCommandValidatesDistinct)$' -count=1
```

`TestGeneratedDistinctPostgres` uses the same integration configuration and
runs only its named generated consumer normally and with race instrumentation.
It verifies duplicate elimination before cursor and fixed limit/offset pages,
whole-row distinction across imported joins, NULL versus empty text, unchanged
aggregate input counts, all three result cardinalities, and atomic-plan output.
This is generic relational intent; application scope and authority remain
explicit application predicates.

Revision and conditional-claim acceptance stages real authored declarations,
validates framed analysis/emission and deterministic SQL, and builds the
generated provider:

```powershell
go test ./postgres/compiler -run '^(TestGeneratedRevisionGuardBuildsFromSource|TestGeneratedConditionalClaimRejectsInvalidSource)$' -count=1
go test -tags=integration ./postgres/compiler -run '^TestGeneratedRevisionGuardPostgres$' -count=1
```

The integration check uses the same disposable PostgreSQL configuration and
runs the named generated public Resource consumer normally and with race
instrumentation. It observes two sessions blocked on the exact compiled
conditional UPDATE before releasing a test-held row lock. Exactly one direct
mutation or three-statement plan succeeds; the overlapping SERIALIZABLE loser
returns `database.ErrConcurrent` with zero output. The failed plan's earlier
receipt insert rolls back; the winner persists the incremented revision and
its later result binding. A sequential stale revision returns `ErrNotFound`,
and supplying the current revision permits a new invocation using the rolled
back receipt key. Separate record scopes remain independent. This proves Data
primitives; domain code still owns single-use semantics, error mapping and
reconciliation, and the provider never retries a plan implicitly.
The same fixture also exercises a four-statement plan with separate lookup and
revision guards. It verifies failed statement IDs, distinct caller-selected
semantic codes, retained category/completion facts, rollback of earlier receipt
writes and valid later reuse of the receipt key.
Its conditional-claim plan changes an available, unexpired record exactly once,
binds its returned revision into two later writes, and retains one committed
winner under observed contention. A sequential second claim, a missing record,
and timestamps at or after expiry reject without partial output or receipts.
A unique conflict in the final INSERT rolls back the earlier receipt, claim
and result write; a subsequent valid invocation can claim the same record and
reuse the rolled-back keys. Separate records and the instant one microsecond
before expiry provide positive controls. These authored predicates do not
implement credential policy: domains own trusted time, credential binding and
consumption semantics. Source controls reject an incompatible assignment,
wrong request timestamp type and missing exact affected-row assertion before
emit preparation.

The public protocol and error-provenance checks can be run independently:

```powershell
go test ./database ./postgres -run '^(TestStatementErrorPreservesCategoryWithoutRenderingIdentity|TestExecPublicNormalizedOutcomes|TestExecMutationStatementFailuresRetainIdentity|TestExecRejectsInvalidInputsBeforePoolAcquisition)$' -count=1
```

COUNT DISTINCT acceptance validates typed declarations, framed source analysis,
query/manifest metadata and the public compiler executable:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesCountDistinct|TestCompileQueriesCountDistinctScalarsAndImportedTargets|TestCountDistinctRejectsInvalidIntent|TestCountDistinctRejectsOtherwiseValidNonaggregateOutputs|TestGeneratedCountDistinctBuildsFromSource|TestGeneratedCountDistinctRejectsInvalidSource|TestCountDistinctCompilerCommand)$' -count=1
go test ./protocol -run '^TestEmitCountDistinctMetadataAndTamperValidation$' -count=1
```

`TestGeneratedCountDistinctPostgres` uses the same integration environment and
runs its generated public Resource consumer normally and with race
instrumentation. It covers repeated imported LEFT JOIN rows, unmatched input,
NULL versus zero and empty text, three result cardinalities, grouped HAVING,
ordering and named LIMIT/OFFSET, plus count-guard rollback and earlier-result
binding without partial output. `TestCountDistinctScalarsPostgres` executes
compiled plans for all eight nullable scalar types, including empty input,
duplicate zero/empty values, full-range uint64 and an all-NULL row.

Prefix-replacement acceptance uses real authored sources and generated public
Resource providers:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesPrefixReplacement|TestPrefixReplacementRejectsInvalidAssignments|TestAssignmentWithoutPrefixReplacementPreservesJSON|TestPrefixReplacementCountsTowardNodeLimit|TestGeneratedPrefixReplacementBuildsFromSource|TestGeneratedPrefixReplacementRejectsInvalidSource)$' -count=1
go test ./cmd/plystra-data-compiler -run '^TestCompilerCommandValidatesPrefixReplacement$' -count=1
```

`TestGeneratedPrefixReplacementPostgres` uses the same integration configuration
and runs its named consumer in normal and race modes. It covers scoped multirow
updates, unmatched values, empty and NULL text, literal special characters,
Unicode character boundaries, revision increments, all three plan binding
sources, and rollback with no partial result after a later statement fails.

Explicit NULL acceptance exercises all eight scalar types, local and imported
targets, unchanged ordinary assignment JSON and distinct NULL/empty digests:

```powershell
go test ./postgres/compiler -run '^(TestCompileQueriesExplicitNullAssignments|TestNullAssignmentsTypesImportsAndOperations|TestNullAssignmentsRejectIgnoredAndRequiredValues|TestNullAssignmentJSONAndDigest|TestGeneratedNullAssignmentsBuildFromSource|TestGeneratedNullAssignmentsRejectInvalidSource)$' -count=1
go test ./cmd/plystra-data-compiler -run '^TestCompilerCommandValidatesNullAssignments$' -count=1
```

`TestGeneratedNullAssignmentsPostgres` uses the same integration environment
and runs a generated public Resource consumer in normal and race modes. It
verifies explicit NULL versus omitted defaults and present zero/empty values
for all eight scalars, UPDATE clearing, nullable RETURNING, upsert insert and
conflict paths, affected counts and atomic-plan rollback without partial output.

The imported-plan fixture stages authored Go sources, validates framed analysis
and emission, and builds both generated providers:

```powershell
go test ./postgres/compiler -run '^(TestGeneratedImportedPlanBuildsFromSource|TestGeneratedImportedPlanRejectsInvalidSource)$' -count=1
```

`TestGeneratedImportedPlanPostgres` uses the same integration configuration and
runs named normal/race consumers. It creates an account locally, invokes a query
owned by an imported sessions member using the returned account ID, and binds
the session result into a later local update. A final insert stores a unique
caller operation key, caller request digest and both returned IDs in the same
transaction. The named typed `ReadOperation` query supports reconciliation.
Identical query/result IDs retain distinct scalar and nullable types. Conflicts
in the imported insert or final operation receipt return no partial output and
roll back earlier local/imported writes. Explicit valid retries can reuse the
rolled-back IDs and operation key; an existing receipt retains its original
digest and IDs.

A loopback test relay forwards real PostgreSQL traffic and withholds one
successful `COMMIT` response through idle readiness before closing the
connection. Generated access returns zero output with `ErrResultUnknown` and
the Kernel's canonical unknown-completion marker. One observed `BEGIN` and
`COMMIT` across relay connections prove no implicit replay before reconciliation.
A fresh direct connection then reads the committed operation, account and
session through generated typed Resources. The relay is test-only; operation
identity, digest calculation and resubmission policy remain domain-owned.
Source and compiler controls reject incomplete bindings,
invalid outputs, wrong Go fields, missing active targets and cross-Resource use;
emit validation rejects consistently rehashed query-owner metadata changes.
Plan metadata includes `query_member` for imported queries and omits it for local
queries. Complete generated-contract and backend compatibility remain unfinished.
