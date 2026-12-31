// Package ddl writes the T-SQL that creates the objects of a [model.Model].
//
// [Generator.CreateAll] gives the batches that make the elements, in the order that
// they need, and [Run] runs them; [Generator.Create] gives those of one. A Generator
// refuses what it cannot write in full, an attribute of a known object as much as an
// unknown object, with an [ErrUnsupported].
//
// It needs no server.
package ddl
