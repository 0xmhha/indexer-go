// Package query compiles structured queries over a catalog of tables into
// SQL text and bound arguments.
//
// A caller builds a Catalog (CoreCatalog for the core tables), describes a
// list as a Spec and compiles it. A Spec names tables, columns and joins of
// the catalog and carries values: it has no field for SQL text. Every
// identifier of the compiled text is a quoted catalog name and every value,
// the limit included, is a bound argument. TestQueryStaticSecurity holds the
// package to this.
//
// Lists are read a page at a time by keyset: the order of a Spec ends in a
// unique key of the result rows, and Query.Cursor makes the cursor of the
// page after a row. A cursor is opaque and versioned, and is refused by any
// Spec other than the one that made it, the page size apart. It is not
// signed: a caller who changes it reads another position of the same list.
//
// The package executes nothing. It imports no database driver and no other
// package of the module.
package query
