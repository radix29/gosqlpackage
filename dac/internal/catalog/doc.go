// Package catalog reads the catalog of a database into the elements that Microsoft's
// Extract makes of it, in a fixed number of queries whatever the number of objects.
//
// It reads tables, types (alias types, table types, XML schema collections), constraints,
// indexes and statistics, partitioning and filegroups, modules, rules and defaults, and what
// they depend on, principals, permissions, options, extended properties, sequences, synonyms
// and security policies.
//
// What a package of ours cannot have, an object as much as an attribute that is not at its
// default, is refused, with all that needs it: see [RefusedError] and [Options]. What Extract
// loses too is only a warning.
package catalog
